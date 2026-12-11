package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"leaf.local/app/internal/dbsql"
)

// Sync checks content hashes, so an editor preserving timestamps cannot hide
// an edit. Unchanged bytes never go through Goldmark or full-text tokenization.
func (s *Store) Sync(ctx context.Context, root string) error {
	_, err := s.Reconcile(ctx, root, nil)
	return err
}

// SyncPaths reconciles the current state of individual vault-relative Markdown
// files. A remove/create pair for an atomic save needs only the final path.
func (s *Store) SyncPaths(ctx context.Context, root string, paths []string) error {
	_, err := s.sync(ctx, root, paths, false)
	return err
}

type SyncResult struct {
	Paths           []string
	GraphRevision   int64
	TopologyChanged bool
	ChunksChanged   bool
	ExternalChanges bool // Another process advanced the shared cache.
}

// Reconcile returns the changes after the SQLite transaction and the graph
// update have both succeeded. A nil path list requests a full scan.
func (s *Store) Reconcile(ctx context.Context, root string, paths []string) (SyncResult, error) {
	return s.sync(ctx, root, paths, paths == nil)
}

func (s *Store) sync(ctx context.Context, root string, paths []string, full bool) (SyncResult, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	abs, err := filepath.Abs(root)
	if err != nil {
		return SyncResult{}, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return SyncResult{}, err
	}
	dir, err := os.OpenRoot(abs)
	if err != nil {
		return SyncResult{}, err
	}
	defer dir.Close()
	rules, schemaHash, err := loadSchema(dir)
	if err != nil {
		return SyncResult{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SyncResult{}, err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	if err = q.BindVault(ctx, abs); err != nil {
		return SyncResult{}, err
	}
	bound, err := q.BoundVault(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	if bound.Root != abs && !(runtime.GOOS == "windows" && strings.EqualFold(bound.Root, abs)) {
		return SyncResult{}, fmt.Errorf("index belongs to %q; requested %q", bound.Root, abs)
	}
	batch := scanBatch{
		dir: dir, q: q, known: map[string]string{}, changed: map[string]bool{},
		rules: rules, reclassify: bound.SchemaHash != schemaHash,
	}
	if full || batch.reclassify {
		err = batch.scanAll(ctx)
	} else {
		err = batch.scanPaths(ctx, paths)
	}
	if err != nil {
		return SyncResult{}, err
	}
	for p := range batch.known {
		if err = batch.markOwned(ctx, p); err != nil {
			return SyncResult{}, err
		}
		if _, err = q.DeleteNote(ctx, p); err != nil {
			return SyncResult{}, err
		}
		batch.changed[p] = true
		batch.paths = append(batch.paths, p)
		batch.chunksChanged = true
		batch.destinationsChanged = true
	}
	if batch.reclassify {
		folders, err := json.Marshal(rules.folders)
		if err != nil {
			return SyncResult{}, err
		}
		if err := q.SetSchemaHash(ctx, dbsql.SetSchemaHashParams{SchemaHash: schemaHash, FolderHierarchies: string(folders)}); err != nil {
			return SyncResult{}, err
		}
	}
	revision := bound.GraphRevision
	external := revision != s.graphRevision
	refresh := external || batch.reclassify
	if len(batch.changed) == 0 && !refresh {
		if err := tx.Commit(); err != nil {
			return SyncResult{}, err
		}
		return SyncResult{GraphRevision: revision}, nil
	}
	if len(batch.changed) != 0 {
		if err = relink(ctx, q, batch.changed, batch.destinationsChanged); err != nil {
			return SyncResult{}, err
		}
	}
	if len(batch.changed) > 0 || batch.reclassify {
		if err = q.AdvanceGraphRevision(ctx); err != nil {
			return SyncResult{}, err
		}
		revision++
	}
	topologyChanged, err := s.commitGraph(ctx, tx, batch.changed, refresh)
	if err != nil {
		return SyncResult{}, err
	}
	s.graphRevision = revision
	slices.Sort(batch.paths)
	return SyncResult{
		Paths: batch.paths, GraphRevision: revision, TopologyChanged: topologyChanged,
		ChunksChanged: batch.chunksChanged, ExternalChanges: external,
	}, nil
}

func flag(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

type scanBatch struct {
	dir                 *os.Root
	q                   *dbsql.Queries
	known               map[string]string // Remaining entries after the scan are removed.
	changed             map[string]bool
	paths               []string
	chunksChanged       bool
	rules               *Schema
	reclassify          bool
	destinationsChanged bool
}

func (b *scanBatch) scanAll(ctx context.Context) error {
	previous, err := b.q.NoteHashes(ctx)
	if err != nil {
		return err
	}
	for _, n := range previous {
		b.known[n.Path] = n.ContentHash
	}
	return fs.WalkDir(b.dir.FS(), ".", func(p string, d fs.DirEntry, scanErr error) error {
		if scanErr != nil {
			return scanErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if b.rules.IsIgnored(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() || !markdownPath(p) {
			return nil
		}
		return b.read(ctx, p)
	})
}

func (b *scanBatch) scanPaths(ctx context.Context, paths []string) error {
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if !fs.ValidPath(p) || filepath.ToSlash(p) != p || !filepath.IsLocal(filepath.FromSlash(p)) {
			return fmt.Errorf("invalid relative Markdown path %q", p)
		}
		if seen[p] || !markdownPath(p) || b.rules.IsIgnored(p) {
			continue
		}
		seen[p] = true
		n, err := b.q.NoteHash(ctx, p)
		if err == nil {
			b.known[p] = n
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		regular, err := regularNote(b.dir, p)
		if err != nil {
			return err
		}
		if regular {
			if err = b.read(ctx, p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// Match WalkDir's treatment of symlinks, including
// intermediate directory components replaced since fsnotify reported the event.
func regularNote(dir *os.Root, p string) (bool, error) {
	parts := strings.Split(p, "/")
	var prefix string
	for i, part := range parts {
		prefix = filepath.Join(prefix, part)
		info, err := dir.Lstat(prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if i == len(parts)-1 {
			return info.Mode().IsRegular(), nil
		}
		if !info.IsDir() {
			return false, nil
		}
	}
	return false, nil
}

func (b *scanBatch) read(ctx context.Context, p string) error {
	raw, err := b.dir.ReadFile(filepath.FromSlash(p))
	if err != nil {
		return err
	}
	if !utf8.Valid(raw) {
		return nil
	}
	hash := digest(raw)
	old, exists := b.known[p]
	delete(b.known, p)
	if hash == old && !b.reclassify {
		return nil
	}
	if err := b.putNote(ctx, b.rules.Parse(p, raw), hash, exists, hash == old); err != nil {
		return fmt.Errorf("index %s: %w", p, err)
	}
	b.changed[p] = true
	b.paths = append(b.paths, p)
	b.chunksChanged = b.chunksChanged || hash != old
	return nil
}

func (b *scanBatch) putNote(ctx context.Context, p parsed, hash string, exists, metadataOnly bool) error {
	n := p.note
	q := b.q
	headings, err := json.Marshal(n.Headings)
	if err != nil {
		return err
	}
	if !exists {
		b.destinationsChanged = true
	} else if !b.destinationsChanged {
		same, err := q.SameDestination(ctx, dbsql.SameDestinationParams{Title: n.Title, Headings: string(headings), Path: n.Path})
		if err != nil {
			return err
		}
		b.destinationsChanged = same == 0
	}
	tags, err := json.Marshal(n.Tags)
	if err != nil {
		return err
	}
	if metadataOnly {
		err = q.ReclassifyNote(ctx, dbsql.ReclassifyNoteParams{Path: n.Path, NodeType: n.NodeType, Tags: string(tags)})
	} else {
		err = q.UpsertNote(ctx, dbsql.UpsertNoteParams{
			Path: n.Path, Title: n.Title, Content: n.Content, ContentHash: hash,
			Headings: string(headings), NodeType: n.NodeType, Tags: string(tags),
		})
	}
	if err != nil {
		return err
	}
	if exists {
		if err := b.markOwned(ctx, n.Path); err != nil {
			return err
		}
		if err = q.DeleteNoteLinks(ctx, n.Path); err != nil {
			return err
		}
		if !metadataOnly {
			if err = q.DeleteNoteChunks(ctx, n.Path); err != nil {
				return err
			}
		}
	}
	for i, l := range n.Links {
		if err = q.InsertLink(ctx, dbsql.InsertLinkParams{
			Origin: n.Path, Source: l.Source, RawSource: l.RawSource, Snippet: l.Snippet, IsHierarchy: flag(l.IsHierarchy), Ordinal: int64(i), Kind: l.Kind, Label: l.Label, Raw: l.Raw,
			Fragment: l.Fragment, Relation: l.Relation, Hierarchy: l.Hierarchy, TreeScope: l.TreeScope,
		}); err != nil {
			return err
		}
	}
	if metadataOnly {
		return nil
	}
	for i, c := range p.chunks {
		if err = q.InsertChunk(ctx, dbsql.InsertChunkParams{
			Path: n.Path, Ordinal: int64(i), Heading: c.heading,
			Content: c.content, ContentHash: digest([]byte(c.content)),
		}); err != nil {
			return err
		}
	}
	return nil
}

// Deleting a declaration can invalidate the outgoing adjacency of another note.
func (b *scanBatch) markOwned(ctx context.Context, origin string) error {
	sources, err := b.q.OwnedSources(ctx, origin)
	if err != nil {
		return err
	}
	for _, source := range sources {
		b.changed[source] = true
	}
	return nil
}
