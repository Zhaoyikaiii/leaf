package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"
	"unique"

	"leaf.local/app/internal/dbsql"
	"leaf.local/app/internal/enum"
)

// Edges share relation metadata and use the same paths as the catalog.
// Incoming edges point back to the source and share the same kind handle.
type edgeKind struct {
	relation, hierarchy, scope string
	isHierarchy, isProperty    bool
}

type graphEdge struct {
	target string
	kind   unique.Handle[edgeKind]
}

type graphNode struct {
	Node
	tags       []string
	properties map[string]any
}

type adjacency struct {
	folderHierarchies    []string
	supersessionRelation string
	properties           map[string]PropertyRule
	nodes                map[string]graphNode
	ordered              []string
	out                  map[string][]graphEdge
	in                   map[string][]graphEdge
	superseded           map[string]bool
}

type memoryGraph struct {
	mu       sync.RWMutex
	revision int64
	adjacency
}

func (g *adjacency) addNode(row dbsql.GraphNodesRow) error {
	n := graphNode{Node: Node{Path: row.Path, Title: row.Title, Entity: unique.Make(row.Entity).Value()}}
	if row.Tags != "[]" {
		if err := json.Unmarshal([]byte(row.Tags), &n.tags); err != nil {
			return err
		}
	}
	if row.Properties != "{}" {
		if err := json.Unmarshal([]byte(row.Properties), &n.properties); err != nil {
			return err
		}
		n.Status, _ = n.properties["status"].(string)
	}
	g.nodes[row.Path] = n
	return nil
}

// Read the catalog and stream edges in two statements for both the initial
// import and a batch of changed sources. An empty string loads every node.
func (g *adjacency) load(ctx context.Context, tx *sql.Tx, paths string) error {
	nodes, err := dbsql.New(tx).GraphNodes(ctx, paths)
	if err != nil {
		return err
	}
	g.nodes = make(map[string]graphNode, len(nodes))
	g.ordered = make([]string, 0, len(nodes))
	for _, row := range nodes {
		if err := g.addNode(row); err != nil {
			return err
		}
		g.ordered = append(g.ordered, row.Path)
	}
	var args []any
	query := dbsql.GraphEdges
	if paths != "" {
		query, args = dbsql.GraphEdgesFrom, []any{paths}
	}
	g.out = make(map[string][]graphEdge)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var source, target string
		var k edgeKind
		if err := rows.Scan(&source, &target, &k.relation, &k.hierarchy, &k.scope, &k.isHierarchy, &k.isProperty); err != nil {
			return err
		}
		if n, ok := g.nodes[target]; ok {
			target = n.Path // Share the catalog string on a bulk load.
		}
		g.out[source] = append(g.out[source], graphEdge{target, unique.Make(k)})
	}
	return rows.Err()
}

func loadGraph(ctx context.Context, tx *sql.Tx) (*memoryGraph, error) {
	g := &memoryGraph{}
	if err := g.load(ctx, tx, ""); err != nil {
		return nil, err
	}
	vault, err := dbsql.New(tx).BoundVault(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		rules, err := compileSchema(nil)
		if err != nil {
			return nil, err
		}
		g.folderHierarchies = rules.folders
	case err != nil:
		return nil, err
	default:
		g.revision = vault.GraphRevision
		g.supersessionRelation = vault.SupersessionRelation
		if err := json.Unmarshal([]byte(vault.FolderHierarchies), &g.folderHierarchies); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(vault.PropertySchema), &g.properties); err != nil {
			return nil, err
		}
	}
	g.in = make(map[string][]graphEdge)
	g.superseded = make(map[string]bool)
	for _, path := range g.ordered {
		g.indexEdges(path)
	}
	for path := range g.in {
		g.markSuperseded(path)
	}
	return g, nil
}

func (g *adjacency) indexEdges(path string) {
	for _, e := range g.out[path] {
		g.in[e.target] = append(g.in[e.target], graphEdge{path, e.kind})
	}
}

func (g *adjacency) markSuperseded(path string) {
	if g.supersessionRelation == "" {
		return
	}
	delete(g.superseded, path)
	for _, e := range g.in[path] {
		if k := e.kind.Value(); e.target != path && k.isProperty && k.relation == g.supersessionRelation {
			g.superseded[path] = true
			return
		}
	}
}

