package workflow_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"theforest/cli/internal/config"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
	"theforest/cli/internal/workflow"
)

type testVault struct {
	root string
	cfg  model.VaultConfig
	st   *store.Store
}

func newVault(t *testing.T, demo, onDisk bool) testVault {
	t.Helper()
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	if demo {
		repo := filepath.Join("..", "..", "..")
		for _, group := range []string{"projects", "knowledge"} {
			if err := os.CopyFS(filepath.Join(v.root, group), os.DirFS(filepath.Join(repo, group))); err != nil {
				t.Fatal(err)
			}
		}
	}
	var err error
	if onDisk {
		v.st, err = store.OpenDisk(t.Context(), filepath.Join(t.TempDir(), "index.db"))
	} else {
		v.st, err = store.OpenMemory(t.Context())
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := v.st.Close(); err != nil {
			t.Error(err)
		}
	})
	return v
}

func (v testVault) write(t *testing.T, rel, data string) {
	t.Helper()
	filename := filepath.Join(v.root, rel)
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (v testVault) sync(t *testing.T) {
	t.Helper()
	if _, err := v.st.SyncVault(t.Context(), v.root, v.cfg, false); err != nil {
		t.Fatal(err)
	}
}

func (v testVault) indexed(t *testing.T, id string) *model.NoteDetail {
	t.Helper()
	n, err := v.st.GetNote(t.Context(), id)
	if err != nil || n == nil {
		t.Fatalf("GetNote(%q) = %v, %v", id, n, err)
	}
	return n
}

func TestBuildTaskContext(t *testing.T) {
	v := newVault(t, true, false)
	v.sync(t)
	for _, tc := range []struct{ id, kind string }{
		{"DEMO-01", "task"}, {"SPRINT-01", "sprint"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			b, err := workflow.BuildTaskContext(t.Context(), v.st, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if b.Target.NoteID != tc.id || b.Target.Kind != tc.kind || len(b.TargetHeadings) == 0 ||
				!reflect.DeepEqual(b.TargetHeadings, v.indexed(t, tc.id).Headings) {
				t.Errorf("wrong target or headings for %s", tc.id)
			}
			if b.Project == nil || b.Project.NoteID != "demo-app" {
				t.Errorf("project = %+v", b.Project)
			}
			if tc.kind == "sprint" {
				var ids []string
				for _, n := range b.TasksInSprint {
					ids = append(ids, n.NoteID)
				}
				slices.Sort(ids)
				if !slices.Equal(ids, []string{"DEMO-01", "DEMO-02"}) {
					t.Errorf("sprint tasks = %v", ids)
				}
				return
			}
			if b.Sprint == nil || b.Sprint.NoteID != "SPRINT-01" {
				t.Errorf("sprint = %+v", b.Sprint)
			}
			if len(b.Dependencies) != 0 {
				t.Errorf("incoming dependency counted as a prerequisite: %+v", b.Dependencies)
			}
			if len(b.Handoffs) != 1 || b.Handoffs[0].NoteID != "HO-DEMO-01-01" ||
				b.LatestHandoff == nil || b.LatestHandoff.NoteID != "HO-DEMO-01-01" {
				t.Errorf("handoffs = %+v, latest = %+v", b.Handoffs, b.LatestHandoff)
			}
			if len(b.Evidence) != 1 || b.Evidence[0].NoteID != "EV-DEMO-01-01" ||
				len(b.Approvals) != 1 || b.Approvals[0].NoteID != "APR-DEMO-01" {
				t.Errorf("evidence = %+v, approvals = %+v", b.Evidence, b.Approvals)
			}
			if !slices.ContainsFunc(b.RelatedNotes, func(n model.NoteSummary) bool { return n.NoteID == "graph-index-notes" }) {
				t.Errorf("missing related knowledge note in %+v", b.RelatedNotes)
			}
			wantFiles := append(v.indexed(t, "HO-DEMO-01-01").NextFiles, b.Target.RelPath)
			if !slices.Equal(b.SuggestedNextFiles, wantFiles) {
				t.Errorf("suggested files = %v, want %v", b.SuggestedNextFiles, wantFiles)
			}
		})
	}
	b, err := workflow.BuildTaskContext(t.Context(), v.st, "DEMO-02")
	if err != nil || len(b.Dependencies) != 1 || b.Dependencies[0].NoteID != "DEMO-01" {
		t.Fatalf("DEMO-02 dependency lookup failed: %v, %v", b.Dependencies, err)
	}
}

func TestLatestHandoffSortsByInstantThenPath(t *testing.T) {
	v := newVault(t, true, false)
	for _, tc := range []struct{ path, created, wantPath string }{
		{"a.md", "2027-01-01T05:00:00-05:00", "a.md"},
		{"z.md", "2027-01-01T10:30:00+02:00", "a.md"},
		{"b.md", "2027-01-01T10:00:00Z", "b.md"},
		{"c.md", "2027-01-02", "c.md"},
		{"d.md", "undated", "c.md"},
	} {
		raw := fmt.Sprintf("---\nkind: handoff\nid: HO-%s\ntask: DEMO-02\ncreated_at: %q\n---\n# Handoff %s", tc.path, tc.created, tc.path)
		v.write(t, tc.path, raw)
		v.sync(t)
		b, err := workflow.BuildTaskContext(t.Context(), v.st, "DEMO-02")
		if err != nil {
			t.Fatal(err)
		}
		if b.LatestHandoff == nil || b.LatestHandoff.RelPath != tc.wantPath ||
			!strings.Contains(b.LatestHandoff.Content, "# Handoff "+tc.wantPath) {
			t.Fatalf("after adding %s, want detailed handoff %s, got %+v", tc.path, tc.wantPath, b.LatestHandoff)
		}
	}
}

func TestReadNoteContent(t *testing.T) {
	v := newVault(t, false, false)
	const rel = "nested/guide.md"
	const section = "## Scope\r\nline one\r\n### Detail\r\nmore\r\n"
	const raw = "---\r\nid: GUIDE\r\n---\r\n# Guide\r\n" + section + "## Finish\r\nlast line"
	v.write(t, rel, "---\nid: GUIDE\n---\n# Guide\nIndexed copy")
	v.sync(t)
	v.write(t, rel, raw)
	for _, tc := range []struct {
		id, section, want string
		wantErr           bool
	}{
		{"GUIDE", "", raw, false},
		{rel, "Scope", section, false},
		{"GUIDE", "missing heading", "", true},
		{"missing-note", "", "", true},
	} {
		t.Run(tc.id+"/"+tc.section, func(t *testing.T) {
			got, err := workflow.ReadNoteContent(t.Context(), v.root, v.st, tc.id, tc.section)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for (%q, %q)", tc.id, tc.section)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Note.NoteID != "GUIDE" || got.Content != tc.want {
				t.Errorf("note = %q, content = %q; want GUIDE and %q", got.Note.NoteID, got.Content, tc.want)
			}
			if tc.section == "" && got.Section != nil || tc.section != "" && (got.Section == nil || *got.Section != tc.section) {
				t.Errorf("unexpected section field for %q: %v", tc.section, got.Section)
			}
		})
	}
}

