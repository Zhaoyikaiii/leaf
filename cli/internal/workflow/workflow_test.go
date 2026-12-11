package workflow_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"theforest/cli/internal/config"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
	"theforest/cli/internal/testutil"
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
		schema := v.cfg.Schema
		for _, group := range []string{schema.DefaultProjectDir, schema.DefaultKnowledgeDir, schema.DefaultRuleDir} {
			if err := os.CopyFS(filepath.Join(v.root, group), os.DirFS(filepath.Join(repo, group))); err != nil {
				t.Fatal(err)
			}
		}
		board, err := os.ReadFile(filepath.Join(repo, schema.DefaultKanbanPath))
		if err != nil {
			t.Fatal(err)
		}
		v.write(t, schema.DefaultKanbanPath, string(board))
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
	for _, tc := range []struct {
		id   string
		kind model.NodeKind
	}{
		{"DEMO-01", model.NodeKindTask}, {"SPRINT-01", model.NodeKindSprint}, {"KANBAN-DEMO", model.NodeKindKanban},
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
			if !slices.ContainsFunc(b.Rules, func(n model.NoteSummary) bool {
				return n.Kind == model.NodeKindRule && n.NoteID == "RULE-EVIDENCE"
			}) {
				t.Errorf("missing RULE-EVIDENCE in rules: %+v", b.Rules)
			}
			categorized := append(slices.Clone(b.Rules), b.SprintsInKanban...)
			if b.Kanban != nil {
				categorized = append(categorized, *b.Kanban)
			}
			for _, n := range categorized {
				if slices.ContainsFunc(b.RelatedNotes, func(r model.NoteSummary) bool { return r.RecordKey == n.RecordKey }) {
					t.Errorf("%s appears both in its context category and in RelatedNotes", n.NoteID)
				}
			}
			if tc.kind == model.NodeKindKanban {
				requireNoteIDs(t, b.SprintsInKanban, "SPRINT-01")
				return
			}
			if b.Kanban == nil || b.Kanban.NoteID != "KANBAN-DEMO" {
				t.Errorf("kanban = %+v", b.Kanban)
			}
			if tc.kind == model.NodeKindSprint {
				requireNoteIDs(t, b.TasksInSprint, "DEMO-01", "DEMO-02")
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

func requireNoteIDs(t *testing.T, notes []model.NoteSummary, want ...string) {
	t.Helper()
	var got []string
	for _, n := range notes {
		got = append(got, n.NoteID)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("note IDs = %v, want %v", got, want)
	}
}

func TestLatestHandoffSortsByInstantThenPath(t *testing.T) {
	v := newVault(t, true, false)
	for _, tc := range []struct{ path, heading, fields, wantPath string }{
		{"a.md", "2027-01-01T05:00:00-05:00", "", "a.md"},
		{"z.md", "2027-01-01T10:30:00+02:00", "", "a.md"},
		{"b.md", "2027-01-01T10:00:00Z", "", "b.md"},
		{"c.md", "2027-01-02", "", "c.md"},
		{"d.md", "undated", "", "c.md"},
		{"e.md", "2020-01-01", "created_at: 2027-01-03\nupdated_at: 2020-01-01\n", "e.md"},
		{"f.md", "2040-01-01", "created_at: 2020-01-01\nupdated_at: 2030-01-01\n", "e.md"},
		{"g.md", "2020-01-01", "updated_at: '2027-01-04'\n", "g.md"},
		{"h.md", "2027-01-05", "", "h.md"},
	} {
		keys := v.cfg.Schema.Frontmatter
		raw := fmt.Sprintf("---\n%s: %s\n%s: HO-%s\n%s: DEMO-02\n%s---\n# Handoff %s\n\n## 交接时间 · %s\n",
			keys.KindKey, model.NodeKindHandoff, keys.IDKey, tc.path, keys.TaskKey, tc.fields, tc.path, tc.heading)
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
	raw := fmt.Sprintf("---\r\n%s: GUIDE\r\n---\r\n# Guide\r\n", v.cfg.Schema.Frontmatter.IDKey) + section + "## Finish\r\nlast line"
	v.write(t, rel, fmt.Sprintf("---\n%s: GUIDE\n---\n# Guide\nIndexed copy", v.cfg.Schema.Frontmatter.IDKey))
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
	v.requireEdge(t, a.NoteID, model.RelationEvidencedBy, "EV-DEMO-01-01")
}

func (v testVault) requireEdge(t *testing.T, from string, relation model.RelationKind, to string) {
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

func (v testVault) requireChild(t *testing.T, result workflow.MutationResult, task *model.NoteDetail, kind model.NodeKind, relation model.RelationKind) model.ParsedNote {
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
	keys := v.cfg.Schema.Frontmatter
	if n.Kind != kind || n.NoteID != result.NoteID || n.Task == nil || *n.Task != task.NoteID ||
		n.Frontmatter[keys.TitleKey] != n.Title || !slices.Equal(n.Tags, []string{string(kind)}) {
		t.Errorf("incorrect %s frontmatter: %v", kind, n.Frontmatter)
	}
	allowed := map[string]bool{}
	for _, key := range reflect.ValueOf(keys).Fields() {
		allowed[key.String()] = true
	}
	for key := range n.Frontmatter {
		if !allowed[key] {
			t.Errorf("%s wrote unmapped frontmatter key %q", result.RelPath, key)
		}
	}
	indexed := v.indexed(t, result.NoteID)
	if indexed.RelPath != result.RelPath || indexed.Content != string(data) {
		t.Errorf("index and disk differ for %s", result.NoteID)
	}
	v.requireEdge(t, task.NoteID, relation, n.NoteID)
	v.requireEdge(t, n.NoteID, model.RelationBelongsTo, task.NoteID)
	return n
}

var timestampPattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T[\d:.]+(?:Z|[+-]\d{2}:\d{2})`)

func requireStamp(t *testing.T, n model.ParsedNote, key string, stamp *time.Time) time.Time {
	t.Helper()
	value, ok := n.Frontmatter[key].(string)
	date, err := time.Parse(time.RFC3339Nano, value)
	if !ok || err != nil || !strings.HasSuffix(value, "Z") || stamp == nil || !stamp.Equal(date) {
		t.Fatalf("%s field %q = %v, parsed time = %v", n.RelPath, key, n.Frontmatter[key], stamp)
	}
	return date
}

func requireDatedBody(t *testing.T, raw string, values ...string) {
	t.Helper()
	_, body, ok := strings.Cut(strings.ReplaceAll(raw, "\r\n", "\n"), "\n---\n")
	if !ok {
		t.Fatalf("missing closing frontmatter fence in:\n%s", raw)
	}
	if _, err := time.Parse(time.RFC3339Nano, timestampPattern.FindString(body)); err != nil {
		t.Errorf("missing a valid timestamp in Markdown body:\n%s", body)
	}
	for _, value := range values {
		if !strings.Contains(body, value) {
			t.Errorf("missing %q in Markdown body:\n%s", value, body)
		}
	}
}

func (v testVault) requireSectionLinks(t *testing.T, rel, raw, heading string, targets ...string) {
	t.Helper()
	section, found, err := parser.ExtractSection(raw, heading)
	if err != nil || !found {
		t.Fatalf("section %q in %s: found=%v, err=%v", heading, rel, found, err)
	}
	parsed, err := parser.ParseMarkdown(rel, section, v.cfg.Schema.Frontmatter)
	if err != nil {
		t.Fatal(err)
	}
	var paths, want []string
	for _, link := range parsed.Links {
		if link.Kind == model.LinkKindMarkdown {
			paths = append(paths, link.Target)
		}
	}
	for _, target := range targets {
		want = append(want, v.indexed(t, target).RelPath)
	}
	slices.Sort(paths)
	slices.Sort(want)
	if !slices.Equal(paths, want) {
		t.Errorf("%s section %q links to %v, want %v", rel, heading, paths, want)
	}
}

func TestWorkflowLifecycle(t *testing.T) {
	for _, tc := range []struct{ name, taskID string }{
		{"demo", "DEMO-02"}, {"custom schema and layout", "CUSTOM-42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			demo := tc.taskID == "DEMO-02"
			v := newVault(t, demo, true)
			evID, hoID := "", ""
			rules := []string{"RULE-EVIDENCE"}
			if !demo {
				evID, hoID = "PROOF-01", "HANDOFF-01"
				v.cfg.Schema.Frontmatter = model.FrontmatterKeys{
					KindKey: "type", IDKey: "uid", TitleKey: "caption", StatusKey: "stage", ProjectKey: "initiative",
					KanbanKey: "board", SprintKey: "iteration", TaskKey: "work_item", RulesKey: "policy", ScopeKey: "reach",
					TagsKey: "labels", OwnerKey: "creator", AssigneeKey: "handler", DecisionKey: "verdict",
					FromAgentKey: "sender", ToAgentKey: "recipient", NextFilesKey: "read_first",
					EvidenceKey: "proof", DependsOnKey: "prerequisites", RelatedKey: "references",
					CreatedAtKey: "created", UpdatedAtKey: "modified",
					ProducerKey: "operator", CommandKey: "invocation", ResultKey: "outcome",
					ArtifactsKey: "outputs", ReviewerKey: "reviewed_by",
				}
				v.cfg.Kanban = model.KanbanConfig{
					DefaultLane: "Develop", ApprovalRequestState: "awaiting_signoff", ApprovedTaskStatus: "shipped", RejectedTaskStatus: "revise",
					Lanes: []model.KanbanLaneConfig{
						{Name: "Develop", Status: "revise"}, {Name: "Review", Status: "awaiting_signoff"}, {Name: "Complete", Status: "shipped", Done: true},
					},
				}
				if err := config.Validate(v.cfg); err != nil {
					t.Fatal(err)
				}
				rules = []string{"RULE-EXPLICIT", "RULE-GLOBAL"}
				keys := v.cfg.Schema.Frontmatter
				v.write(t, "policies/local.md", fmt.Sprintf("---\n%s: %s\n%s: RULE-EXPLICIT\n---\n# Review tests",
					keys.KindKey, model.NodeKindRule, keys.IDKey))
				v.write(t, "policies/global.md", fmt.Sprintf("---\n%s: %s\n%s: RULE-GLOBAL\n%s: %s\n---\n# Record verification",
					keys.KindKey, model.NodeKindRule, keys.IDKey, keys.ScopeKey, model.RuleScopeGlobal))
				v.write(t, "custom/foo/bar/my-task.md", fmt.Sprintf("---\r\n%s: %s\r\n%s: CUSTOM-42\r\n%s: %s\r\n%s: [RULE-EXPLICIT]\r\nextra: preserve\r\n---\r\n# A custom task  \r\n\r\nKeep this paragraph.",
					keys.KindKey, model.NodeKindTask, keys.IDKey, keys.StatusKey, v.cfg.Kanban.RejectedTaskStatus, keys.RulesKey))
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
			e := v.requireChild(t, ev, task, model.NodeKindEvidence, model.RelationEvidencedBy)
			keys := v.cfg.Schema.Frontmatter
			requireStamp(t, e, keys.CreatedAtKey, e.CreatedAt)
			if e.Frontmatter[keys.ProducerKey] != "tester" || e.Frontmatter[keys.CommandKey] != "go test ./..." || e.Frontmatter[keys.ResultKey] != "passed" ||
				!reflect.DeepEqual(e.Frontmatter[keys.ArtifactsKey], []any{task.RelPath}) {
				t.Errorf("evidence frontmatter = %v", e.Frontmatter)
			}
			if demo {
				evID, hoID = "EV-DEMO-02-01", "HO-DEMO-02-01"
			}
			if e.NoteID != evID || e.Title != "Index verification" {
				t.Errorf("incorrect evidence Markdown:\n%s", e.Content)
			}
			requireDatedBody(t, e.Content, "Run by: tester", "go test ./...", "Result: passed", "Verified index counts", "PASS package workflow", task.RelPath)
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
			h := v.requireChild(t, ho, task, model.NodeKindHandoff, model.RelationHandedOffBy)
			requireStamp(t, h, keys.CreatedAtKey, h.CreatedAt)
			v.requireEdge(t, ho.NoteID, model.RelationLinksTo, ev.NoteID)
			if h.NoteID != hoID || h.FromAgent == nil || *h.FromAgent != "tester" ||
				h.ToAgent == nil || *h.ToAgent != "lead" || !slices.Equal(h.EvidenceRefs, []string{ev.NoteID}) ||
				!slices.Equal(h.NextFiles, []string{ev.RelPath}) {
				t.Errorf("incorrect handoff Markdown:\n%s", h.Content)
			}
			requireDatedBody(t, h.Content, "## Handoff time · ", "Checked row counts", "Waiting for review", "Inspect the output")
			ap, err := workflow.RequestApproval(ctx, v.root, v.cfg, v.st, workflow.RequestApprovalInput{
				TaskID: task.NoteID, Reviewer: "maintainer", Summary: "Review index verification",
				Checklist: []string{"Confirm row counts"},
			})
			if err != nil {
				t.Fatal(err)
			}
			a := v.requireChild(t, ap, task, model.NodeKindApproval, model.RelationReviewedBy)
			created := requireStamp(t, a, keys.CreatedAtKey, a.CreatedAt)
			requested := requireStamp(t, a, keys.UpdatedAtKey, a.UpdatedAt)
			if ap.AutoApproved || !created.Equal(requested) || a.Frontmatter[keys.ReviewerKey] != "maintainer" {
				t.Fatalf("initial manual request = %+v, fields = %v", ap, a.Frontmatter)
			}
			for _, child := range []struct{ rel, filename string }{
				{ev.RelPath, "evidence-01.md"}, {ho.RelPath, "handoff-01.md"}, {ap.RelPath, "approval.md"},
			} {
				if filepath.Base(child.rel) != child.filename {
					t.Errorf("expected sibling filename %q, got %q", child.filename, child.rel)
				}
			}
			v.requireEdge(t, ap.NoteID, model.RelationLinksTo, task.NoteID)
			v.requireEdge(t, ap.NoteID, model.RelationLinksTo, ev.NoteID)
			v.requireSectionLinks(t, ap.RelPath, a.Content, "Related evidence", ev.NoteID)
			v.requireSectionLinks(t, ap.RelPath, a.Content, "Applicable rules", rules...)
			for _, id := range rules {
				v.requireEdge(t, ap.NoteID, model.RelationLinksTo, id)
				v.requireEdge(t, ap.NoteID, model.RelationGovernedBy, id)
			}
			gotRules := slices.Clone(a.RuleRefs)
			slices.Sort(gotRules)
			if !slices.Equal(gotRules, rules) {
				t.Errorf("approval rule references = %v, want %v", a.RuleRefs, rules)
			}
			if ap.NoteID != "APR-"+tc.taskID || a.Decision == nil || *a.Decision != model.ApprovalPending ||
				!slices.Equal(a.EvidenceRefs, []string{ev.NoteID}) {
				t.Errorf("incorrect approval Markdown:\n%s", a.Content)
			}
			requireDatedBody(t, a.Content, "Submitted at: ", "Reviewer: maintainer", "Review index verification", "Confirm row counts")
			v.requireEdge(t, ap.NoteID, model.RelationEvidencedBy, ev.NoteID)
			pending := v.indexed(t, task.NoteID)
			if pending.Status == nil || *pending.Status != v.cfg.Kanban.ApprovalRequestState {
				t.Errorf("approval request did not put task into %q: %+v", v.cfg.Kanban.ApprovalRequestState, pending.Status)
			}
			bundle, err := workflow.BuildTaskContext(ctx, v.st, task.NoteID)
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{ev.RelPath, ap.RelPath, task.RelPath}; !slices.Equal(bundle.SuggestedNextFiles, want) {
				t.Errorf("suggested files = %v, want %v", bundle.SuggestedNextFiles, want)
			}
			d, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, workflow.ApprovalDecisionInput{
				TaskOrApprovalID: ap.NoteID, Decision: "  APPROVED ", Reviewer: "audit lead", Comment: "Counts confirmed", UpdateTaskStatus: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			a = v.requireChild(t, d, task, model.NodeKindApproval, model.RelationReviewedBy)
			updated := requireStamp(t, a, keys.UpdatedAtKey, a.UpdatedAt)
			if a.CreatedAt == nil || !created.Equal(*a.CreatedAt) || !updated.After(requested) || a.Frontmatter[keys.ReviewerKey] != "audit lead" {
				t.Errorf("decision timestamps/reviewer = %v", a.Frontmatter)
			}
			if d.RelPath != ap.RelPath || d.NoteID != ap.NoteID || a.Decision == nil || *a.Decision != model.ApprovalApproved ||
				!slices.Equal(a.EvidenceRefs, []string{ev.NoteID}) {
				t.Errorf("incorrect approval decision:\n%s", a.Content)
			}
			requireDatedBody(t, a.Content, "audit lead", "Counts confirmed")
			v.requireEdge(t, ap.NoteID, model.RelationEvidencedBy, ev.NoteID)
			final := v.indexed(t, task.NoteID)
			raw, err := os.ReadFile(filepath.Join(v.root, task.RelPath))
			if err != nil {
				t.Fatal(err)
			}
			if final.Status == nil || *final.Status != v.cfg.Kanban.ApprovedTaskStatus || final.Content != string(raw) {
				t.Errorf("expected %q in the task file and index:\n%s", v.cfg.Kanban.ApprovedTaskStatus, raw)
			}
			if !demo && (final.Frontmatter[v.cfg.Schema.Frontmatter.StatusKey] != v.cfg.Kanban.ApprovedTaskStatus || final.Frontmatter["extra"] != "preserve" ||
				!strings.HasSuffix(final.Content, "# A custom task  \r\n\r\nKeep this paragraph.")) {
				t.Errorf("custom task fields or body lost:\n%s", raw)
			}
			_, err = workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, workflow.ApprovalDecisionInput{
				TaskOrApprovalID: task.RelPath, Decision: string(model.ApprovalChangesRequested), UpdateTaskStatus: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if status := v.indexed(t, task.NoteID).Status; status == nil || *status != v.cfg.Kanban.RejectedTaskStatus {
				t.Errorf("expected %q after changes were requested, got %v", v.cfg.Kanban.RejectedTaskStatus, status)
			}
		})
	}
}

func TestSyncFailureRestoresMarkdownAndIndex(t *testing.T) {
	v := newVault(t, true, true)
	v.sync(t)
	// It sorts after the modified demo files, so their pending index writes
	// have to roll back when storing this unrelated document fails.
	v.write(t, "zzz-write-error.md", "# Storage failure probe\n")
	testutil.RejectIndexPath(v.st.Ent(), "zzz-write-error.md")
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
				TaskOrApprovalID: "DEMO-01", Decision: string(model.ApprovalApproved), Reviewer: "maintainer", Comment: "Checked tests", UpdateTaskStatus: true,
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
			if err == nil || !strings.Contains(err.Error(), "zzz-write-error.md") {
				t.Fatalf("expected sync error naming the rejected note, got %v", err)
			}
			v.requireUnchanged(t, before)
		})
	}
}

func TestRecordEvidenceRetainsFileAfterEmbeddingFailure(t *testing.T) {
	v := newVault(t, false, false)
	v.write(t, "task.md", "---\nkind: task\nid: T\n---\n# Task\n")
	fake := &testutil.StubEmbedder{ID: "test", Vector: func(string) []float32 { return []float32{1} }}
	if err := v.st.SetEmbedder(fake); err != nil {
		t.Fatal(err)
	}
	v.sync(t)
	fake.Err = errors.New("inference failed")
	result, err := workflow.RecordEvidence(t.Context(), v.root, v.cfg, v.st, workflow.RecordEvidenceInput{
		TaskID: "T", ID: "PROOF", Title: "Check", Summary: "Verified",
	})
	if !errors.Is(err, store.ErrIndexCommitted) || !errors.Is(err, fake.Err) {
		t.Fatalf("expected committed index and inference error, got %v", err)
	}
	proof := v.indexed(t, "PROOF")
	raw, err := os.ReadFile(filepath.Join(v.root, proof.RelPath))
	if err != nil || string(raw) != proof.Content || result.RelPath != proof.RelPath {
		t.Fatalf("committed evidence differs on disk or in the result: %s, %+v, %v", proof.RelPath, result, err)
	}
	fake.Err = nil
	report, err := v.st.SyncVault(t.Context(), v.root, v.cfg, false)
	if err != nil || report.Unchanged != 2 || report.ChunksEmbedded == 0 {
		t.Fatalf("retry did not backfill the committed evidence: %+v, %v", report, err)
	}
}

func TestEvidenceAndRuleLinksWithDuplicateIDs(t *testing.T) {
	v := newVault(t, false, false)
	const proof = "results/check (final) #1%.md"
	const governing = "policies/review (final) #1%.md"
	keys := v.cfg.Schema.Frontmatter
	v.write(t, "work/t.md", fmt.Sprintf("---\n%s: %s\n%s: T\n%s: [%q]\n%s: [%q]\n---\n# Task\n\n[Background](../other.md)\n",
		keys.KindKey, model.NodeKindTask, keys.IDKey, keys.EvidenceKey, proof, keys.RulesKey, governing))
	for _, rel := range []string{proof, "other.md"} {
		v.write(t, rel, fmt.Sprintf("---\n%s: %s\n%s: SHARED\n---\n# Evidence\n", keys.KindKey, model.NodeKindEvidence, keys.IDKey))
	}
	for _, rel := range []string{governing, "archive/other-rule.md"} {
		v.write(t, rel, fmt.Sprintf("---\n%s: %s\n%s: RULE-SHARED\n---\n# Review requirements\n", keys.KindKey, model.NodeKindRule, keys.IDKey))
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
	if len(b.Rules) != 1 || b.Rules[0].RelPath != governing {
		t.Fatalf("unexpected governing rules: %+v", b.Rules)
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
	approval := v.indexed(t, a.RelPath)
	if !slices.Equal(approval.RuleRefs, []string{governing}) {
		t.Errorf("expected unambiguous rule reference %q, got %v", governing, approval.RuleRefs)
	}
	v.requireSectionLinks(t, a.RelPath, approval.Content, "Applicable rules", governing)
	v.requireSectionLinks(t, a.RelPath, approval.Content, "Related evidence", proof)
	for _, result := range []workflow.MutationResult{h, a} {
		n := v.indexed(t, result.RelPath)
		if !slices.Equal(n.EvidenceRefs, []string{proof}) || !strings.Contains(n.Content, "../results/") {
			t.Fatalf("expected a relative link and unambiguous evidence reference in %s:\n%s", result.RelPath, n.Content)
		}
		g, err := v.st.GraphNeighbors(ctx, result.RelPath, 1)
		if err != nil {
			t.Fatal(err)
		}
		if result.Kind == model.NodeKindApproval {
			for _, relation := range []model.RelationKind{model.RelationLinksTo, model.RelationGovernedBy} {
				var ruleKeys []string
				for _, edge := range g.Edges {
					if edge.FromKey == n.RecordKey && edge.ToID == "RULE-SHARED" && edge.Relation == relation {
						ruleKeys = append(ruleKeys, edge.ToKey)
					}
				}
				if !slices.Equal(ruleKeys, []string{parser.RecordKey(governing)}) {
					t.Errorf("%s rule endpoints = %v, want only %s", relation, ruleKeys, governing)
				}
			}
		}
		if !slices.ContainsFunc(g.Edges, func(e model.GraphEdgeView) bool {
			return e.Relation == model.RelationLinksTo && e.FromKey == n.RecordKey && e.ToKey == parser.RecordKey(proof)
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
		TaskOrApprovalID: task.NoteID, Decision: string(model.ApprovalApproved), Reviewer: "first reviewer", Comment: "Initial review",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := v.indexed(t, task.NoteID); got.Content != task.Content {
		t.Fatal("a review with UpdateTaskStatus=false changed the task")
	}
	first := v.indexed(t, a.RelPath)
	request, err := workflow.RequestApproval(ctx, v.root, v.cfg, v.st, workflow.RequestApprovalInput{
		TaskID: task.RelPath, Summary: "Updated verification",
	})
	if err != nil {
		t.Fatal(err)
	}
	resubmitted := v.indexed(t, request.RelPath)
	if first.UpdatedAt == nil || resubmitted.UpdatedAt == nil || !resubmitted.UpdatedAt.After(*first.UpdatedAt) ||
		resubmitted.CreatedAt != nil || resubmitted.Frontmatter["reviewer"] != "first reviewer" {
		t.Fatalf("legacy approval resubmission lost its reviewer or dates: %v", resubmitted.Frontmatter)
	}
	if request.RelPath != a.RelPath || resubmitted.Decision == nil || *resubmitted.Decision != model.ApprovalPending ||
		!strings.Contains(resubmitted.Content, "Initial review") || !strings.Contains(resubmitted.Content, "Updated verification") {
		t.Fatalf("incorrect re-submission:\n%s", resubmitted.Content)
	}
	v.requireEdge(t, request.NoteID, model.RelationLinksTo, "RULE-EVIDENCE")
	if !slices.Contains(resubmitted.RuleRefs, "RULE-EVIDENCE") {
		t.Errorf("re-submitted approval does not reference the governing rule: %v", resubmitted.RuleRefs)
	}
	decision := workflow.ApprovalDecisionInput{
		TaskOrApprovalID: a.RelPath, Decision: string(model.ApprovalChangesRequested), Reviewer: "second reviewer",
		Comment: "Recheck the evidence", UpdateTaskStatus: true,
	}
	if _, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, decision); err != nil {
		t.Fatal(err)
	}
	reviewed := v.indexed(t, a.RelPath)
	if reviewed.Decision == nil || *reviewed.Decision != model.ApprovalChangesRequested {
		t.Errorf("unexpected decision:\n%s", reviewed.Content)
	}
	requireDatedBody(t, reviewed.Content, "first reviewer", "Initial review", decision.Reviewer, decision.Comment)
	if got := v.indexed(t, task.RelPath).Status; got == nil || *got != v.cfg.Kanban.RejectedTaskStatus {
		t.Errorf("expected task status %q, got %v", v.cfg.Kanban.RejectedTaskStatus, got)
	}
	before := v.snapshot(t)
	for _, raw := range []string{"invalid", string(model.ApprovalPending)} {
		t.Run(raw, func(t *testing.T) {
			decision.Decision = raw
			if _, err := workflow.SetApprovalDecision(t.Context(), v.root, v.cfg, v.st, decision); err == nil {
				t.Fatalf("SetApprovalDecision accepted %q", raw)
			}
			v.requireUnchanged(t, before)
		})
	}
}

func TestApprovalPanelReviewsCurrentEvidenceBeforeUnlockingReadyTask(t *testing.T) {
	v := newVault(t, true, true)
	ctx := t.Context()
	review := func() workflow.ApprovalQueue {
		t.Helper()
		queue, err := workflow.ReviewApprovals(ctx, v.root, v.cfg, v.st, "APR-DEMO-01")
		if err != nil {
			t.Fatal(err)
		}
		return queue
	}
	before := review()
	if len(before.Pending) != 1 || len(before.Ready) != 0 || len(before.Review.Evidence) != 1 {
		t.Fatalf("initial queue: %+v", before)
	}
	decision := workflow.ApprovalDecisionInput{TaskOrApprovalID: before.Review.Path, Decision: "approved",
		ReviewRevision: before.Review.Revision, UpdateTaskStatus: true}
	// A second reviewer adds evidence to the task after the approval form was opened.
	_, err := workflow.RecordEvidence(ctx, v.root, v.cfg, v.st, workflow.RecordEvidenceInput{
		TaskID: "DEMO-01", ID: "EV-INDEPENDENT", Title: "Independent review", Producer: "Codex B",
		Summary: "Confirmed graph relationships", Result: "passed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, decision); err == nil {
		t.Fatal("stale review approved the task")
	}
	current := review()
	if len(current.Review.Evidence) != 2 || current.Review.Decision != model.ApprovalPending || len(current.Ready) != 0 {
		t.Fatalf("refreshed queue: %+v", current)
	}
	e := current.Review.Evidence[0]
	if e.ID != "EV-INDEPENDENT" || e.Producer != "Codex B" || !strings.Contains(e.Body, e.Summary) || strings.HasPrefix(e.Body, "---") {
		t.Fatalf("newest evidence: %+v", e)
	}
	decision.ReviewRevision = current.Review.Revision
	if _, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, decision); err != nil {
		t.Fatal(err)
	}
	if _, err := workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, decision); err == nil {
		t.Fatal("duplicate submission was accepted")
	}
	after := review()
	if len(after.Pending) != 0 || len(after.Ready) != 1 || after.Ready[0].ID != "DEMO-02" ||
		after.Review.Decision != model.ApprovalApproved || strings.Count(after.Review.Body, "## Approval decision") != 1 {
		t.Fatalf("after approval: %+v", after)
	}
}

func TestAutoApprovalPolicy(t *testing.T) {
	const legacyPass = "- 结果：PaSSeD\n"
	for _, tc := range []struct {
		name, tags, result, body, otherResult string
		disabled, skipPassed, approve         bool
	}{
		{name: "disabled", disabled: true, tags: "docs", result: "passed"},
		{name: "allowed", tags: "Docs, routine", result: "PASSED", approve: true},
		{name: "no matching tag", tags: "docstring", result: "passed"},
		{name: "denied wins", tags: "docs, SECURITY", result: "passed"},
		{name: "failed", tags: "docs", result: "FaIlEd"},
		{name: "missing pass", tags: "docs", result: "unknown"},
		{name: "missing result", tags: "docs"},
		{name: "mixed", tags: "docs", result: "passed", otherResult: "FAIL"},
		{name: "error vetoes pass", tags: "docs", result: "ERROR", otherResult: "passed"},
		{name: "legacy", tags: "docs", body: legacyPass, approve: true},
		{name: "English result without frontmatter", tags: "docs", body: "- Result: passed\n", approve: true},
		{name: "legacy pass and English failure", tags: "docs", body: legacyPass + "- Result: error\n"},
		{name: "legacy failure", tags: "docs", body: "- 结果：failed\n", otherResult: "passed"},
		{name: "conflicting legacy results", tags: "docs", body: legacyPass + "- 结果：error\n"},
		{name: "frontmatter takes precedence", tags: "docs", result: "failed", body: legacyPass},
		{name: "empty field takes precedence", tags: "docs", result: "''", body: legacyPass},
		{name: "example output", tags: "docs", body: "```text\n- 结果：passed\n```\n"},
		{name: "pass optional", tags: "docs", result: "error", skipPassed: true, approve: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newVault(t, false, false)
			policy := &v.cfg.Workflow.AutoApprove
			policy.Enabled, policy.RequirePassedEvidence = !tc.disabled, !tc.skipPassed
			policy.AllowedTags, policy.DeniedTags = []string{"docs"}, []string{"security"}
			v.cfg.Kanban.ApprovedTaskStatus = "closed"
			v.write(t, "work/spec.md", "---\nkind: task\nid: T\nstatus: todo\ntags: ["+tc.tags+"]\n---\n")
			v.write(t, "rules/r.md", "---\nkind: rule\nid: RULE\nscope: global\n---\n")
			fields := ""
			if tc.result != "" {
				fields = "result: " + tc.result + "\n"
			}
			v.write(t, "work/proof.md", "---\nkind: evidence\nid: EV\ntask: T\n"+fields+"---\n# Evidence\n\n"+tc.body)
			if tc.otherResult != "" {
				v.write(t, "other.md", "---\nkind: evidence\nid: OTHER\ntask: T\nresult: "+tc.otherResult+"\n---\n")
			}
			v.sync(t)
			in := workflow.RequestApprovalInput{TaskID: "T", Summary: "First submission"}
			r, err := workflow.RequestApproval(t.Context(), v.root, v.cfg, v.st, in)
			if err != nil || r.AutoApproved != tc.approve {
				t.Fatalf("RequestApproval = %+v, %v; want auto_approved %t", r, err, tc.approve)
			}
			a := v.indexed(t, r.NoteID)
			decision, status := model.ApprovalPending, v.cfg.Kanban.ApprovalRequestState
			if tc.approve {
				decision, status = model.ApprovalApproved, v.cfg.Kanban.ApprovedTaskStatus
				if a.Frontmatter["reviewer"] != "auto-approve" || !strings.Contains(a.Content, "## Automatic approval") ||
					!strings.Contains(strings.ToLower(a.Content), "matching allowed tags: docs") ||
					(!tc.skipPassed && !strings.Contains(a.Content, "## Passing evidence\n\n- [EV]")) {
					t.Fatalf("missing audit record in %s", a.Content)
				}
			}
			task := v.indexed(t, "T")
			if r.RelPath != "work/approval.md" || a.Decision == nil || *a.Decision != decision || task.Status == nil || *task.Status != status ||
				a.CreatedAt == nil || a.UpdatedAt == nil || !a.CreatedAt.Equal(*a.UpdatedAt) {
				t.Fatalf("approval = %s, task = %s", a.Content, task.Content)
			}
			v.requireEdge(t, r.NoteID, model.RelationGovernedBy, "RULE")
			v.requireEdge(t, r.NoteID, model.RelationEvidencedBy, "EV")
			if tc.name == "allowed" {
				in.Reviewer, in.Summary = "release-bot", "Second submission"
				again, err := workflow.RequestApproval(t.Context(), v.root, v.cfg, v.st, in)
				if err != nil || !again.AutoApproved || again.NoteID != r.NoteID || again.RelPath != r.RelPath {
					t.Fatalf("resubmit = %+v, %v", again, err)
				}
				next := v.indexed(t, r.NoteID)
				if next.CreatedAt == nil || !next.CreatedAt.Equal(*a.CreatedAt) || next.UpdatedAt == nil || !next.UpdatedAt.After(*a.UpdatedAt) ||
					next.Frontmatter["reviewer"] != "release-bot" || !strings.Contains(next.Content, "First submission") ||
					!strings.Contains(next.Content, "Second submission") {
					t.Fatalf("resubmission audit = %s", next.Content)
				}
			}
		})
	}
}

func TestAutoApprovalDefersInferenceUntilDecisionIsSaved(t *testing.T) {
	inferenceErr := errors.New("inference failed")
	for _, tc := range []struct {
		name, tags, result string
		decision           model.ApprovalDecision
	}{
		{"eligible", "docs", "passed", model.ApprovalApproved},
		{"denied tag", "docs, security", "passed", model.ApprovalPending},
		{"failed evidence", "docs", "failed", model.ApprovalPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newVault(t, false, false)
			v.cfg.Workflow.AutoApprove = model.AutoApproveConfig{
				Enabled: true, RequirePassedEvidence: true, AllowedTags: []string{"docs"}, DeniedTags: []string{"security"},
			}
			// The preflight must index the task and proof before it can apply policy.
			v.write(t, "spec.md", "---\nkind: task\nid: T\nstatus: todo\ntags: ["+tc.tags+"]\n---\n# Task\n")
			v.write(t, "proof.md", "---\nkind: evidence\nid: EV\ntask: T\nresult: "+tc.result+"\n---\n# Proof\n")
			if err := v.st.SetEmbedder(&testutil.StubEmbedder{ID: "test", Err: inferenceErr}); err != nil {
				t.Fatal(err)
			}
			r, err := workflow.RequestApproval(t.Context(), v.root, v.cfg, v.st, workflow.RequestApprovalInput{TaskID: "T"})
			if !errors.Is(err, inferenceErr) || !errors.Is(err, store.ErrIndexCommitted) {
				t.Fatalf("expected the inference error after commit, got %v", err)
			}
			if r.AutoApproved != (tc.decision == model.ApprovalApproved) || r.NoteID == "" {
				t.Fatalf("unexpected committed decision result %+v", r)
			}
			approval := v.indexed(t, r.NoteID)
			if approval.Decision == nil || *approval.Decision != tc.decision {
				t.Fatalf("indexed approval = %+v, want %s", approval, tc.decision)
			}
		})
	}
}

func TestAutoApprovalCancelledAfterPreflight(t *testing.T) {
	v := newVault(t, false, false)
	v.cfg.Workflow.AutoApprove = model.AutoApproveConfig{Enabled: true, AllowedTags: []string{"docs"}, RequirePassedEvidence: true}
	v.write(t, "spec.md", "---\nkind: task\nid: T\nstatus: todo\ntags: [docs]\n---\n# Task\n")
	v.write(t, "proof.md", "---\nkind: evidence\nid: EV\ntask: T\nresult: passed\n---\n# Proof\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = store.OnIndexedFiles(ctx, func(map[string]parser.FileStat) { cancel() })
	r, err := workflow.RequestApproval(ctx, v.root, v.cfg, v.st, workflow.RequestApprovalInput{TaskID: "T"})
	if !errors.Is(err, context.Canceled) || r.NoteID != "" {
		t.Fatalf("cancelled request returned %+v, %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(v.root, "approval.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cancelled preflight created an approval: %v", err)
	}
	if v.indexed(t, "T").Frontmatter["status"] != "todo" {
		t.Fatal("cancelled preflight changed the task")
	}
}

func TestAutoApprovalRequiresExistingEvidence(t *testing.T) {
	v := newVault(t, false, false)
	v.cfg.Workflow.AutoApprove = model.AutoApproveConfig{Enabled: true, AllowedTags: []string{"docs"}, RequirePassedEvidence: false}
	v.write(t, "spec.md", "---\nkind: task\nid: T\nstatus: todo\ntags: [docs]\nevidence: [MISSING]\n---\n")
	v.sync(t)
	inferenceErr := errors.New("inference failed")
	if err := v.st.SetEmbedder(&testutil.StubEmbedder{ID: "test", Err: inferenceErr}); err != nil {
		t.Fatal(err)
	}
	before := v.snapshot(t)
	_, err := workflow.RequestApproval(t.Context(), v.root, v.cfg, v.st, workflow.RequestApprovalInput{TaskID: "T"})
	if err == nil || !strings.Contains(err.Error(), "approval requires evidence") {
		t.Fatalf("expected a missing evidence error, got %v", err)
	}
	v.requireUnchanged(t, before)
}

func TestAutoApprovalRollsBackTaskAndApproval(t *testing.T) {
	v := newVault(t, false, true)
	v.cfg.Workflow.AutoApprove.Enabled = true
	v.cfg.Workflow.AutoApprove.AllowedTags = []string{"docs"}
	v.write(t, "work/spec.md", "---\nkind: task\nid: T\nstatus: todo\ntags: [docs]\n---\n")
	v.write(t, "proof.md", "---\nkind: evidence\nid: EV\ntask: T\nresult: passed\n---\n")
	v.sync(t)
	before := v.snapshot(t)
	testutil.RejectIndexPath(v.st.Ent(), "work/spec.md")
	r, err := workflow.RequestApproval(t.Context(), v.root, v.cfg, v.st, workflow.RequestApprovalInput{TaskID: "T"})
	if err == nil || r.AutoApproved || !strings.Contains(err.Error(), "work/spec.md") {
		t.Fatalf("expected an index failure, got %+v, %v", r, err)
	}
	v.requireUnchanged(t, before)
}
