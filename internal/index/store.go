package index

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"wuwei.local/app/internal/dbsql"
)

type (
	HierarchySource  string
	ScopeDirection   string
	ScopeCombination string
	EdgeDirection    string
)

const (
	FilesystemPath   HierarchySource  = "filesystem_path"
	IndentedList     HierarchySource  = "indented_list"
	ScopeSelf        ScopeDirection   = "self"
	ScopeAncestors   ScopeDirection   = "ancestors"
	ScopeDescendants ScopeDirection   = "descendants"
	ScopeSiblings    ScopeDirection   = "siblings"
	ScopeNeighbors   ScopeDirection   = "neighbors"
	ScopeOutgoing    ScopeDirection   = "outgoing"
	ScopeIncoming    ScopeDirection   = "incoming"
	ScopeUnion       ScopeCombination = "union"
	ScopeIntersect   ScopeCombination = "intersect"
	EdgeIn           EdgeDirection    = "in"
	EdgeOut          EdgeDirection    = "out"
	EdgeBoth         EdgeDirection    = "both"
)

var (
	memSeq       atomic.Uint64
	grepPoolOnce sync.Once
	grepJobs     chan func()
)

// Sync tools can restore mtime after rewriting a file of the same size.
// Without a change timestamp, compare content before reusing cached data.
type fileVersion struct {
	size, mtimeNsec, ctimeNsec int64
}

func versionOf(info os.FileInfo) fileVersion {
	return fileVersion{info.Size(), info.ModTime().UnixNano(), changeTime(info)}
}
func (v fileVersion) matches(other fileVersion) bool {
	return v.ctimeNsec != 0 && v == other
}

type fastDirent struct {
	name string
	fileVersion
	kind uint8
}

func runGrepParallel(n int, work func(int)) {
	if n <= 2 {
		for i := range n {
			work(i)
		}
		return
	}
	wCount := min(n, 4)
	grepPoolOnce.Do(func() {
		grepJobs = make(chan func(), 64)
		for range 4 {
			go func() {
				for fn := range grepJobs {
					fn()
				}
			}()
		}
	})
	var wg sync.WaitGroup
	wg.Add(wCount)
	for w := range wCount {
		worker := w
		grepJobs <- func() {
			defer wg.Done()
			for i := worker; i < n; i += wCount {
				work(i)
			}
		}
	}
	wg.Wait()
}

func iff[T any](ok bool, a, b T) T {
	if ok {
		return a
	}
	return b
}
func putIf(out *strings.Builder, ok bool, format string, args ...any) {
	if ok {
		fmt.Fprintf(out, format, args...)
	}
}
func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}
func mapSlice[A, B any](in []A, fn func(A) B) []B {
	out := make([]B, len(in))
	for i, v := range in {
		out[i] = fn(v)
	}
	return out
}
func withVault[T any](root string, fn func(*os.Root, *Schema) (T, error)) (zero T, err error) {
	dir, rules, err := openVault(root)
	if err != nil {
		return zero, err
	}
	defer dir.Close()
	return fn(dir, rules)
}

type rowQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func queryRows(ctx context.Context, db rowQuerier, q string, fn func(*sql.Rows) error, args ...any) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

type Store struct {
	activity         workflowActivity
	db, readDB       *sql.DB
	shm              *dbsql.SHM
	syncMu, reloadMu sync.Mutex
	viewsMu          sync.Mutex
	checkedMu        sync.Mutex
	checkedVersion   uint64
	checked          map[string]checkedWrite
	grepMu           sync.Mutex
	snap             atomic.Pointer[graphSnap]
	qcache           [4096]atomic.Pointer[qCacheEntry]
	kwcache          [256]atomic.Pointer[kwCacheEntry]
	greps            map[string]*grepVault
}

