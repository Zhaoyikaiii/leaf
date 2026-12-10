package workflow

import (
	"context"
	"fmt"

	"theforest/cli/internal/gitops"
	"theforest/cli/internal/kanban"
	"theforest/cli/internal/model"
	"theforest/cli/internal/store"
)

type SyncOptions struct {
	Pull        bool
	AutoStash   bool
	FullRebuild bool
	SyncKanban  bool
}

type VaultSyncResult struct {
	Pull   *gitops.PullReport `json:"pull,omitempty"`
	Index  model.SyncReport   `json:"index"`
	Kanban *kanban.SyncReport `json:"kanban,omitempty"`
}

// SyncVault pulls any requested upstream changes before indexing the working tree
// and rendering the board from the updated index.
func SyncVault(ctx context.Context, root string, cfg model.VaultConfig, st *store.Store, opts SyncOptions) (VaultSyncResult, error) {
	var result VaultSyncResult
	if opts.Pull {
		pull, err := gitops.PullRebase(root, cfg.Sync.Remote, cfg.Sync.Branch, opts.AutoStash)
		if err != nil {
			return result, err
		}
		result.Pull = &pull
	}
	index, err := st.SyncVault(ctx, root, cfg, opts.FullRebuild)
	if err != nil {
		return result, fmt.Errorf("sync index: %w", err)
	}
	result.Index = index
	if opts.SyncKanban {
		board, err := kanban.Sync(ctx, root, cfg, st, "", "", "")
		if err != nil {
			return result, fmt.Errorf("sync kanban: %w", err)
		}
		result.Kanban = &board
	}
	return result, nil
}