// Capture file names, exact bytes and logical SQLite rows, including edges and
// FTS. A failed mutation may affect an existing file as well as creating one.
type vaultSnapshot struct {
	files map[string]string
	rows  [][]map[string]any
}

func (v testVault) snapshot(t *testing.T) vaultSnapshot {
	t.Helper()
	state := vaultSnapshot{files: map[string]string{}}
	tree := os.DirFS(v.root)
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(tree, path)
		state.files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"SELECT * FROM notes ORDER BY id",
		"SELECT * FROM relation_edges ORDER BY id",
		"SELECT rowid, * FROM note_fts ORDER BY rowid",
	} {
		rows, err := v.st.QueryReadOnly(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		state.rows = append(state.rows, rows)
	}
	return state
}

func (v testVault) requireUnchanged(t *testing.T, before vaultSnapshot) {
	t.Helper()
	after := v.snapshot(t)
	if !reflect.DeepEqual(before.files, after.files) {
		t.Error("vault files changed after rejected mutation")
	}
	if !reflect.DeepEqual(before.rows, after.rows) {
		t.Error("index rows changed after rejected mutation")
	}
}

func TestApprovalRequiresEvidence(t *testing.T) {
	v := newVault(t, true, false)
	v.sync(t)
	before := v.snapshot(t)
	for _, tc := range []struct {
		name string
		ids  []string
	}{
		{"no associated evidence", nil},
		{"missing ID", []string{"not-in-index"}},
		{"wrong kind", []string{"DEMO-01"}},
		{"mixed valid and invalid", []string{"EV-DEMO-01-01", "DEMO-01"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := workflow.RequestApproval(t.Context(), v.root, v.cfg, v.st, workflow.RequestApprovalInput{
				TaskID: "DEMO-02", Reviewer: "maintainer", Summary: "Review the test results", EvidenceIDs: tc.ids,
			})
			if err == nil {
				t.Fatal("expected an error for unavailable evidence")
			}
			v.requireUnchanged(t, before)
		})
	}
	// Explicit references can cite verified evidence already indexed for another task.
	a, err := workflow.RequestApproval(t.Context(), v.root, v.cfg, v.st, workflow.RequestApprovalInput{
		TaskID: "DEMO-02", Reviewer: "maintainer", Summary: "Reuse the index check", EvidenceIDs: []string{"EV-DEMO-01-01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	v.requireEdge(t, a.NoteID, "evidenced_by", "EV-DEMO-01-01")
}

func (v testVault) requireEdge(t *testing.T, from, relation, to string) {
	t.Helper()
	g, err := v.st.GraphNeighbors(t.Context(), from, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(g.Edges, func(e model.GraphEdgeView) bool {
		return e.Relation == relation && e.FromID == from && e.ToID == to && e.Direction == "out"
	}) {
		t.Errorf("missing edge %s --%s--> %s", from, relation, to)
	}
}

func (v testVault) requireChild(t *testing.T, result workflow.MutationResult, task *model.NoteDetail, kind, relation string) model.ParsedNote {
	t.Helper()
	if result.Kind != kind || result.NoteID == "" || result.Sync.TotalNotes == 0 || result.Sync.FullRebuild ||
		filepath.Dir(result.RelPath) != filepath.Dir(task.RelPath) {
		t.Fatalf("unexpected %s mutation for %s: %+v", kind, task.RelPath, result)
	}
	data, err := os.ReadFile(filepath.Join(v.root, result.RelPath))
	if err != nil {
		t.Fatal(err)
	}
	n, err := parser.ParseMarkdown(result.RelPath, string(data), v.cfg.Schema.Frontmatter)
	if err != nil {
		t.Fatal(err)
	}
	if n.Kind != kind || n.NoteID != result.NoteID || n.Task == nil || *n.Task != task.NoteID {
		t.Errorf("incorrect %s frontmatter: %v", kind, n.Frontmatter)
	}
	indexed := v.indexed(t, result.NoteID)
	if indexed.RelPath != result.RelPath || indexed.Content != string(data) {
		t.Errorf("index and disk differ for %s", result.NoteID)
	}
	v.requireEdge(t, task.NoteID, relation, n.NoteID)
	v.requireEdge(t, n.NoteID, "belongs_to", task.NoteID)
	return n
}

func TestWorkflowLifecycle(t *testing.T) {
	for _, tc := range []struct{ name, taskID string }{
		{"demo", "DEMO-02"}, {"custom schema and layout", "CUSTOM-42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			demo := tc.taskID == "DEMO-02"
			v := newVault(t, demo, true)
			evID, hoID := "", ""
			if !demo {
				evID, hoID = "PROOF-01", "HANDOFF-01"
				v.cfg.Schema.Frontmatter = model.FrontmatterKeys{
					KindKey: "type", IDKey: "uid", StatusKey: "stage", ProjectKey: "initiative",
					SprintKey: "iteration", TaskKey: "work_item", TagsKey: "labels", OwnerKey: "creator",
					AssigneeKey: "handler", EvidenceKey: "proof", DependsOnKey: "prerequisites", RelatedKey: "references",
				}
				v.write(t, "custom/foo/bar/my-task.md", "---\r\ntype: task\r\nuid: CUSTOM-42\r\nstage: todo\r\nextra: preserve\r\n---\r\n# A custom task  \r\n\r\nKeep this paragraph.")
			}
			v.sync(t)
			ctx := t.Context()
			task := v.indexed(t, tc.taskID)
			ev, err := workflow.RecordEvidence(ctx, v.root, v.cfg, v.st, workflow.RecordEvidenceInput{
				TaskID: task.NoteID, ID: evID, Title: "Index verification", Producer: "tester",
				Command: "go test ./...", Result: "passed", Summary: "Verified index counts",
				Output: "PASS package workflow", Artifacts: []string{task.RelPath},
			})
			if err != nil {
				t.Fatal(err)
			}
			e := v.requireChild(t, ev, task, "evidence", "evidenced_by")
			if demo {
				evID, hoID = "EV-DEMO-02-01", "HO-DEMO-02-01"
			}
			if e.NoteID != evID || e.Title != "Index verification" || e.Frontmatter["producer"] != "tester" ||
				e.Frontmatter["command"] != "go test ./..." || e.Frontmatter["result"] != "passed" ||
				!strings.Contains(e.Content, "Verified index counts") || !strings.Contains(e.Content, "PASS package workflow") ||
				!strings.Contains(e.Content, task.RelPath) {
				t.Errorf("incorrect evidence Markdown:\n%s", e.Content)
			}
			handoff := workflow.CreateHandoffInput{
				TaskID: task.NoteID, Title: "Review the index", FromAgent: "tester", ToAgent: "lead",
				Completed: []string{"Checked row counts"}, Blockers: []string{"Waiting for review"}, NextSteps: []string{"Inspect the output"},
				NextFiles: []string{ev.RelPath}, EvidenceIDs: []string{ev.NoteID},
			}
			if !demo {
				handoff.ID = hoID
			}
			ho, err := workflow.CreateHandoff(ctx, v.root, v.cfg, v.st, handoff)
			if err != nil {
				t.Fatal(err)
			}
			h := v.requireChild(t, ho, task, "handoff", "handed_off_by")
			v.requireEdge(t, ho.NoteID, "links_to", ev.NoteID)
			if h.NoteID != hoID || h.FromAgent == nil || *h.FromAgent != "tester" ||
				h.ToAgent == nil || *h.ToAgent != "lead" || !slices.Equal(h.EvidenceRefs, []string{ev.NoteID}) ||
				!slices.Equal(h.NextFiles, []string{ev.RelPath}) || !strings.Contains(h.Content, "Checked row counts") ||
				!strings.Contains(h.Content, "Waiting for review") || !strings.Contains(h.Content, "Inspect the output") {
				t.Errorf("incorrect handoff Markdown:\n%s", h.Content)
			}
			ap, err := workflow.RequestApproval(ctx, v.root, v.cfg, v.st, workflow.RequestApprovalInput{
				TaskID: task.NoteID, Reviewer: "maintainer", Summary: "Review index verification",
				Checklist: []string{"Confirm row counts"},
			})
			if err != nil {
				t.Fatal(err)
			}
			a := v.requireChild(t, ap, task, "approval", "reviewed_by")
			for _, child := range []struct{ rel, filename string }{
				{ev.RelPath, "evidence-01.md"}, {ho.RelPath, "handoff-01.md"}, {ap.RelPath, "approval.md"},
			} {
				if filepath.Base(child.rel) != child.filename {
					t.Errorf("expected sibling filename %q, got %q", child.filename, child.rel)
				}
			}
			v.requireEdge(t, ap.NoteID, "links_to", task.NoteID)
			v.requireEdge(t, ap.NoteID, "links_to", ev.NoteID)
			if ap.NoteID != "APR-"+tc.taskID || a.Decision == nil || *a.Decision != "pending" || a.Frontmatter["reviewer"] != "maintainer" ||
				!slices.Equal(a.EvidenceRefs, []string{ev.NoteID}) || !strings.Contains(a.Content, "Review index verification") ||
				!strings.Contains(a.Content, "Confirm row counts") {
				t.Errorf("incorrect approval Markdown:\n%s", a.Content)
			}
			v.requireEdge(t, ap.NoteID, "evidenced_by", ev.NoteID)
			pending := v.indexed(t, task.NoteID)
			if pending.Status == nil || *pending.Status != "pending_approval" {
				t.Errorf("approval request did not put task into pending_approval: %+v", pending.Status)
			}
			d, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, workflow.ApprovalDecisionInput{
				TaskOrApprovalID: ap.NoteID, Decision: "approved", Reviewer: "maintainer", Comment: "Counts confirmed", UpdateTaskStatus: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			a = v.requireChild(t, d, task, "approval", "reviewed_by")
			if d.RelPath != ap.RelPath || d.NoteID != ap.NoteID || a.Decision == nil || *a.Decision != "approved" ||
				!strings.Contains(a.Content, "Counts confirmed") || !slices.Equal(a.EvidenceRefs, []string{ev.NoteID}) {
				t.Errorf("incorrect approval decision:\n%s", a.Content)
			}
			v.requireEdge(t, ap.NoteID, "evidenced_by", ev.NoteID)
			final := v.indexed(t, task.NoteID)
			raw, err := os.ReadFile(filepath.Join(v.root, task.RelPath))
			if err != nil {
				t.Fatal(err)
			}
			if final.Status == nil || *final.Status != "done" || final.Content != string(raw) {
				t.Errorf("expected done in the task file and index:\n%s", raw)
			}
			if !demo && (final.Frontmatter["stage"] != "done" || final.Frontmatter["extra"] != "preserve" ||
				!strings.HasSuffix(final.Content, "# A custom task  \r\n\r\nKeep this paragraph.")) {
				t.Errorf("custom task fields or body lost:\n%s", raw)
			}
		})
	}
}

func TestSyncFailureRestoresMarkdownAndIndex(t *testing.T) {
	v := newVault(t, true, true)
	v.sync(t)
	// It sorts after the modified demo files, so their pending index writes
	// have to roll back when parsing this unrelated document fails.
	v.write(t, "zzz-malformed.md", "---\ntitle: [unterminated\n---\n")
	before := v.snapshot(t)
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"new evidence", func() error {
			_, err := workflow.RecordEvidence(t.Context(), v.root, v.cfg, v.st, workflow.RecordEvidenceInput{
				TaskID: "DEMO-02", ID: "EV-ROLLBACK", Title: "Run tests", Producer: "tester", Command: "go test", Result: "passed", Summary: "Tests passed",
			})
			return err
		}},
		{"existing approval and task", func() error {
			_, err := workflow.SetApprovalDecision(t.Context(), v.root, v.cfg, v.st, workflow.ApprovalDecisionInput{
				TaskOrApprovalID: "DEMO-01", Decision: "approved", Reviewer: "maintainer", Comment: "Checked tests", UpdateTaskStatus: true,
			})
			return err
		}},
		{"new approval and existing task", func() error {
			_, err := workflow.RequestApproval(t.Context(), v.root, v.cfg, v.st, workflow.RequestApprovalInput{
				TaskID: "DEMO-02", EvidenceIDs: []string{"EV-DEMO-01-01"}, Summary: "Review existing verification",
			})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if err == nil || !strings.Contains(err.Error(), "zzz-malformed.md") {
				t.Fatalf("expected sync error naming the malformed note, got %v", err)
			}
			v.requireUnchanged(t, before)
		})
	}
}

func TestEvidenceLinksWithDuplicateIDs(t *testing.T) {
	v := newVault(t, false, false)
	const proof = "results/check (final) #1%.md"
	v.write(t, "work/t.md", "---\nkind: task\nid: T\nevidence: ['"+proof+"']\n---\n# Task\n\n[Background](../other.md)\n")
	for _, rel := range []string{proof, "other.md"} {
		v.write(t, rel, "---\nkind: evidence\nid: SHARED\n---\n# Evidence\n")
	}
	v.sync(t)
	ctx := t.Context()
	b, err := workflow.BuildTaskContext(ctx, v.st, "T")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Evidence) != 1 || b.Evidence[0].RelPath != proof || len(b.RelatedNotes) != 1 || b.RelatedNotes[0].RelPath != "other.md" {
		t.Fatalf("evidence = %+v, related = %+v", b.Evidence, b.RelatedNotes)
	}
	before := v.snapshot(t)
	if _, err := workflow.CreateHandoff(ctx, v.root, v.cfg, v.st, workflow.CreateHandoffInput{
		TaskID: "T", EvidenceIDs: []string{"T"},
	}); err == nil {
		t.Fatal("handoff accepted a task as evidence")
	}
	v.requireUnchanged(t, before)
	h, err := workflow.CreateHandoff(ctx, v.root, v.cfg, v.st, workflow.CreateHandoffInput{TaskID: "T"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := workflow.RequestApproval(ctx, v.root, v.cfg, v.st, workflow.RequestApprovalInput{TaskID: "T"})
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []workflow.MutationResult{h, a} {
		n := v.indexed(t, result.RelPath)
		if !slices.Equal(n.EvidenceRefs, []string{proof}) || !strings.Contains(n.Content, "../results/") {
			t.Fatalf("expected a relative link and unambiguous evidence reference in %s:\n%s", result.RelPath, n.Content)
		}
		g, err := v.st.GraphNeighbors(ctx, result.RelPath, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(g.Edges, func(e model.GraphEdgeView) bool {
			return e.Relation == "links_to" && e.FromKey == n.RecordKey && e.ToKey == parser.RecordKey(proof)
		}) {
			t.Errorf("Markdown link in %s failed to resolve to %s", result.RelPath, proof)
		}
	}
}

func TestApprovalReviewHistory(t *testing.T) {
	v := newVault(t, true, true)
	v.sync(t)
	ctx := t.Context()
	task := v.indexed(t, "DEMO-01")
	a, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, workflow.ApprovalDecisionInput{
		TaskOrApprovalID: task.NoteID, Decision: "approved", Reviewer: "first reviewer", Comment: "Initial review",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := v.indexed(t, task.NoteID); got.Content != task.Content {
		t.Fatal("a review with UpdateTaskStatus=false changed the task")
	}
	request, err := workflow.RequestApproval(ctx, v.root, v.cfg, v.st, workflow.RequestApprovalInput{
		TaskID: task.RelPath, Summary: "Updated verification",
	})
	if err != nil {
		t.Fatal(err)
	}
	resubmitted := v.indexed(t, request.RelPath)
	if request.RelPath != a.RelPath || resubmitted.Decision == nil || *resubmitted.Decision != "pending" ||
		!strings.Contains(resubmitted.Content, "Initial review") || !strings.Contains(resubmitted.Content, "Updated verification") {
		t.Fatalf("incorrect re-submission:\n%s", resubmitted.Content)
	}
	decision := workflow.ApprovalDecisionInput{
		TaskOrApprovalID: a.RelPath, Decision: "changes_requested", Reviewer: "second reviewer",
		Comment: "Recheck the evidence", UpdateTaskStatus: true,
	}
	if _, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, decision); err != nil {
		t.Fatal(err)
	}
	reviewed := v.indexed(t, a.RelPath)
	if reviewed.Decision == nil || *reviewed.Decision != decision.Decision || reviewed.Frontmatter["reviewer"] != decision.Reviewer ||
		!strings.Contains(reviewed.Content, decision.Comment) {
		t.Errorf("unexpected decision:\n%s", reviewed.Content)
	}
	if got := v.indexed(t, task.RelPath).Status; got == nil || *got != "in_progress" {
		t.Errorf("expected task in_progress, got %v", got)
	}
	before := v.snapshot(t)
	decision.Decision = "invalid"
	if _, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, decision); err == nil {
		t.Fatal("accepted an invalid decision")
	}
	v.requireUnchanged(t, before)
}
