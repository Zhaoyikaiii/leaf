package workflow_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"theforest/cli/internal/model"
	"theforest/cli/internal/workflow"
)

func syncWithBoard(t *testing.T, v testVault) workflow.VaultSyncResult {
	t.Helper()
	r, err := workflow.SyncVault(t.Context(), v.root, v.cfg, v.st, workflow.SyncOptions{SyncKanban: true})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSyncPreservesDraggedCard(t *testing.T) {
	for _, tc := range []struct {
		name        string
		refresh     bool
		fullRebuild bool
	}{
		{name: "direct"},
		{name: "after index-only sync", refresh: true},
		{name: "after index-only rebuild", refresh: true, fullRebuild: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newVault(t, false, false)
			v.write(t, "task/spec.md", "---\nkind: task\nid: T\nstatus: todo\n---\n# Ship\n")
			v.write(t, "other.md", "---\nkind: task\nid: Z\nstatus: todo\n---\n# Another task\n")
			if r := syncWithBoard(t, v); r.KanbanApply != nil {
				t.Fatalf("unexpected apply for new board: %+v", r)
			}
			board := v.indexed(t, "kanban.md")
			// The task moved independently while its card still shows the old
			// lane. Dragging T must not undo that unrelated task-side update.
			other := v.indexed(t, "Z")
			v.write(t, other.RelPath, strings.Replace(other.Content, "status: todo", "status: done", 1))
			v.sync(t)
			card := "- [ ] T Ship · [Task](task/spec.md)"
			if !strings.Contains(board.Content, "## To Do\n\n"+card) {
				t.Fatalf("missing original card in %s", board.Content)
			}
			moved := strings.Replace(board.Content, card+"\n", "", 1)
			moved = strings.Replace(moved, "## In Progress\n", "## In Progress\n\n"+card+"\n", 1)
			v.write(t, board.RelPath, moved)
			if tc.refresh {
				if _, err := v.st.SyncVault(t.Context(), v.root, v.cfg, tc.fullRebuild); err != nil {
					t.Fatal(err)
				}
			}
			r := syncWithBoard(t, v)
			if other := v.indexed(t, "Z"); other.Frontmatter["status"] != "done" {
				t.Fatal("an untouched card overwrote its task's newer status")
			}
			if r.KanbanApply == nil || len(r.KanbanApply.Updated) != 1 || r.KanbanApply.Updated[0].TaskID != "T" {
				t.Fatalf("apply report = %+v", r.KanbanApply)
			}
			task := v.indexed(t, "T")
			raw, err := os.ReadFile(filepath.Join(v.root, task.RelPath))
			if err != nil || string(raw) != task.Content || task.Frontmatter["status"] != "in_progress" {
				t.Fatalf("task after drag = %q, %v", raw, err)
			}
			if b := v.indexed(t, board.RelPath); !strings.Contains(b.Content, "## In Progress\n\n"+card) || strings.Count(b.Content, card) != 1 {
				t.Fatalf("rendered board lost the move:\n%s", b.Content)
			}
			if r := syncWithBoard(t, v); r.KanbanApply != nil || r.Kanban.Changed || r.Index.Updated != 0 {
				t.Fatalf("unchanged board reapplied: %+v", r)
			}
		})
	}
}