func Open(dbPath string) (*Store, error) {
	var absPath string
	dsn := fmt.Sprintf("file:wuweimem_%d?mode=memory&cache=shared", memSeq.Add(1))
	if dbPath != ":memory:" {
		abs, err := filepath.Abs(dbPath)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
			return nil, err
		}
		absPath = abs
		p := filepath.ToSlash(abs)
		p = iff(runtime.GOOS == "windows" && !strings.HasPrefix(p, "/"), "/"+p, p)
		dsn = (&url.URL{Scheme: "file", Path: p}).String() + "?"
	}
	dsn += "&_pragma=busy_timeout(8000)&_pragma=foreign_keys(1)&_pragma=cache_size(-4000)&_pragma=synchronous(NORMAL)"
	writer, err := sql.Open("sqlite", dsn+"&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	s, ctx := &Store{db: writer, readDB: writer}, context.Background()
	if _, err = writer.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err == nil {
		err = dbsql.Initialize(ctx, writer)
	}
	if err == nil {
		if s.readDB, err = sql.Open("sqlite", dsn+"&_pragma=query_only(1)"); err == nil {
			s.readDB.SetMaxOpenConns(min(4, runtime.NumCPU()))
			s.readDB.SetMaxIdleConns(1)
		}
	}
	if err == nil {
		s.shm = dbsql.OpenSHM(absPath)
		if tx, txErr := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true}); txErr == nil {
			if snap, lErr := loadGraph(ctx, tx, true); lErr == nil {
				if err = tx.Commit(); err == nil {
					s.publishGraph(ctx, snap)
				}
			} else {
				_ = tx.Rollback()
				err = lErr
			}
		} else {
			err = txErr
		}
	}
	if err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("open Markdown index: %w", err)
	}
	return s, nil
}
func (s *Store) Databases() (reader, writer *sql.DB) { return s.readDB, s.db }
func (s *Store) GraphRevision() int64                { return s.snap.Load().revision }
func (s *Store) Close() error {
	if s.shm != nil {
		s.shm.Close()
	}
	if s.readDB != nil && s.readDB != s.db {
		return errors.Join(s.readDB.Close(), s.db.Close())
	}
	return s.db.Close()
}

// A peer can commit while we build a graph from an older read transaction.
// Only associate a WAL stamp with the snapshot if a fresh read after taking
// that stamp still sees the same revision. Otherwise the next query reloads.
func (s *Store) publishGraph(ctx context.Context, next *graphSnap) {
	if stamp, ok := s.shm.Stamp(); ok {
		var rev int64
		const revision = "SELECT coalesce((SELECT graph_revision FROM vaults WHERE id = 1), 0)"
		if s.shm.IsMemory() || (s.readDB.QueryRowContext(ctx, revision).Scan(&rev) == nil && rev == next.revision) {
			next.stamp, next.stampValid = stamp, true
		}
	}
	for {
		prev := s.snap.Load()
		if prev != nil && prev.revision > next.revision {
			return
		}
		if s.snap.CompareAndSwap(prev, next) {
			return
		}
	}
}

