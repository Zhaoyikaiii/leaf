package workflow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"theforest/cli/internal/gitops"
	"theforest/cli/internal/kanban"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
	"theforest/cli/internal/vaultlock"
)

type SyncOptions struct {
	Pull         bool
	AutoStash    bool
	FullRebuild  bool
	SyncKanban   bool
	SuggestLinks bool
}

type VaultSyncResult struct {
	Pull                *gitops.PullReport     `json:"pull,omitempty"`
	Index               model.SyncReport       `json:"index"`
	Kanban              *kanban.SyncReport     `json:"kanban,omitempty"`
	KanbanApply         *kanban.ApplyReport    `json:"kanban_apply,omitempty"`
	ReconciledApprovals []ReconciledApproval   `json:"reconciled_approvals,omitempty"`
	SemanticSuggestions []model.LinkSuggestion `json:"semantic_suggestions,omitempty"`
}

// SyncVault pulls any requested upstream changes before indexing the working tree
// and rendering the board from the updated index.
func SyncVault(ctx context.Context, root string, cfg model.VaultConfig, st *store.Store, opts SyncOptions) (VaultSyncResult, error) {
	var result VaultSyncResult
	ctx, unlock, err := vaultlock.Acquire(ctx, root)
	if err != nil {
		return result, err
	}
	defer unlock()
	if opts.Pull {
		pull, err := gitops.PullRebase(root, cfg.Sync.Remote, cfg.Sync.Branch, opts.AutoStash, gitops.CallerWillSync)
		if err != nil {
			return result, err
		}
		result.Pull = &pull
	}
	if opts.SyncKanban {
		result.KanbanApply, err = applyChangedBoard(ctx, root, cfg, st)
		if err != nil {
			return result, fmt.Errorf("apply kanban: %w", err)
		}
	}
	result.Index, err = st.SyncVault(ctx, root, cfg, opts.FullRebuild)
	if err != nil {
		return result, fmt.Errorf("sync index: %w", err)
	}
	result.ReconciledApprovals, err = reconcileApprovals(ctx, root, cfg, st)
	if err != nil {
		return result, fmt.Errorf("reconcile approvals: %w", err)
	}
	if opts.SyncKanban {
		board, err := kanban.Sync(ctx, root, cfg, st, "", "", "")
		if err != nil {
			return result, fmt.Errorf("sync kanban: %w", err)
		}
		result.Kanban = &board
	}
	if opts.SuggestLinks {
		result.SemanticSuggestions, err = st.SuggestLinks(ctx)
	}
	return result, err
}

func applyChangedBoard(ctx context.Context, root string, cfg model.VaultConfig, st *store.Store) (*kanban.ApplyReport, error) {
	rel, err := kanban.BoardPath(cfg, "")
	if err != nil {
		return nil, err
	}
	indexed, err := st.GetNote(ctx, rel)
	if err != nil || indexed == nil || indexed.RelPath != rel {
		return nil, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	raw, err := dir.ReadFile(filepath.FromSlash(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hash := parser.SHA256Hex(raw)
	if hash == indexed.ContentHash {
		// An intervening index-only sync may already have seen this edit.
		current, err := st.BoardIsCurrent(ctx, rel, hash)
		if err != nil || current {
			return nil, err
		}
	}
	previous, err := st.PreviousBoard(ctx, indexed)
	if err != nil {
		return nil, err
	}
	report, err := kanban.ApplyBoard(ctx, root, cfg, st, "", previous)
	if err != nil && !errors.Is(err, store.ErrIndexCommitted) {
		return nil, err
	}
	return &report, err
}
