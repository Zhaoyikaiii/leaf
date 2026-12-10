package mcpserver

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"theforest/cli/internal/config"
	"theforest/cli/internal/embedding"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
	"theforest/cli/internal/vaultlock"
	"theforest/cli/internal/workflow"
)

type fileStat = parser.FileStat
type fileSnapshot map[string]fileStat

var configRel = filepath.ToSlash(config.ConfigPath(""))

const maxRefreshAttempts = 4

// ErrVaultUnstable means external edits outlasted this refresh's retry budget.
var ErrVaultUnstable = errors.New("vault kept changing during indexing; retry when edits settle")

func configStat(root string) (fileStat, error) {
	info, err := os.Stat(config.ConfigPath(root))
	if errors.Is(err, fs.ErrNotExist) {
		return fileStat{Size: -1}, nil
	}
	if err != nil {
		return fileStat{}, err
	}
	return fileStat{ModTimeUnixNano: info.ModTime().UnixNano(), Size: info.Size()}, nil
}

func (s *Server) scan(ctx context.Context) (fileSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfgStat, err := configStat(s.vaultRoot)
	if err != nil {
		return nil, err
	}
	stats := fileSnapshot{configRel: cfgStat}
	err = parser.WalkMarkdownFiles(s.vaultRoot, s.cfg.Index.IgnoreDirs, func(f parser.DiscoveredFile) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		stat, err := f.Stat()
		if err == nil {
			stats[f.RelPath] = stat
		}
		return err
	})
	return stats, err
}

func (s *Server) ensureFresh(ctx context.Context) error {
	s.mu.RLock()
	current, err := s.scan(ctx)
	clean := maps.Equal(s.snapshot, current)
	s.mu.RUnlock()
	if err != nil || clean {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, unlock, err := vaultlock.Acquire(ctx, s.vaultRoot)
	if err != nil {
		return err
	}
	defer unlock()
	return s.refreshLocked(ctx, false)
}

// reloadConfig switches the store as well if the configured database moved.
// Keep the stat for the configuration actually loaded, including its absence.
func (s *Server) reloadConfig(ctx context.Context) error {
	stamp, err := configStat(s.vaultRoot)
	if err != nil || s.st != nil && stamp == s.cfgStat {
		return err
	}
	cfg, err := config.Load(s.vaultRoot)
	if err != nil {
		return err
	}
	dbPath := config.ResolvedDBPath(s.vaultRoot, cfg)
	if s.st == nil || dbPath != config.ResolvedDBPath(s.vaultRoot, s.cfg) {
		st, err := store.OpenVault(ctx, s.vaultRoot, cfg)
		if err != nil {
			return err
		}
		if s.st != nil {
			if err := s.st.Close(); err != nil {
				return errors.Join(err, st.Close())
			}
		}
		s.st = st
	} else if cfg.Embedding != s.cfg.Embedding {
		if err := s.st.SetEmbedder(embedding.NewHugotEmbedder(s.vaultRoot, cfg.Embedding)); err != nil {
			return err
		}
	}
	s.cfg, s.cfgStat, s.snapshot = cfg, stamp, nil
	return nil
}

// Called with exclusive ownership of both server state and the vault. A
// second metadata scan lets concurrent readers share one incremental sync.
func (s *Server) refreshLocked(ctx context.Context, forApproval bool) error {
	var approvalSnapshot fileSnapshot
	for attempt := 0; ; attempt++ {
		if err := s.reloadConfig(ctx); err != nil {
			return err
		}
		before, err := s.scan(ctx)
		deferEmbeddings := forApproval && s.cfg.Workflow.AutoApprove.Enabled
		if err != nil || maps.Equal(before, s.snapshot) || (deferEmbeddings && maps.Equal(before, approvalSnapshot)) {
			return err
		}
		if attempt == maxRefreshAttempts {
			return ErrVaultUnstable
		}
		target := &s.snapshot
		indexCtx := ctx
		if deferEmbeddings {
			// Policy decisions use current Markdown. Keep this snapshot local
			// so normal refreshes can still backfill after a failed approval.
			target = &approvalSnapshot
			indexCtx = store.DeferEmbeddings(ctx)
			s.snapshot = nil
		}
		indexCtx, publish := s.trackIndex(indexCtx, target)
		if _, err := workflow.SyncVault(indexCtx, s.vaultRoot, s.cfg, s.st, workflow.SyncOptions{}); err != nil {
			return err
		}
		publish()
		// Recheck the committed snapshot. A file can change during indexing
		// without its editor participating in the vault lock.
	}
}

// Publish exactly the file set and stats seen by the last committed sync,
// including nested board renders and reconciliations. A later disk edit
// stays visible on the next scan, even if it raced a successful write tool.
func (s *Server) trackIndex(ctx context.Context, target *fileSnapshot) (context.Context, func()) {
	var latest fileSnapshot
	ctx = store.OnIndexedFiles(ctx, func(files map[string]parser.FileStat) {
		files[configRel] = s.cfgStat
		latest = files
	})
	return ctx, func() {
		if latest != nil {
			*target = latest
		}
	}
}
