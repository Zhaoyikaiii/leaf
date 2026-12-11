package workflow

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
	"time"

	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
	"theforest/cli/internal/vaultlock"
)

type ReviewItem struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Title string `json:"title"`
}

func reviewItem(n model.NoteSummary) ReviewItem {
	return ReviewItem{ID: n.NoteID, Path: n.RelPath, Title: n.Title}
}

type ReviewEvidence struct {
	ReviewItem
	Producer string `json:"producer,omitempty"`
	Result   string `json:"result,omitempty"`
	Summary  string `json:"summary"`
	Body     string `json:"body"`
}

type ApprovalReview struct {
	ReviewItem
	Task     ReviewItem             `json:"task"`
	Decision model.ApprovalDecision `json:"decision"`
	Body     string                 `json:"body"`
	Evidence []ReviewEvidence       `json:"evidence"`
	Revision string                 `json:"revision"`
}

type ApprovalQueue struct {
	Pending []ReviewItem    `json:"pending"`
	Ready   []ReviewItem    `json:"ready"`
	Review  *ApprovalReview `json:"review"`
}

// ReviewApprovals refreshes the local index only. Viewing an approval must never
// reconcile decisions, change the board, pull Git or start model inference.
func ReviewApprovals(ctx context.Context, root string, cfg model.VaultConfig, st *store.Store, identifier string) (ApprovalQueue, error) {
	ctx, unlock, err := vaultlock.Acquire(ctx, root)
	if err != nil {
		return ApprovalQueue{}, err
	}
	defer unlock()
	if _, err := st.SyncVault(store.DeferEmbeddings(ctx), root, cfg, false); err != nil {
		return ApprovalQueue{}, err
	}
	approvals, err := st.ListNotes(ctx, model.SearchFilter{Kind: model.NodeKindApproval, Limit: math.MaxInt}, cfg)
	if err != nil {
		return ApprovalQueue{}, err
	}
	ready, err := st.ListNotes(ctx, model.SearchFilter{Kind: model.NodeKindTask, ReadyOnly: true, Limit: math.MaxInt}, cfg)
	if err != nil {
		return ApprovalQueue{}, err
	}
	queue := ApprovalQueue{Pending: []ReviewItem{}, Ready: []ReviewItem{}}
	for _, n := range approvals {
		if n.Decision != nil && *n.Decision == model.ApprovalPending {
			queue.Pending = append(queue.Pending, reviewItem(n))
		}
	}
	for _, n := range ready {
		queue.Ready = append(queue.Ready, reviewItem(n))
	}
	if identifier == "" && len(queue.Pending) > 0 {
		identifier = queue.Pending[0].Path
	}
	if identifier != "" {
		queue.Review, err = readApprovalReview(ctx, root, cfg, st, identifier)
	}
	return queue, err
}

// Called with the vault locked and its index current, both when displaying a
// review and when a human submits it. Bind the revision to this vault as two
// bindings can contain identical copies of a task.
func readApprovalReview(ctx context.Context, root string, cfg model.VaultConfig, st *store.Store, identifier string) (*ApprovalReview, error) {
	approval, err := getNote(ctx, st, identifier)
	if err != nil {
		return nil, err
	}
	if approval.Kind != model.NodeKindApproval {
		return nil, fmt.Errorf("%q is not an approval", identifier)
	}
	graph, err := st.GraphNeighbors(ctx, approval.RelPath, 1)
	if err != nil {
		return nil, err
	}
	task := firstNote(linkedNotes(graph, model.RelationBelongsTo, model.NodeKindTask, true))
	if task == nil {
		return nil, fmt.Errorf("approval %q has no indexed task", approval.NoteID)
	}
	taskGraph, err := st.GraphNeighbors(ctx, task.RelPath, 1)
	if err != nil {
		return nil, err
	}
	notes := append(linkedNotes(graph, model.RelationEvidencedBy, model.NodeKindEvidence, true),
		linkedNotes(taskGraph, model.RelationEvidencedBy, model.NodeKindEvidence, true)...)
	date := func(n model.NoteSummary) time.Time {
		return model.WorkflowDate(n.Kind, n.CreatedAt, n.UpdatedAt, n.Headings, n.Summary)
	}
	slices.SortFunc(notes, func(a, b model.NoteSummary) int {
		return cmp.Or(date(b).Compare(date(a)), cmp.Compare(a.RelPath, b.RelPath))
	})
	notes = slices.CompactFunc(notes, func(a, b model.NoteSummary) bool { return a.RelPath == b.RelPath })
	review := ApprovalReview{ReviewItem: reviewItem(approval.NoteSummary), Task: reviewItem(*task),
		Body: parser.MarkdownBody(approval.Content), Evidence: []ReviewEvidence{}}
	if approval.Decision != nil {
		review.Decision = *approval.Decision
	}
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00", root, cfg.Kanban.ApprovedTaskStatus,
		approval.RelPath, approval.ContentHash, task.RelPath, task.ContentHash)
	keys := cfg.Schema.Frontmatter
	for _, n := range notes {
		doc, err := getNote(ctx, st, n.RelPath)
		if err != nil {
			return nil, err
		}
		producer, _ := doc.Frontmatter[keys.ProducerKey].(string)
		result, err := parser.EvidenceResult(doc.Content, keys.ResultKey)
		if err != nil {
			return nil, err
		}
		review.Evidence = append(review.Evidence, ReviewEvidence{ReviewItem: reviewItem(n), Producer: producer,
			Result: result, Summary: n.Summary, Body: parser.MarkdownBody(doc.Content)})
		fmt.Fprintf(digest, "%s\x00%s\x00", n.RelPath, n.ContentHash)
	}
	review.Revision = fmt.Sprintf("%x", digest.Sum(nil))
	return &review, nil
}
