package store

import (
	"context"
	"slices"
	"strings"

	"theforest/cli/ent"
	"theforest/cli/ent/boardbaseline"
	"theforest/cli/ent/note"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
)

type fileStatsKey struct{}

// OnIndexedFiles supplies the metadata observed by each successful index
// transaction. Long-lived readers use the last commit as their baseline.
func OnIndexedFiles(ctx context.Context, publish func(map[string]parser.FileStat)) context.Context {
	return context.WithValue(ctx, fileStatsKey{}, publish)
}

func captureFileStats(ctx context.Context, files []parser.DiscoveredFile) (func(), error) {
	publish, _ := ctx.Value(fileStatsKey{}).(func(map[string]parser.FileStat))
	if publish == nil {
		return nil, nil
	}
	stats := make(map[string]parser.FileStat, len(files))
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stamp, err := f.Stat()
		if err != nil {
			return nil, err
		}
		stats[f.RelPath] = stamp
	}
	return func() { publish(stats) }, nil
}

// Preserve an existing board before an index-only refresh (including a full
// rebuild) can replace the note's contents with an unapplied editor change.
func rememberBoard(ctx context.Context, tx *ent.Tx, defaultRel string, ack boardVersion) error {
	if ack.rel != "" {
		if err := acknowledgeBoard(ctx, tx, ack); err != nil || ack.rel == defaultRel {
			return err
		}
	}
	exists, err := tx.BoardBaseline.Query().Where(boardbaseline.IDEQ(defaultRel)).Exist(ctx)
	if err != nil || exists {
		return err
	}
	n, err := tx.Note.Query().Where(note.RelPathEQ(defaultRel)).
		Select(note.FieldContentHash, note.FieldContent).Only(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.BoardBaseline.Create().SetID(defaultRel).SetContentHash(n.ContentHash).SetContent(n.Content).Exec(ctx)
}

func acknowledgeBoard(ctx context.Context, tx *ent.Tx, board boardVersion) error {
	hash := parser.SHA256Hex(board.raw)
	old, err := tx.BoardBaseline.Query().Where(boardbaseline.IDEQ(board.rel)).Select(boardbaseline.FieldContentHash).Only(ctx)
	if ent.IsNotFound(err) {
		return tx.BoardBaseline.Create().SetID(board.rel).SetContentHash(hash).SetContent(string(board.raw)).Exec(ctx)
	}
	if err != nil || old.ContentHash == hash {
		return err
	}
	return tx.BoardBaseline.UpdateOneID(board.rel).SetContentHash(hash).SetContent(string(board.raw)).Exec(ctx)
}

func removeMissingBoards(ctx context.Context, tx *ent.Tx, files []parser.DiscoveredFile) error {
	paths, err := tx.BoardBaseline.Query().IDs(ctx)
	if err != nil {
		return err
	}
	for _, rel := range paths {
		_, found := slices.BinarySearchFunc(files, rel, func(f parser.DiscoveredFile, path string) int {
			return strings.Compare(f.RelPath, path)
		})
		if !found {
			if err := tx.BoardBaseline.DeleteOneID(rel).Exec(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// BoardIsCurrent checks both the indexed bytes and the last applied/rendered
// version. Index-only syncs update only the Note.
func (s *Store) BoardIsCurrent(ctx context.Context, rel, hash string) (bool, error) {
	indexed, err := s.client.Note.Query().Where(note.RelPathEQ(rel), note.ContentHashEQ(hash)).Exist(ctx)
	if err != nil || !indexed {
		return false, err
	}
	dirty, err := s.client.BoardBaseline.Query().Where(boardbaseline.IDEQ(rel), boardbaseline.ContentHashNEQ(hash)).Exist(ctx)
	return !dirty, err
}

// PreviousBoard falls back to the indexed note when upgrading a vault that
// has never recorded a board baseline.
func (s *Store) PreviousBoard(ctx context.Context, indexed *model.NoteDetail) (string, error) {
	b, err := s.client.BoardBaseline.Query().Where(boardbaseline.IDEQ(indexed.RelPath)).Select(boardbaseline.FieldContent).Only(ctx)
	if ent.IsNotFound(err) {
		return indexed.Content, nil
	}
	if err != nil {
		return "", err
	}
	return b.Content, nil
}
