package workflow

import (
	"context"
	"fmt"
	"strings"
	"time"

	"theforest/cli/ent/note"
	"theforest/cli/ent/relationedge"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
)

type ReconciledApproval struct {
	TaskID          string                 `json:"task_id"`
	TaskRelPath     string                 `json:"task_rel_path"`
	ApprovalID      string                 `json:"approval_id"`
	ApprovalRelPath string                 `json:"approval_rel_path"`
	Decision        model.ApprovalDecision `json:"decision"`
	OldStatus       string                 `json:"old_status"`
	NewStatus       string                 `json:"new_status"`
}

func latestDecidedApproval(approvals []model.NoteSummary) *model.NoteSummary {
	var latest *model.NoteSummary
	var date time.Time
	for i := range approvals {
		a := &approvals[i]
		if a.Decision != nil && *a.Decision == model.ApprovalPending {
			return nil
		}
		t := model.WorkflowDate(a.Kind, a.CreatedAt, a.UpdatedAt, a.Headings, a.Summary)
		if latest == nil || t.After(date) || t.Equal(date) && a.RelPath > latest.RelPath {
			latest, date = a, t
		}
	}
	return latest
}

func reconcileApprovals(ctx context.Context, root string, cfg model.VaultConfig, st *store.Store) ([]ReconciledApproval, error) {
	tasks, err := st.Ent().Note.Query().Where(note.KindEQ(model.NodeKindTask), note.StatusNotNil(),
		note.HasOutgoingEdgesWith(relationedge.RelationEQ(model.RelationReviewedBy))).
		Order(note.ByRelPath()).Select(note.FieldRelPath, note.FieldStatus).All(ctx)
	if err != nil {
		return nil, err
	}
	var edits []fileEdit
	var changes []ReconciledApproval
	requestState := strings.TrimSpace(cfg.Kanban.ApprovalRequestState)
	for _, task := range tasks {
		if !strings.EqualFold(strings.TrimSpace(*task.Status), requestState) {
			continue
		}
		rel := task.RelPath
		g, err := taskGraph(ctx, st, rel)
		if err != nil {
			return nil, err
		}
		a := latestDecidedApproval(linkedNotes(g, model.RelationReviewedBy, model.NodeKindApproval, true))
		if a == nil || a.Decision == nil {
			continue
		}
		status := cfg.Kanban.ApprovedTaskStatus
		if *a.Decision == model.ApprovalChangesRequested {
			status = cfg.Kanban.RejectedTaskStatus
		}
		if *g.Root.Status == status {
			continue
		}
		edit, err := taskStatusEdit(root, cfg.Schema.Frontmatter, g.Root, status)
		if err != nil {
			return nil, err
		}
		if parser.SHA256Hex([]byte(*edit.before)) != g.Root.ContentHash {
			return nil, fmt.Errorf("task %s changed during approval reconciliation; retry sync", rel)
		}
		edits = append(edits, edit)
		changes = append(changes, ReconciledApproval{
			TaskID: g.Root.NoteID, TaskRelPath: rel, ApprovalID: a.NoteID, ApprovalRelPath: a.RelPath,
			Decision: *a.Decision, OldStatus: *g.Root.Status, NewStatus: status,
		})
	}
	if len(edits) > 0 {
		if _, err := applyAndSync(ctx, root, cfg, st, edits); err != nil {
			return nil, err
		}
	}
	return changes, nil
}
