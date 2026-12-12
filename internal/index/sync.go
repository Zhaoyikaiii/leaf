package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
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
	var plan *scanPlan
	for ctx.Err() == nil {
		if plan == nil {
			plan, err = s.prepareScan(ctx, abs, dir, paths, full)
			if err != nil {
				return SyncResult{}, err
			}
		}
		result, stale, err := s.commitWithRetry(ctx, abs, plan)
		if errors.Is(err, errScanBaselineChanged) {
			plan = nil
			continue
		}
		if err != nil || len(stale) == 0 {
			return result, err
		}
		// Reparse only the files that raced this attempt. The writer is
		// released, and the next attempt checks the whole batch again.
		if err := plan.refresh(ctx, stale); err != nil {
			return SyncResult{}, err
		}
	}
	return SyncResult{}, ctx.Err()
}

var errScanBaselineChanged = errors.New("index or schema changed during the scan")

func (s *Store) commitWithRetry(ctx context.Context, root string, plan *scanPlan) (SyncResult, []string, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return SyncResult{}, nil, err
	}
	defer conn.Close()
	result, stale, err := s.commitScan(ctx, root, plan, conn.BeginTx)
	// Retry a small conflict set once without rejoining the local writer
	// queue. The failed transaction has rolled back, so other processes
	// can still write while these files are read and parsed again.
	const maxReservedRetryPaths = 32
	if err != nil || len(stale) == 0 || len(stale) > maxReservedRetryPaths {
		return result, stale, err
	}
	if err := plan.refresh(ctx, stale); err != nil {
		return SyncResult{}, nil, err
	}
	return s.commitScan(ctx, root, plan, conn.BeginTx)
}