func (s *Store) commitGraph(ctx context.Context, tx *sql.Tx, changed map[string]bool, refresh bool, revision int64) (bool, error) {
	// syncMu serializes publishers. Prepare the replacement without blocking
	// readers, then publish the catalog and the edges together after commit.
	g := s.graph
	reload := refresh || len(changed) > 16 && len(changed) > len(g.nodes)/2
	var next adjacency
	var topology bool
	if reload {
		full, err := loadGraph(ctx, tx)
		if err != nil {
			return false, err
		}
		next = full.adjacency
		topology = next.supersessionRelation != g.supersessionRelation || !slices.Equal(next.folderHierarchies, g.folderHierarchies) ||
			!slices.Equal(next.ordered, g.ordered) || !maps.EqualFunc(next.out, g.out, slices.Equal[[]graphEdge])
	} else {
		paths, err := dbsql.PathList(changed)
		if err != nil {
			return false, err
		}
		if err := next.load(ctx, tx, paths); err != nil {
			return false, err
		}
		topology = len(next.nodes) != len(changed)
		for path := range next.nodes {
			_, exists := g.nodes[path]
			topology = topology || !exists || !slices.Equal(g.out[path], next.out[path])
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if reload {
		g.adjacency = next
	} else {
		g.apply(changed, next)
	}
	g.revision = revision
	return topology, nil
}

func (g *adjacency) apply(changed map[string]bool, next adjacency) {
	touched := map[string]bool{}
	var added []string
	for p := range changed {
		for _, e := range g.out[p] {
			touched[e.target] = true
		}
		if _, before := g.nodes[p]; !before && next.nodes[p].Path != "" {
			added = append(added, p)
		}
		delete(g.out, p)
		delete(g.nodes, p)
	}
	for target := range touched {
		g.in[target] = slices.DeleteFunc(g.in[target], func(e graphEdge) bool { return changed[e.target] })
	}
	maps.Copy(g.nodes, next.nodes)
	maps.Copy(g.out, next.out)
	if len(next.nodes) < len(changed) {
		g.ordered = slices.DeleteFunc(g.ordered, func(p string) bool { return g.nodes[p].Path == "" })
	}
	if len(added) != 0 {
		g.ordered = append(g.ordered, added...)
		slices.Sort(g.ordered)
	}
	for path, edges := range next.out {
		g.indexEdges(path)
		for _, e := range edges {
			touched[e.target] = true
		}
	}
	for target := range touched {
		g.markSuperseded(target)
		if len(g.in[target]) == 0 {
			delete(g.in, target)
		} else {
			slices.SortFunc(g.in[target], func(a, b graphEdge) int { return strings.Compare(a.target, b.target) })
		}
	}
}

// Merge the two sorted lists, yielding each neighbor and its direction once.
func (g *adjacency) adjacent(path string, matches edgeMatch) iter.Seq2[string, enum.EdgeDirection] {
	return func(yield func(string, enum.EdgeDirection) bool) {
		consume := func(edges []graphEdge, peer string) ([]graphEdge, bool) {
			matched := false
			for len(edges) > 0 && edges[0].target == peer {
				matched = matched || matches.allows(edges[0].kind.Value())
				edges = edges[1:]
			}
			return edges, matched
		}
		out, in := g.out[path], g.in[path]
		for len(out) > 0 || len(in) > 0 {
			var peer string
			if len(in) == 0 || len(out) > 0 && out[0].target < in[0].target {
				peer = out[0].target
			} else {
				peer = in[0].target
			}
			var incoming, outgoing bool
			in, incoming = consume(in, peer)
			out, outgoing = consume(out, peer)
			if peer == path || !incoming && !outgoing {
				continue
			}
			direction := enum.EdgeBoth
			if !incoming {
				direction = enum.EdgeOut
			} else if !outgoing {
				direction = enum.EdgeIn
			}
			if !yield(peer, direction) {
				return
			}
		}
	}
}

func (s *Store) Graph(ctx context.Context) (Graph, error) {
	return s.InspectGraph(ctx, GraphRequest{})
}

func (s *Store) Subgraph(ctx context.Context, center string, hops, limit int) (Graph, error) {
	if center == "" {
		return Graph{}, sql.ErrNoRows
	}
	return s.InspectGraph(ctx, GraphRequest{Center: center, Hops: hops, Limit: limit})
}

type GraphRequest struct {
	Center string
	Hops   int
	Limit  int
	EdgeFilter
}

// InspectGraph applies the same edge filter during traversal and export.
func (s *Store) InspectGraph(ctx context.Context, req GraphRequest) (Graph, error) {
	matches := req.EdgeFilter.matcher()
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return Graph{}, err
	}
	paths := g.ordered
	var included map[string]bool
	if req.Center != "" {
		if _, found := g.nodes[req.Center]; !found {
			return Graph{}, sql.ErrNoRows
		}
		included = map[string]bool{req.Center: true}
		limit := min(req.Limit, 5000)
		if limit > 1 {
			g.walk(ctx, req.Center, enum.ScopeNeighbors, min(req.Hops, 6), matches, true, func(_, peer string, _ int) bool {
				included[peer] = true
				return len(included) < limit
			})
		}
		paths = slices.Sorted(maps.Keys(included))
	}
	result := Graph{Nodes: make([]Node, 0, len(paths)), Edges: []Edge{}}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return Graph{}, err
		}
		result.Nodes = append(result.Nodes, g.nodes[path].Node)
		for _, e := range g.out[path] {
			if e.target == path || included != nil && !included[e.target] {
				continue
			}
			kind := e.kind.Value()
			if matches.allows(kind) {
				result.Edges = append(result.Edges, Edge{
					Source: path, Target: e.target, Relation: kind.relation,
					Hierarchy: kind.hierarchy, TreeScope: kind.scope, IsHierarchy: kind.isHierarchy,
				})
			}
		}
	}
	return result, nil
}

// ParentCycle returns a witness including the repeated closing path.
func (s *Store) ParentCycle(ctx context.Context, path, scope string, filter EdgeFilter) ([]string, error) {
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	roots := g.ordered
	if path != "" {
		if _, found := g.nodes[path]; !found {
			return nil, sql.ErrNoRows
		}
		roots = []string{path}
	}
	matches := filter.matcher()
	return depthFirst(ctx, roots, g.out, func(e graphEdge) string {
		if kind := e.kind.Value(); kind.isHierarchy && kind.scope == scope && matches.allows(kind) {
			return e.target
		}
		return ""
	}, nil)
}
