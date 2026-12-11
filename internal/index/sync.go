package index

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"leaf.local/app/ent"
	chunkent "leaf.local/app/ent/chunk"
	"leaf.local/app/ent/link"
	"leaf.local/app/ent/note"
)

func ignoredDir(name string) bool {
	switch strings.ToLower(name) {
	case ".git", ".obsidian", ".forest", ".trash", "node_modules":
		return true
	}
	return false
}

// Sync checks content hashes, so an editor preserving timestamps cannot hide
// an edit. Unchanged bytes never go through Goldmark or full-text tokenization.
func (s *Store) Sync(ctx context.Context, root string) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return err
	}
	dir, err := os.OpenRoot(abs)
	if err != nil {
		return err
	}
	defer dir.Close()
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	bound, err := tx.Vault.Get(ctx, 1)
	switch {
	case ent.IsNotFound(err):
		if err = tx.Vault.Create().SetID(1).SetRoot(abs).Exec(ctx); err != nil {
			return err
		}
	case err != nil:
		return err
	case bound.Root != abs && !(runtime.GOOS == "windows" && strings.EqualFold(bound.Root, abs)):
		return fmt.Errorf("index belongs to %q; requested %q", bound.Root, abs)
	}
	previous, err := tx.Note.Query().Select(note.FieldID, note.FieldContentHash).All(ctx)
	if err != nil {
		return err
	}
	known := make(map[string]string, len(previous))
	for _, n := range previous {
		known[n.ID] = n.ContentHash
	}
	changed := false
	err = fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, scanErr error) error {
		if scanErr != nil {
			return scanErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			if p != "." && ignoredDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !markdownPath(p) {
			return nil
		}
		raw, err := dir.ReadFile(filepath.FromSlash(p))
		if err != nil {
			return err
		}
		if !utf8.Valid(raw) {
			return nil
		}
		hash := digest(raw)
		old, exists := known[p]
		delete(known, p)
		if hash == old {
			return nil
		}
		if err = putNote(ctx, tx, parse(p, raw), hash, exists); err != nil {
			return fmt.Errorf("index %s: %w", p, err)
		}
		changed = true
		return nil
	})
	if err != nil {
		return err
	}
	for p := range known {
		if err = tx.Note.DeleteOneID(p).Exec(ctx); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		if err = relink(ctx, tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func putNote(ctx context.Context, tx *ent.Tx, p parsed, hash string, exists bool) error {
	n := p.note
	if exists {
		if err := tx.Note.UpdateOneID(n.Path).SetTitle(n.Title).SetContent(n.Content).SetContentHash(hash).SetHeadings(n.Headings).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.Link.Delete().Where(link.SourceEQ(n.Path)).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.Chunk.Delete().Where(chunkent.PathEQ(n.Path)).Exec(ctx); err != nil {
			return err
		}
	} else {
		if err := tx.Note.Create().SetID(n.Path).SetTitle(n.Title).SetContent(n.Content).SetContentHash(hash).SetHeadings(n.Headings).Exec(ctx); err != nil {
			return err
		}
	}
	// Bound variables in each INSERT independently of a note's link count.
	const batch = 200
	for start := 0; start < len(n.Links); start += batch {
		items := n.Links[start:min(start+batch, len(n.Links))]
		builds := make([]*ent.LinkCreate, len(items))
		for i, l := range items {
			builds[i] = tx.Link.Create().SetSource(n.Path).SetOrdinal(start + i).SetKind(l.Kind).SetLabel(l.Label).SetRaw(l.Raw).SetFragment(l.Fragment)
		}
		if err := tx.Link.CreateBulk(builds...).Exec(ctx); err != nil {
			return err
		}
	}
	for start := 0; start < len(p.chunks); start += batch {
		items := p.chunks[start:min(start+batch, len(p.chunks))]
		builds := make([]*ent.ChunkCreate, len(items))
		for i, c := range items {
			builds[i] = tx.Chunk.Create().SetPath(n.Path).SetOrdinal(start + i).SetHeading(c.heading).SetContent(c.content).SetContentHash(digest([]byte(c.content)))
		}
		if err := tx.Chunk.CreateBulk(builds...).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}