func (s *Store) commitScan(ctx context.Context, root string, plan *scanPlan, begin func(context.Context, *sql.TxOptions) (*sql.Tx, error)) (SyncResult, []string, error) {
	tx, err := begin(ctx, nil)
	if err != nil {
		return SyncResult{}, nil, err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	bound, err := readBoundVault(ctx, q, root)
	if err != nil {
		return SyncResult{}, nil, err
	}
	rawSchema, err := readSchema(plan.dir)
	if err != nil {
		return SyncResult{}, nil, err
	}
	if bound != plan.baseline || schemaDigest(rawSchema) != plan.schemaHash {
		return SyncResult{}, nil, errScanBaselineChanged
	}
	// Leaf edits and archives serialize on this writer, but can change
	// files without advancing graph_revision. Check the exact bytes or
	// absence of each pending change before modifying the index.
	stale, err := plan.staleNotes(ctx)
	if len(stale) != 0 || err != nil {
		return SyncResult{}, stale, err
	}
	if bound.Root == "" {
		if err := q.BindVault(ctx, root); err != nil {
			return SyncResult{}, nil, err
		}
	}
	if plan.rules.Lint.Enforce {
		if err := lintErrors(plan.lintIssues); err != nil {
			return SyncResult{}, nil, err
		}
	}
	result, err := s.applyScan(ctx, tx, plan)
	return result, nil, err
}

func (s *Store) applyScan(ctx context.Context, tx *sql.Tx, plan *scanPlan) (SyncResult, error) {
	q := dbsql.New(tx)
	batch := scanBatch{q: q, changed: make(map[string]bool, len(plan.changes))}
	for p, change := range plan.changes {
		if change.hash == "" {
			if err := batch.markOwned(ctx, p); err != nil {
				return SyncResult{}, err
			}
			if _, err := q.DeleteNote(ctx, p); err != nil {
				return SyncResult{}, err
			}
			batch.destinationsChanged = true
		} else if err := batch.putNote(ctx, change.note, change.hash, change.previous != "", change.hash == change.previous); err != nil {
			return SyncResult{}, fmt.Errorf("index %s: %w", p, err)
		}
		batch.changed[p] = true
		batch.paths = append(batch.paths, p)
		batch.chunksChanged = batch.chunksChanged || change.hash != change.previous
	}
	reclassify := plan.schemaHash != plan.baseline.SchemaHash
	if reclassify {
		folders, err := json.Marshal(plan.rules.folders)
		if err != nil {
			return SyncResult{}, err
		}
		properties, err := json.Marshal(plan.rules.Properties)
		if err != nil {
			return SyncResult{}, err
		}
		if err := q.SetSchemaHash(ctx, dbsql.SetSchemaHashParams{
			SchemaHash: plan.schemaHash, PropertySchema: string(properties), FolderHierarchies: string(folders), SupersessionRelation: plan.rules.SupersessionRelation,
		}); err != nil {
			return SyncResult{}, err
		}
	}
	revision := plan.baseline.GraphRevision
	external := revision != s.GraphRevision()
	refresh := external || reclassify
	if len(batch.changed) == 0 && !refresh {
		if err := tx.Commit(); err != nil {
			return SyncResult{}, err
		}
		return SyncResult{GraphRevision: revision}, nil
	}
	if len(batch.changed) != 0 {
		if err := relink(ctx, q, batch.changed, batch.destinationsChanged); err != nil {
			return SyncResult{}, err
		}
	}
	if len(batch.changed) > 0 || reclassify {
		if err := q.AdvanceGraphRevision(ctx); err != nil {
			return SyncResult{}, err
		}
		revision++
	}
	topologyChanged, err := s.commitGraph(ctx, tx, batch.changed, refresh, revision)
	if err != nil {
		return SyncResult{}, err
	}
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

type scanPlan struct {
	dir        *os.Root
	rules      *Schema
	schemaHash string
	baseline   dbsql.BoundVaultRow
	full       bool
	changes    map[string]noteChange
	lintNotes  map[string]parsed
	lintIssues []LintIssue
}

type noteChange struct {
	previous string
	hash     string // Empty means the note should be removed from the index.
	note     parsed
}

func readBoundVault(ctx context.Context, q *dbsql.Queries, root string) (dbsql.BoundVaultRow, error) {
	bound, err := q.BoundVault(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbsql.BoundVaultRow{}, nil
	}
	if err != nil {
		return dbsql.BoundVaultRow{}, err
	}
	if bound.Root != root && !(runtime.GOOS == "windows" && strings.EqualFold(bound.Root, root)) {
		return dbsql.BoundVaultRow{}, fmt.Errorf("index belongs to %q; requested %q", bound.Root, root)
	}
	return bound, nil
}

func (s *Store) prepareScan(ctx context.Context, root string, dir *os.Root, paths []string, full bool) (*scanPlan, error) {
	rules, schemaHash, err := loadSchema(dir)
	if err != nil {
		return nil, err
	}
	plan := &scanPlan{dir: dir, rules: rules, schemaHash: schemaHash, changes: make(map[string]noteChange)}
	if rules.Lint.Enforce {
		plan.lintNotes = make(map[string]parsed)
	}
	known, err := s.readScanBaseline(ctx, root, plan, paths, full)
	if err != nil {
		return nil, err
	}
	if plan.full {
		if err := plan.scanAll(ctx, known); err != nil {
			return nil, err
		}
		return plan, plan.analyzeLint(ctx)
	}
	for p, previous := range known {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, err := plan.readPath(p, nil)
		if err != nil {
			return nil, err
		}
		plan.stage(p, previous, raw)
	}
	return plan, nil
}

// Read the vault revision and hashes from one SQLite snapshot. Release its
// connection before walking the filesystem or parsing Markdown.
func (s *Store) readScanBaseline(ctx context.Context, root string, plan *scanPlan, paths []string, full bool) (map[string]string, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	plan.baseline, err = readBoundVault(ctx, q, root)
	if err != nil {
		return nil, err
	}
	plan.full = full || plan.rules.Lint.Enforce || plan.schemaHash != plan.baseline.SchemaHash
	known := make(map[string]string)
	if plan.full {
		previous, err := q.NoteHashes(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range previous {
			known[p.Path] = p.ContentHash
		}
	} else {
		for _, p := range paths {
			if !fs.ValidPath(p) || filepath.ToSlash(p) != p || !filepath.IsLocal(filepath.FromSlash(p)) {
				return nil, fmt.Errorf("invalid relative Markdown path %q", p)
			}
			if _, seen := known[p]; seen || !markdownPath(p) || plan.rules.IsIgnored(p) {
				continue
			}
			hash, err := q.NoteHash(ctx, p)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			known[p] = hash
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return known, nil
}

func (p *scanPlan) scanAll(ctx context.Context, known map[string]string) error {
	err := walkMarkdown(ctx, p.dir, p.rules, func(name string) error {
		raw, err := readScanNote(p.dir, name)
		if err != nil {
			return err
		}
		p.stage(name, known[name], raw)
		delete(known, name)
		return nil
	})
	if err != nil {
		return err
	}
	for name, previous := range known {
		p.stage(name, previous, nil)
	}
	return nil
}

func (p *scanPlan) stage(name, previous string, raw []byte) {
	hash := ""
	var note parsed
	if raw != nil {
		hash = digest(raw)
	}
	if p.lintNotes != nil {
		if raw == nil {
			delete(p.lintNotes, name)
		} else {
			note = p.rules.parseNote(name, raw, hash != previous)
			metadata := note
			metadata.chunks = nil
			p.lintNotes[name] = metadata
		}
	}
	if hash == previous && (raw == nil || p.schemaHash == p.baseline.SchemaHash) {
		delete(p.changes, name)
		return
	}
	change := noteChange{previous: previous, hash: hash}
	if raw != nil {
		if p.lintNotes == nil {
			note = p.rules.parseNote(name, raw, hash != previous)
		}
		change.note = note
	}
	p.changes[name] = change
}

func (p *scanPlan) analyzeLint(ctx context.Context) error {
	if p.lintNotes == nil {
		return nil
	}
	var err error
	p.lintIssues, err = p.rules.lintNotes(ctx, p.lintNotes)
	return err
}

func (p *scanPlan) refresh(ctx context.Context, names []string) error {
	var directories map[string][]fs.DirEntry
	if p.full {
		directories = make(map[string][]fs.DirEntry)
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := p.readPath(name, directories)
		if err != nil {
			return err
		}
		p.stage(name, p.changes[name].previous, raw)
	}
	return p.analyzeLint(ctx)
}

func (p *scanPlan) staleNotes(ctx context.Context) ([]string, error) {
	var stale []string
	directories := make(map[string][]fs.DirEntry)
	for name, change := range p.changes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var exact map[string][]fs.DirEntry
		if p.full && change.hash == "" {
			// WalkDir tracks real names. An old spelling may still open on
			// case-insensitive volumes after a case-only rename.
			exact = directories
		}
		raw, err := p.readPath(name, exact)
		if err != nil {
			return nil, err
		}
		if raw == nil && change.hash != "" || raw != nil && digest(raw) != change.hash {
			stale = append(stale, name)
		}
	}
	return stale, nil
}

func (p *scanPlan) readPath(name string, exact map[string][]fs.DirEntry) ([]byte, error) {
	if p.rules.IsIgnored(name) {
		return nil, nil
	}
	regular, err := regularNote(p.dir, name)
	if err != nil || !regular {
		return nil, err
	}
	if exact != nil {
		present, err := hasExactScanPath(p.dir.FS(), name, exact)
		if err != nil || !present {
			return nil, err
		}
	}
	return readScanNote(p.dir, name)
}

func hasExactScanPath(fsys fs.FS, name string, directories map[string][]fs.DirEntry) (bool, error) {
	for name != "." {
		parent := path.Dir(name)
		entries, ok := directories[parent]
		if !ok {
			var err error
			entries, err = fs.ReadDir(fsys, parent)
			if errors.Is(err, fs.ErrNotExist) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			directories[parent] = entries
		}
		if _, found := slices.BinarySearchFunc(entries, path.Base(name), func(entry fs.DirEntry, base string) int {
			return strings.Compare(entry.Name(), base)
		}); !found {
			return false, nil
		}
		name = parent
	}
	return true, nil
}

func readScanNote(dir *os.Root, name string) ([]byte, error) {
	raw, err := dir.ReadFile(filepath.FromSlash(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, nil
	}
	return raw, nil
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

// scanBatch tracks the effects of SQL writes on chunks and graph adjacency.
type scanBatch struct {
	q                   *dbsql.Queries
	changed             map[string]bool
	paths               []string
	chunksChanged       bool
	destinationsChanged bool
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
	properties := "{}"
	if len(n.Properties) > 0 {
		raw, err := json.Marshal(n.Properties)
		if err != nil {
			return err
		}
		properties = string(raw)
	}
	if metadataOnly {
		err = q.ReclassifyNote(ctx, dbsql.ReclassifyNoteParams{Path: n.Path, Entity: n.Entity, Tags: string(tags), Properties: properties})
	} else {
		err = q.UpsertNote(ctx, dbsql.UpsertNoteParams{
			Path: n.Path, Title: n.Title, Content: n.Content, ContentHash: hash,
			Headings: string(headings), Entity: n.Entity, Tags: string(tags), Properties: properties,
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