func (s *Store) ensureFresh(ctx context.Context) (*graphSnap, error) {
	check := func() (*graphSnap, [3]uint64, bool, bool) {
		snap := s.snap.Load()
		stamp, ok := s.shm.Stamp()
		return snap, stamp, ok, ok && snap.stampValid && stamp == snap.stamp && !(s.shm.IsMemory() && len(snap.docs) == 0)
	}
	if snap, _, _, fresh := check(); fresh {
		return snap, nil
	}
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	snap, stamp, ok, fresh := check()
	if fresh {
		return snap, nil
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if s.shm.IsMemory() && len(snap.docs) == 0 && ok && snap.stampValid && stamp == snap.stamp {
		var hasNotes bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM notes)").Scan(&hasNotes); err != nil || !hasNotes {
			return snap, err
		}
	}
	next, err := loadGraph(ctx, tx, true)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.publishGraph(ctx, next)
	return next, nil
}
func (s *Store) Note(ctx context.Context, path string) (Note, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Note{}, err
	}
	defer tx.Rollback()
	var aliases, props, tags, headings string
	n := Note{Links: []Link{}}
	if err := tx.QueryRowContext(ctx, `SELECT path, title, entity, aliases, tags, properties, content, content_hash, headings FROM notes WHERE path = ?`, path).
		Scan(&n.Path, &n.Title, &n.Entity, &aliases, &tags, &props, &n.Content, &n.ContentHash, &headings); err != nil {
		return Note{}, err
	}
	if err := cmp.Or(json.Unmarshal([]byte(aliases), &n.Aliases), json.Unmarshal([]byte(tags), &n.Tags), json.Unmarshal([]byte(headings), &n.Headings)); err != nil {
		return Note{}, err
	}
	if props != "{}" {
		if err := json.Unmarshal([]byte(props), &n.Properties); err != nil {
			return Note{}, err
		}
	}
	err = queryRows(ctx, tx, `SELECT origin, source, raw_source, snippet, is_hierarchy, kind, label, raw, fragment, target, status, fragment_status, target_line, relation, hierarchy, tree_scope FROM links WHERE origin = ? ORDER BY ordinal`, func(rows *sql.Rows) error {
		var l Link
		err := rows.Scan(&l.Origin, &l.Source, &l.RawSource, &l.Snippet, &l.IsHierarchy, &l.Kind, &l.Label, &l.Raw, &l.Fragment, &l.Target, &l.Status, &l.FragmentStatus, &l.TargetLine, &l.Relation, &l.Hierarchy, &l.TreeScope)
		n.Links = append(n.Links, l)
		return err
	}, path)
	if err != nil {
		return Note{}, err
	}
	return n, tx.Commit()
}

type Ancestor struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Depth int    `json:"depth"`
}

