package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
	"wuwei.local/app/internal/dbsql"
)

func (s *Store) Sync(ctx context.Context, root string) error {
	_, err := s.Reconcile(ctx, root, nil)
	return err
}
func (s *Store) SyncPaths(ctx context.Context, root string, paths []string) error {
	_, err := s.sync(ctx, root, paths, false)
	return err
}

type SyncResult struct {
	Paths           []string
	GraphRevision   int64
	TopologyChanged bool
	ChunksChanged   bool
	ExternalChanges bool
}

// Reconcile may return both updated paths and a LintError when validated
// writes advanced the snapshot but other files on disk remain rejected.
func (s *Store) Reconcile(ctx context.Context, root string, paths []string) (SyncResult, error) {
	return s.sync(ctx, root, paths, paths == nil)
}
func (s *Store) sync(ctx context.Context, root string, paths []string, full bool) (SyncResult, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	var batch workflowBatch
	res, err := s.scan(ctx, root, paths, full, &batch)
	// The transaction, checked-write lock and writer connection have all been
	// released. Keep scans serialized so the watcher cannot steal child events.
	if len(batch.events) > 0 {
		s.runWorkflows(ctx, root, &batch, &res)
	}
	return res, err
}

func (s *Store) scan(ctx context.Context, root string, paths []string, full bool, batch *workflowBatch) (SyncResult, error) {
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
			if plan, err = s.prepareScan(ctx, abs, dir, paths, full); err != nil {
				return SyncResult{}, err
			}
		}
		before := s.snap.Load()
		if plan.baseline.Root != "" && len(plan.changes) > 0 {
			batch.load(plan)
			if batch != nil && len(batch.config.Workflows) > 0 && before.revision != plan.baseline.GraphRevision {
				if before, err = s.ensureFresh(ctx); err != nil {
					return SyncResult{}, err
				}
			}
		}
		res, stale, err := s.commitWithRetry(ctx, abs, plan)
		if errors.Is(err, errScanBaselineChanged) {
			plan = nil
			continue
		}
		if err != nil || len(stale) == 0 {
			batch.committed(plan, before, s.snap.Load(), res.Paths)
			return res, err
		}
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
	res, stale, err := s.commitScan(ctx, root, plan, conn.BeginTx)
	if err != nil || len(stale) == 0 || len(stale) > 32 {
		return res, stale, err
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
	schemaHash, err := currentSchemaDigest(plan.dir)
	if err != nil {
		return SyncResult{}, nil, err
	}
	if bound != plan.baseline || schemaHash != plan.schemaHash {
		return SyncResult{}, nil, errScanBaselineChanged
	}
	stale, err := plan.staleNotes(ctx)
	if len(stale) != 0 || err != nil {
		return SyncResult{}, stale, err
	}
	if bound.Root == "" {
		if err := q.Exec(ctx, "INSERT INTO vaults(id, root) VALUES (1, ?) ON CONFLICT(id) DO NOTHING", root); err != nil {
			return SyncResult{}, nil, err
		}
	}
	s.checkedMu.Lock()
	defer s.checkedMu.Unlock()
	// A create during a directory scan need not appear in staleNotes.
	// Re-scan before consuming the hashes for such a write.
	if plan.checkedVersion != s.checkedVersion {
		return SyncResult{}, nil, errScanBaselineChanged
	}
	// Capture exclusions while the writer is still serialized. A concurrent
	// archive can finish its own scan before this batch builds its events.
	plan.pendingArchives = maps.Clone(s.activity.pendingArchives)
	var rejected error
	if plan.rules.Lint.Enforce {
		plan, rejected = s.validatedScan(ctx, tx, plan)
		if plan == nil {
			return SyncResult{}, nil, rejected
		}
	}
	res, err := s.applyScan(ctx, tx, plan)
	if err != nil {
		return SyncResult{}, nil, err
	}
	clear(s.checked)
	return res, nil, rejected
}
func (s *Store) applyScan(ctx context.Context, tx *sql.Tx, plan *scanPlan) (SyncResult, error) {
	q := dbsql.New(tx)
	batch := scanBatch{q: q, changed: make(map[string]bool, len(plan.changes))}
	paths := slices.Sorted(maps.Keys(plan.changes))
	for _, p := range paths {
		ch := plan.changes[p]
		if ch.hash == "" {
			if err := batch.markOwned(ctx, p); err != nil {
				return SyncResult{}, err
			}
			if err := q.Exec(ctx, "DELETE FROM notes WHERE path = ?", p); err != nil {
				return SyncResult{}, err
			}
			batch.destinationsChanged = true
		} else if err := batch.putNote(ctx, ch.note, ch.hash, ch.previous != "", ch.hash == ch.previous); err != nil {
			return SyncResult{}, fmt.Errorf("index %s: %w", p, err)
		}
		batch.changed[p] = true
		batch.chunksChanged = batch.chunksChanged || ch.hash != ch.previous
	}
	reclassify := plan.schemaHash != plan.baseline.SchemaHash
	if reclassify {
		folders, _ := json.Marshal(plan.rules.folders)
		props, _ := json.Marshal(plan.rules.queryProperties)
		if err := q.Exec(ctx, `UPDATE vaults SET schema_hash = ?, folder_hierarchies = ?, supersession_relation = ?, property_schema = ? WHERE id = 1`,
			plan.schemaHash, string(folders), plan.rules.SupersessionRelation, string(props)); err != nil {
			return SyncResult{}, err
		}
	}
	rev := plan.baseline.GraphRevision
	external := rev != s.GraphRevision()
	refresh := external || reclassify
	if len(batch.changed) == 0 && !refresh {
		return SyncResult{GraphRevision: rev}, tx.Commit()
	}
	if len(batch.changed) != 0 {
		if err := relink(ctx, q, batch.changed, batch.destinationsChanged); err != nil {
			return SyncResult{}, err
		}
	}
	if len(batch.changed) > 0 || reclassify {
		if err := q.Exec(ctx, "UPDATE vaults SET graph_revision = graph_revision + 1 WHERE id = 1"); err != nil {
			return SyncResult{}, err
		}
		rev++
	}
	topChanged, err := s.commitGraph(ctx, tx, batch.changed, refresh, rev)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{Paths: paths, GraphRevision: rev, TopologyChanged: topChanged, ChunksChanged: batch.chunksChanged, ExternalChanges: external}, nil
}