func TestSyncReconcilesManualApproval(t *testing.T) {
	for _, tc := range []struct {
		decision model.ApprovalDecision
		status   string
		lane     string
	}{
		{model.ApprovalApproved, "done", "Done"},
		{model.ApprovalChangesRequested, "in_progress", "In Progress"},
	} {
		t.Run(string(tc.decision), func(t *testing.T) {
			v := newVault(t, false, false)
			v.cfg.Schema.Frontmatter.StatusKey = "state"
			v.cfg.Schema.Frontmatter.DecisionKey = "verdict"
			v.write(t, "work/spec.md", "---\nkind: task\nid: T\nstate: ' PENDING_APPROVAL '\n---\n# Check\n")
			const pending = "---\nkind: approval\nid: NEW\ntask: T\nverdict: pending\n---\n\n提交时间：2026-12-10T12:00:00Z\n"
			v.write(t, "work/approval.md", pending)
			// The old approval sorts last by path. Event times choose the latest.
			v.write(t, "z-archive.md", "---\nkind: approval\nid: OLD\ntask: T\nverdict: changes_requested\n---\n\n## 审批记录 · 2026-12-10T15:00:00+08:00\n")
			if r := syncWithBoard(t, v); len(r.ReconciledApprovals) != 0 || r.Kanban.CountsByLane["Pending Approval"] != 1 {
				t.Fatalf("old decision displaced pending review: %+v", r)
			}
			v.write(t, "work/approval.md", strings.Replace(pending, "verdict: pending", "verdict: "+string(tc.decision), 1))
			r := syncWithBoard(t, v)
			want := workflow.ReconciledApproval{TaskID: "T", TaskRelPath: "work/spec.md", ApprovalID: "NEW", ApprovalRelPath: "work/approval.md",
				Decision: tc.decision, OldStatus: "PENDING_APPROVAL", NewStatus: tc.status}
			if !slices.Equal(r.ReconciledApprovals, []workflow.ReconciledApproval{want}) {
				t.Fatalf("reconciled = %+v, want %+v", r.ReconciledApprovals, want)
			}
			task := v.indexed(t, "T")
			raw, err := os.ReadFile(filepath.Join(v.root, task.RelPath))
			if err != nil || string(raw) != task.Content || task.Frontmatter["state"] != tc.status || r.Kanban.CountsByLane[tc.lane] != 1 {
				t.Fatalf("task = %q, board = %+v, err = %v", raw, r.Kanban, err)
			}
			stamp := time.Unix(1600000000, 0)
			filename := filepath.Join(v.root, task.RelPath)
			if err := os.Chtimes(filename, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			again := syncWithBoard(t, v)
			info, err := os.Stat(filename)
			if err != nil || !info.ModTime().Equal(stamp) || len(again.ReconciledApprovals) != 0 || again.Kanban.Changed {
				t.Fatalf("repeat rewrote task or board: %+v, %v", again, err)
			}
			// Even an older pending approval holds the task in the request state.
			v.write(t, "work/spec.md", strings.Replace(task.Content, "state: "+tc.status, "state: pending_approval", 1))
			v.write(t, "z-archive.md", strings.Replace(v.indexed(t, "OLD").Content, "verdict: changes_requested", "verdict: pending", 1))
			if r := syncWithBoard(t, v); len(r.ReconciledApprovals) != 0 || r.Kanban.CountsByLane["Pending Approval"] != 1 {
				t.Fatalf("advanced task with an open approval: %+v", r)
			}
		})
	}
}

func TestMutationsRejectDamagedTarget(t *testing.T) {
	v := newVault(t, false, false)
	const rel = "work/spec.md"
	v.write(t, rel, "---\nkind: task\nid: T\nstatus: todo\n---\n# Task\n")
	syncWithBoard(t, v)
	const damaged = "---\nkind: task\nid: T\ndecision: unknown\n---\n# Task\n"
	v.write(t, rel, damaged)
	v.write(t, "kanban.md", "## In Progress\n\n- [ ] [Task](work/spec.md)\n")
	before := v.snapshot(t)
	if _, err := workflow.RecordEvidence(t.Context(), v.root, v.cfg, v.st, workflow.RecordEvidenceInput{TaskID: "T"}); err == nil {
		t.Fatal("recorded evidence against a damaged task")
	}
	if _, err := workflow.SyncVault(t.Context(), v.root, v.cfg, v.st, workflow.SyncOptions{SyncKanban: true}); err == nil {
		t.Fatal("applied a card move to a damaged task")
	}
	v.requireUnchanged(t, before)
}

func TestReconcileIndexedApprovalDates(t *testing.T) {
	for _, tc := range []struct{ name, fields, winner string }{
		{"latest update", "updated_at: 2026-01-03\ncreated_at: 2025-01-01\n", "INDEXED"},
		{"creation only", "created_at: '2026-01-03'\n", "INDEXED"},
		{"legacy newer than update", "updated_at: '2025-01-01'\ncreated_at: 2030-01-01\n", "LEGACY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newVault(t, false, false)
			v.write(t, "task.md", "---\nkind: task\nid: T\nstatus: pending_approval\n---\n")
			v.write(t, "a.md", "---\nkind: approval\nid: INDEXED\ntask: T\ndecision: approved\n"+tc.fields+"---\n## 审批记录 · 2020-01-01\n")
			v.write(t, "z.md", "---\nkind: approval\nid: LEGACY\ntask: T\ndecision: changes_requested\n---\n提交时间：2026-01-02\n")
			r := syncWithBoard(t, v)
			if len(r.ReconciledApprovals) != 1 || r.ReconciledApprovals[0].ApprovalID != tc.winner {
				t.Fatalf("reconciled approvals = %+v, want %s", r.ReconciledApprovals, tc.winner)
			}
		})
	}
}