func (s *Store) Ancestors(ctx context.Context, path, scope string, filter EdgeFilter) ([]Ancestor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g, err := s.ensureFresh(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := g.pathToID[path]; !ok {
		return nil, sql.ErrNoRows
	}
	return g.ancestors(ctx, path, filter.matcher().inTree(scope)), ctx.Err()
}
func (g *graphSnap) ancestors(ctx context.Context, path string, parents edgeMatch) []Ancestor {
	items := []Ancestor{}
	g.walk(ctx, path, ScopeAncestors, 6, parents, true, func(_, p string, depth int) bool {
		items = append(items, Ancestor{Path: p, Title: g.docs[g.pathToID[p]].Title, Depth: depth})
		return true
	})
	slices.SortFunc(items, func(a, b Ancestor) int { return cmp.Or(cmp.Compare(b.Depth, a.Depth), strings.Compare(a.Path, b.Path)) })
	return items
}

type Neighbor struct {
	Path      string        `json:"path"`
	Title     string        `json:"title"`
	Direction EdgeDirection `json:"direction"`
}
type Neighbors struct {
	Items  []Neighbor `json:"items"`
	Total  int        `json:"total"`
	Offset int        `json:"offset"`
	Limit  int        `json:"limit"`
}

func (s *Store) Neighbors(ctx context.Context, path string, offset, limit int, filter EdgeFilter) (Neighbors, error) {
	page := Neighbors{Items: []Neighbor{}, Offset: max(offset, 0), Limit: min(iff(limit <= 0, 50, limit), 200)}
	g, err := s.ensureFresh(ctx)
	if err = cmp.Or(ctx.Err(), err); err != nil {
		return page, err
	}
	if _, ok := g.pathToID[path]; !ok {
		return page, sql.ErrNoRows
	}
	for neighbor, dir := range g.adjacent(path, filter.matcher()) {
		if page.Total >= page.Offset && len(page.Items) < page.Limit {
			d := &g.docs[g.pathToID[neighbor]]
			page.Items = append(page.Items, Neighbor{Path: d.Path, Title: d.Title, Direction: dir})
		}
		page.Total++
	}
	return page, ctx.Err()
}

type GraphRequest struct {
	Center      string
	Hops, Limit int
	EdgeFilter
}

func (s *Store) Graph(ctx context.Context) (Graph, error) { return s.InspectGraph(ctx, GraphRequest{}) }
func (s *Store) Subgraph(ctx context.Context, center string, hops, limit int) (Graph, error) {
	if center == "" {
		return Graph{}, sql.ErrNoRows
	}
	return s.InspectGraph(ctx, GraphRequest{Center: center, Hops: hops, Limit: limit})
}
func (s *Store) InspectGraph(ctx context.Context, req GraphRequest) (Graph, error) {
	g, err := s.ensureFresh(ctx)
	if err = cmp.Or(ctx.Err(), err); err != nil {
		return Graph{}, err
	}
	unfiltered := req.Center == "" && !req.EdgeFilter.active()
	if unfiltered {
		if cached := g.cachedGraph.Load(); cached != nil {
			return Graph{Nodes: slices.Clone(cached.Nodes), Edges: slices.Clone(cached.Edges)}, nil
		}
	}
	matches, paths := req.EdgeFilter.matcher(), g.ordered
	var included map[string]bool
	if req.Center != "" {
		if _, ok := g.pathToID[req.Center]; !ok {
			return Graph{}, sql.ErrNoRows
		}
		included = map[string]bool{req.Center: true}
		if lim := min(req.Limit, 5000); lim > 1 {
			g.walk(ctx, req.Center, ScopeNeighbors, min(req.Hops, 6), matches, true, func(_, peer string, _ int) bool {
				included[peer] = true
				return len(included) < lim
			})
		}
		paths = slices.Sorted(maps.Keys(included))
	}
	res := Graph{Nodes: make([]Node, 0, len(paths)), Edges: []Edge{}}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return Graph{}, err
		}
		res.Nodes = append(res.Nodes, g.docs[g.pathToID[p]].Node)
		for _, e := range g.out[p] {
			if e.target != p && (included == nil || included[e.target]) {
				if k := e.kind.Value(); matches.allows(k) {
					res.Edges = append(res.Edges, Edge{Source: p, Target: e.target, Relation: k.relation, Hierarchy: k.hierarchy, TreeScope: k.scope, IsHierarchy: k.isHierarchy})
				}
			}
		}
	}
	if unfiltered {
		g.cachedGraph.Store(&Graph{Nodes: slices.Clone(res.Nodes), Edges: slices.Clone(res.Edges)})
	}
	return res, nil
}
func (s *Store) ParentCycle(ctx context.Context, path, scope string, filter EdgeFilter) ([]string, error) {
	g, err := s.ensureFresh(ctx)
	if err = cmp.Or(ctx.Err(), err); err != nil {
		return nil, err
	}
	roots := g.ordered
	if path != "" {
		if _, ok := g.pathToID[path]; !ok {
			return nil, sql.ErrNoRows
		}
		roots = []string{path}
	}
	matches, scopes := filter.matcher(), []string{scope}
	if path != "" && scope == "" {
		for _, e := range g.out[path] {
			if k := e.kind.Value(); k.isHierarchy && k.scope != "" && matches.allows(k) && !slices.Contains(scopes, k.scope) {
				scopes = append(scopes, k.scope)
			}
		}
	}
	for _, sc := range scopes {
		cycle, err := depthFirst(ctx, roots, g.out, func(e graphEdge) string {
			k := e.kind.Value()
			return iff(k.isHierarchy && k.scope == sc && matches.allows(k), e.target, "")
		}, nil)
		if err != nil || len(cycle) > 0 {
			return cycle, err
		}
	}
	return []string{}, nil
}
func (s *Store) SupersededPaths() map[string]bool {
	g, err := s.ensureFresh(context.Background())
	if err != nil {
		g = s.snap.Load()
	}
	return maps.Clone(g.superseded)
}