type scannedFile struct {
	path string
	raw  []byte
	fileVersion
	hasStat bool
}
type noteChange struct {
	previous, hash string
	fileVersion
	hasStat bool
	note    parsed
}
type scanPlan struct {
	absRoot         string
	dir             *os.Root
	rules           *Schema
	schemaHash      string
	baseline        dbsql.BoundVaultRow
	full            bool
	changes         map[string]noteChange
	lintNotes       map[string]parsed
	lintIssues      []LintIssue
	checkedVersion  uint64
	pendingArchives map[string]int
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
	plan := &scanPlan{absRoot: root, dir: dir, rules: rules, schemaHash: schemaHash, changes: make(map[string]noteChange)}
	s.checkedMu.Lock()
	plan.checkedVersion = s.checkedVersion
	s.checkedMu.Unlock()
	if rules.Lint.Enforce {
		plan.lintNotes = make(map[string]parsed)
	}
	known, err := s.readScanBaseline(ctx, root, plan, paths, full)
	if err != nil {
		return nil, err
	}
	if plan.full {
		dirs, files, err := plan.scanAll(ctx, known)
		if err != nil {
			return nil, err
		}
		if root != "" {
			s.seedGrepVault(root, rules, dirs, files)
		}
		return plan, plan.analyzeLint(ctx)
	}
	for p, prev := range known {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sf, err := plan.readPathStat(p, nil)
		if err != nil {
			return nil, err
		}
		plan.stage(p, prev, sf)
	}
	return plan, nil
}
func (s *Store) readScanBaseline(ctx context.Context, root string, plan *scanPlan, paths []string, full bool) (map[string]string, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	if plan.baseline, err = readBoundVault(ctx, q, root); err != nil {
		return nil, err
	}
	plan.full = full || plan.rules.Lint.Enforce || plan.schemaHash != plan.baseline.SchemaHash
	known := make(map[string]string)
	query := "SELECT path, content_hash FROM notes"
	var args []any
	if !plan.full {
		for _, p := range paths {
			if !fs.ValidPath(p) || filepath.ToSlash(p) != p || !filepath.IsLocal(filepath.FromSlash(p)) {
				return nil, fmt.Errorf("invalid relative Markdown path %q", p)
			}
			if markdownPath(p) && !plan.rules.IsIgnored(p) {
				known[p] = ""
			}
		}
		raw, _ := json.Marshal(slices.Collect(maps.Keys(known)))
		query += " WHERE path IN (SELECT value FROM json_each(?))"
		args = []any{string(raw)}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p, h string
		if err := rows.Scan(&p, &h); err != nil {
			return nil, err
		}
		known[p] = h
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return known, tx.Commit()
}
func (p *scanPlan) scanAll(ctx context.Context, known map[string]string) ([]string, []scannedFile, error) {
	var files []scannedFile
	var dirs []string
	if p.absRoot != "" {
		var walk func(relDir string) error
		var scratch []fastDirent
		walk = func(relDir string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			fullDir := p.absRoot
			if relDir != "" {
				fullDir = filepath.Join(p.absRoot, filepath.FromSlash(relDir))
			}
			entries, err := readDirFast(fullDir, scratch)
			if err != nil {
				if relDir != "" && errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			copied := slices.Clone(entries)
			scratch = entries[:0]
			for _, e := range copied {
				rel := e.name
				if relDir != "" {
					rel = relDir + "/" + e.name
				}
				if p.rules.IsIgnored(rel) {
					continue
				}
				if e.kind == 2 {
					if e.name != ".wuwei" {
						dirs = append(dirs, rel)
						if err := walk(rel); err != nil {
							return err
						}
					}
				} else if e.kind == 1 && markdownPath(e.name) {
					files = append(files, scannedFile{path: rel, fileVersion: e.fileVersion, hasStat: true})
				}
			}
			return nil
		}
		if err := walk(""); err != nil {
			return nil, nil, err
		}
	} else {
		err := walkMarkdown(ctx, p.dir, p.rules.IsIgnored, func(name string) error {
			files = append(files, scannedFile{path: name})
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	type parsedItem struct {
		sf       scannedFile
		change   noteChange
		changed  bool
		keepLint bool
	}
	results := make([]parsedItem, len(files))
	errs := make([]error, len(files))
	workers := min(runtime.GOMAXPROCS(0), max(1, len(files)))
	reclassify := p.schemaHash != p.baseline.SchemaHash
	needLint := p.lintNotes != nil
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := w; i < len(files); i += workers {
				if ctx.Err() != nil {
					errs[i] = ctx.Err()
					return
				}
				sf := files[i]
				raw, err := readScanNote(p.dir, sf.path)
				if err != nil {
					errs[i] = err
					return
				}
				sf.raw = raw
				files[i].raw = raw
				prev := known[sf.path]
				ch := noteChange{previous: prev, fileVersion: sf.fileVersion, hasStat: sf.hasStat}
				if raw != nil {
					ch.hash = digest(raw)
				}
				changed := ch.hash != prev || (raw != nil && reclassify)
				if raw != nil && (needLint || changed) {
					ch.note = p.rules.parseNote(sf.path, raw, ch.hash != prev)
				}
				results[i] = parsedItem{sf: sf, change: ch, changed: changed, keepLint: needLint && raw != nil}
			}
		}(w)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return nil, nil, err
		}
		r := results[i]
		delete(known, r.sf.path)
		if r.changed {
			p.changes[r.sf.path] = r.change
		}
		if r.keepLint {
			ln := r.change.note
			ln.chunks = nil
			p.lintNotes[r.sf.path] = ln
		}
	}
	for name, prev := range known {
		p.stage(name, prev, scannedFile{path: name})
	}
	return dirs, files, ctx.Err()
}
func (p *scanPlan) stage(name, previous string, sf scannedFile) {
	ch := noteChange{previous: previous, fileVersion: sf.fileVersion, hasStat: sf.hasStat}
	if sf.raw != nil {
		ch.hash = digest(sf.raw)
	}
	changed := ch.hash != previous || (sf.raw != nil && p.schemaHash != p.baseline.SchemaHash)
	if sf.raw != nil && (p.lintNotes != nil || changed) {
		ch.note = p.rules.parseNote(name, sf.raw, ch.hash != previous)
	}
	if changed {
		p.changes[name] = ch
	} else {
		delete(p.changes, name)
	}
	if p.lintNotes != nil {
		if sf.raw == nil {
			delete(p.lintNotes, name)
		} else {
			ln := ch.note
			ln.chunks = nil
			p.lintNotes[name] = ln
		}
	}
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
		sf, err := p.readPathStat(name, directories)
		if err != nil {
			return err
		}
		p.stage(name, p.changes[name].previous, sf)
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
		if change.hash != "" && change.hasStat {
			info, ok, err := regularNoteInfo(p.dir, name)
			if err != nil {
				return nil, err
			}
			if ok && change.fileVersion.matches(versionOf(info)) {
				continue
			}
		}
		var exact map[string][]fs.DirEntry
		if p.full && change.hash == "" {
			exact = directories
		}
		sf, err := p.readPathStat(name, exact)
		if err != nil {
			return nil, err
		}
		if (sf.raw == nil && change.hash != "") || (sf.raw != nil && digest(sf.raw) != change.hash) {
			stale = append(stale, name)
		}
	}
	return stale, nil
}
func (p *scanPlan) readPathStat(name string, exact map[string][]fs.DirEntry) (scannedFile, error) {
	sf := scannedFile{path: name}
	if p.rules.IsIgnored(name) {
		return sf, nil
	}
	info, regular, err := regularNoteInfo(p.dir, name)
	if err != nil || !regular {
		return sf, err
	}
	if exact != nil {
		present, err := hasExactScanPath(p.dir.FS(), name, exact)
		if err != nil || !present {
			return sf, err
		}
	}
	raw, err := readScanNote(p.dir, name)
	if err != nil {
		return sf, err
	}
	sf.raw = raw
	if raw != nil {
		sf.fileVersion, sf.hasStat = versionOf(info), true
	}
	return sf, nil
}
func exactName(directories map[string][]fs.DirEntry, parent, name string, read func(string) ([]fs.DirEntry, error)) (bool, error) {
	entries, ok := directories[parent]
	if !ok {
		var err error
		if entries, err = read(parent); err != nil {
			return false, err
		}
		directories[parent] = entries
	}
	_, found := slices.BinarySearchFunc(entries, name, func(e fs.DirEntry, base string) int { return strings.Compare(e.Name(), base) })
	return found, nil
}
func hasExactScanPath(fsys fs.FS, name string, directories map[string][]fs.DirEntry) (bool, error) {
	for name != "." {
		parent := path.Dir(name)
		found, err := exactName(directories, parent, path.Base(name), func(d string) ([]fs.DirEntry, error) { return fs.ReadDir(fsys, d) })
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil || !found {
			return false, err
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
	if err != nil || !utf8.Valid(raw) {
		return nil, err
	}
	return raw, nil
}
func regularNoteInfo(dir *os.Root, p string) (fs.FileInfo, bool, error) {
	for i := range len(p) + 1 {
		if i < len(p) && p[i] != '/' {
			continue
		}
		info, err := dir.Lstat(filepath.FromSlash(p[:i]))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if i == len(p) {
			return info, info.Mode().IsRegular(), nil
		}
		if !info.IsDir() {
			return nil, false, nil
		}
	}
	return nil, false, nil
}
func regularNote(dir *os.Root, p string) (bool, error) {
	_, ok, err := regularNoteInfo(dir, p)
	return ok, err
}

type scanBatch struct {
	q                   *dbsql.Queries
	changed             map[string]bool
	chunksChanged       bool
	destinationsChanged bool
}

func (b *scanBatch) putNote(ctx context.Context, p parsed, hash string, exists, metadataOnly bool) error {
	n := p.note
	q := b.q
	aliases, _ := json.Marshal(n.Aliases)
	headings, _ := json.Marshal(n.Headings)
	if !exists {
		b.destinationsChanged = true
	} else if !b.destinationsChanged {
		var same int64
		if err := q.DB().QueryRowContext(ctx, "SELECT title = ? AND headings = ? AND aliases = ? FROM notes WHERE path = ?", n.Title, string(headings), string(aliases), n.Path).Scan(&same); err != nil {
			return err
		}
		b.destinationsChanged = same == 0
	}
	tags, _ := json.Marshal(n.Tags)
	props := "{}"
	if len(n.Properties) > 0 {
		raw, _ := json.Marshal(n.Properties)
		props = string(raw)
	}
	var err error
	if metadataOnly {
		err = q.Exec(ctx, "UPDATE notes SET entity = ?, aliases = ?, tags = ?, properties = ? WHERE path = ?", n.Entity, string(aliases), string(tags), props, n.Path)
	} else {
		err = q.Exec(ctx, `INSERT INTO notes(path, title, content, content_hash, headings, entity, aliases, tags, properties)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(path) DO UPDATE SET title = excluded.title, content = excluded.content, content_hash = excluded.content_hash,
    headings = excluded.headings, entity = excluded.entity, aliases = excluded.aliases, tags = excluded.tags, properties = excluded.properties`,
			n.Path, n.Title, n.Content, hash, string(headings), n.Entity, string(aliases), string(tags), props)
	}
	if err != nil {
		return err
	}
	if exists {
		if err := b.markOwned(ctx, n.Path); err != nil {
			return err
		}
		if err = q.Exec(ctx, "DELETE FROM links WHERE origin = ? AND ordinal >= ?", n.Path, len(n.Links)); err != nil {
			return err
		}
		if !metadataOnly {
			if err = q.Exec(ctx, "DELETE FROM chunks WHERE path = ?", n.Path); err != nil {
				return err
			}
		}
	}
	insertLink := `INSERT INTO links(origin, source, ordinal, kind, label, raw, raw_source, fragment, relation, hierarchy, tree_scope, is_hierarchy, snippet)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if exists {
		// Keep resolution for unchanged targets. An empty status queues a
		// changed link for relink, which also revisits every link when a
		// possible destination (title, heading, alias or path) changed.
		insertLink += ` ON CONFLICT(origin, ordinal) DO UPDATE SET
status = CASE WHEN links.kind = excluded.kind AND links.raw = excluded.raw
    AND links.raw_source = excluded.raw_source AND links.fragment = excluded.fragment
    THEN links.status ELSE '' END,
kind = excluded.kind, label = excluded.label, raw = excluded.raw, raw_source = excluded.raw_source,
fragment = excluded.fragment, relation = excluded.relation, hierarchy = excluded.hierarchy,
tree_scope = excluded.tree_scope, is_hierarchy = excluded.is_hierarchy, snippet = excluded.snippet`
	}
	for i, l := range n.Links {
		if err = q.Exec(ctx, insertLink, n.Path, l.Source, int64(i), l.Kind, l.Label, l.Raw, l.RawSource, l.Fragment, l.Relation, l.Hierarchy, l.TreeScope, l.IsHierarchy, l.Snippet); err != nil {
			return err
		}
	}
	if metadataOnly {
		return nil
	}
	for i, c := range p.chunks {
		if err = q.Exec(ctx, "INSERT INTO chunks(path, ordinal, heading, content, content_hash) VALUES (?, ?, ?, ?, ?)",
			n.Path, int64(i), c.heading, c.content, digest([]byte(c.content))); err != nil {
			return err
		}
	}
	return nil
}
func (b *scanBatch) markOwned(ctx context.Context, origin string) error {
	rows, err := b.q.DB().QueryContext(ctx, "SELECT DISTINCT source FROM links WHERE origin = ? AND source <> '' AND source <> origin", origin)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var src string
		if err := rows.Scan(&src); err != nil {
			return err
		}
		b.changed[src] = true
	}
	return rows.Err()
}

type names map[string]string

func (m names) add(key, p string) {
	if key == "" {
		return
	}
	if prev, exists := m[key]; exists && prev != p {
		m[key] = ""
		return
	}
	m[key] = p
}

type lookup struct {
	paths, folded, stems, titles, aliases, suffixes names
	headings                                        map[string][]Heading
	titlesForPath                                   map[string]string
}

func newLookup() lookup {
	return lookup{paths: names{}, folded: names{}, stems: names{}, titles: names{}, aliases: names{}, suffixes: names{},
		headings: map[string][]Heading{}, titlesForPath: map[string]string{}}
}
func (idx lookup) addNote(p, title string, headings []Heading, aliases []string) {
	idx.headings[p], idx.titlesForPath[p] = headings, title
	idx.paths.add(p, p)
	idx.paths.add(stem(p), p)
	lp := strings.ToLower(p)
	idx.folded.add(lp, p)
	idx.folded.add(strings.ToLower(stem(p)), p)
	idx.stems.add(strings.ToLower(stem(path.Base(p))), p)
	idx.titles.add(strings.ToLower(title), p)
	for _, a := range aliases {
		idx.aliases.add(strings.ToLower(a), p)
	}
	for sfx := lp; strings.Contains(sfx, "/"); {
		idx.suffixes.add(sfx, p)
		idx.suffixes.add(stem(sfx), p)
		_, sfx, _ = strings.Cut(sfx, "/")
	}
}
func choice(p string) (string, string) {
	if p == "" {
		return "", "ambiguous"
	}
	return p, "resolved"
}
func (idx lookup) byPath(p string) (string, string) {
	if r, ok := idx.paths[p]; ok {
		return choice(r)
	}
	if r, ok := idx.folded[strings.ToLower(p)]; ok {
		return choice(r)
	}
	return "", "missing"
}
func (idx lookup) resolve(source, kind, raw string) (string, string) {
	name, ok := parseLinkTarget(raw, kind == "markdown")
	if !ok {
		return "", "invalid"
	}
	if name == "" {
		return source, "resolved"
	}
	if externalURL.MatchString(name) || strings.HasPrefix(name, "//") {
		return "", "external"
	}
	if kind == "markdown" || strings.Contains(name, "/") {
		var p string
		switch {
		case strings.HasPrefix(name, "/"):
			p = path.Clean(strings.TrimPrefix(name, "/"))
		case kind == "markdown" || strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../"):
			p = path.Join(path.Dir(source), name)
		default:
			p = path.Clean(name)
		}
		if p == ".." || strings.HasPrefix(p, "../") {
			return "", "outside"
		}
		found, status := idx.byPath(p)
		if status == "missing" && kind != "markdown" && !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../") {
			if m, ok := idx.suffixes[strings.ToLower(p)]; ok {
				return choice(m)
			}
		}
		return found, status
	}
	ln := strings.ToLower(name)
	if f, ok := idx.stems[strings.ToLower(stem(name))]; ok {
		return choice(f)
	}
	if f, ok := idx.titles[ln]; ok {
		return choice(f)
	}
	if f, ok := idx.aliases[ln]; ok {
		return choice(f)
	}
	return "", "missing"
}
func slug(s string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsSpace(r):
			out.WriteByte('-')
		case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '-' || r == '_':
			out.WriteRune(r)
		}
	}
	return out.String()
}
func fragmentLocation(headings []Heading, frag string) (string, int) {
	if frag == "" {
		return "", 0
	}
	if strings.HasPrefix(frag, "^") || strings.Contains(frag, "#") {
		return "unverified", 0
	}
	line, lf := 0, strings.ToLower(frag)
	for _, h := range headings {
		if strings.EqualFold(h.Text, frag) || slug(h.Text) == lf {
			if line != 0 {
				return "ambiguous", 0
			}
			line = h.Line
		}
	}
	if line == 0 {
		return "missing", 0
	}
	return "resolved", line
}
func relink(ctx context.Context, q *dbsql.Queries, changed map[string]bool, destinationsChanged bool) error {
	filter := "status = '' AND "
	if destinationsChanged {
		filter = ""
	}
	var idx lookup
	var cursor int64
	type rawLink struct {
		id, targetLine                                                                 int64
		origin, source, kind, raw, rawSource, fragment, target, status, fragmentStatus string
	}
	for {
		rows, err := q.DB().QueryContext(ctx, "SELECT id, origin, source, kind, raw, raw_source, fragment, target, status, fragment_status, target_line FROM links WHERE "+filter+"id > ? ORDER BY id LIMIT 512", cursor)
		if err != nil {
			return err
		}
		var links []rawLink
		for rows.Next() {
			var l rawLink
			if err := rows.Scan(&l.id, &l.origin, &l.source, &l.kind, &l.raw, &l.rawSource, &l.fragment, &l.target, &l.status, &l.fragmentStatus, &l.targetLine); err != nil {
				rows.Close()
				return err
			}
			links = append(links, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(links) == 0 {
			return nil
		}
		if idx.paths == nil {
			idx = newLookup()
			drows, err := q.DB().QueryContext(ctx, "SELECT path, title, headings, aliases FROM notes")
			if err != nil {
				return err
			}
			for drows.Next() {
				var p, t, hRaw, aRaw string
				if err := drows.Scan(&p, &t, &hRaw, &aRaw); err != nil {
					drows.Close()
					return err
				}
				var hs []Heading
				var as []string
				if err := json.Unmarshal([]byte(hRaw), &hs); err != nil {
					drows.Close()
					return err
				}
				if err := json.Unmarshal([]byte(aRaw), &as); err != nil {
					drows.Close()
					return err
				}
				idx.addNote(p, t, hs, as)
			}
			drows.Close()
			if err := drows.Err(); err != nil {
				return err
			}
		}
		for _, l := range links {
			src := l.origin
			dst, st := idx.resolve(l.origin, l.kind, l.raw)
			if l.kind == "outline" {
				src, _ = idx.resolve(l.origin, "wikilink", l.rawSource)
				if src == "" || dst == "" {
					st = "missing"
				}
			}
			frag, ln := "", 0
			if dst != "" {
				frag, ln = fragmentLocation(idx.headings[dst], l.fragment)
			}
			if l.source == src && l.target == dst && l.status == st && l.fragmentStatus == frag && l.targetLine == int64(ln) {
				continue
			}
			if err := q.Exec(ctx, "UPDATE links SET source = ?, target = ?, status = ?, fragment_status = ?, target_line = ? WHERE id = ?",
				src, dst, st, frag, int64(ln), l.id); err != nil {
				return err
			}
			if l.target != dst || l.source != src {
				if src != "" {
					changed[src] = true
				}
				if l.source != "" {
					changed[l.source] = true
				}
			}
		}
		cursor = links[len(links)-1].id
	}
}
