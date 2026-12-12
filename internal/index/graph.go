package index

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"iter"
	"maps"
	"slices"
	"sync"
	"unique"

	"leaf.local/app/internal/dbsql"
	"leaf.local/app/internal/enum"
)

// An edge shares its relation and scope with other occurrences. The reverse
// index records a source once even if it has several relations to one target.
type edgeKind struct {
	relation, hierarchy, scope string
	isHierarchy, isProperty    bool
}
type graphEdge struct {
	target int64
	kind   unique.Handle[edgeKind]
}

type adjacency struct {
	folderHierarchies    []string
	supersessionRelation string
	nodes                map[int64]Node
	paths                map[string]int64
	out                  map[int64][]graphEdge
	in                   map[int64][]int64
	supersededCount      map[int64]int
}

type memoryGraph struct {
	mu       sync.RWMutex
	revision int64
	adjacency
}

func loadGraph(ctx context.Context, tx *sql.Tx) (*memoryGraph, error) {
	q := dbsql.New(tx)
	nodes, err := q.GraphNodes(ctx)
	if err != nil {
		return nil, err
	}
	g := &memoryGraph{adjacency: adjacency{
		nodes: make(map[int64]Node, len(nodes)), paths: make(map[string]int64, len(nodes)),
		out: make(map[int64][]graphEdge), in: make(map[int64][]int64),
		supersededCount: make(map[int64]int),
	}}
	vault, err := q.BoundVault(ctx)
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
	}
	for _, n := range nodes {
		g.nodes[n.NodeID] = Node{Path: n.Path, Title: n.Title, Entity: unique.Make(n.Entity).Value()}
		g.paths[n.Path] = n.NodeID
	}
	// Stream this unbounded result. The graph already owns the final
	// adjacency lists, so retaining a second slice costs O(edges) extra.
	rows, err := tx.QueryContext(ctx, dbsql.GraphEdges)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// The SQL order starts with source and target paths, so both directions
	// start in path order and duplicate endpoints are consecutive.
	var e dbsql.GraphEdgesRow
	for rows.Next() {
		if err := rows.Scan(&e.SourceID, &e.TargetID, &e.Relation, &e.Hierarchy, &e.TreeScope, &e.IsHierarchy, &e.IsProperty); err != nil {
			return nil, err
		}
		in := g.in[e.TargetID]
		if len(in) == 0 || in[len(in)-1] != e.SourceID {
			g.in[e.TargetID] = append(in, e.SourceID)
		}
		kind := edgeKind{e.Relation, e.Hierarchy, e.TreeScope, e.IsHierarchy != 0, e.IsProperty != 0}
		g.out[e.SourceID] = append(g.out[e.SourceID], graphEdge{e.TargetID, unique.Make(kind)})
		if e.SourceID != e.TargetID && g.isSupersession(kind) {
			g.supersededCount[e.TargetID]++
		}
	}
	return g, rows.Err()
}

type graphChange struct {
	id   int64
	node Node
	out  []graphEdge
}

func (s *Store) commitGraph(ctx context.Context, tx *sql.Tx, changed map[string]bool, refresh bool, revision int64) (bool, error) {
	g := s.graph
	// For an initial import or a bulk rewrite, scan the catalog and edges once.
	// syncMu serializes publishers; graph readers only read the current maps.
	g.mu.RLock()
	reload := refresh || len(changed) > 16 && len(changed) > len(g.nodes)/2
	g.mu.RUnlock()
	if reload {
		next, err := loadGraph(ctx, tx)
		if err != nil {
			return false, err
		}
		g.mu.RLock()
		topologyChanged := !g.sameTopology(&next.adjacency)
		g.mu.RUnlock()
		g.mu.Lock()
		defer g.mu.Unlock()
		if err := tx.Commit(); err != nil {
			return false, err
		}
		g.adjacency, g.revision = next.adjacency, next.revision
		return topologyChanged, nil
	}
	q := dbsql.New(tx)
	updates := make([]graphChange, 0, len(changed))
	for path := range changed {
		n, err := q.GraphNode(ctx, path)
		if errors.Is(err, sql.ErrNoRows) {
			continue // Deleted paths have no replacement.
		}
		if err != nil {
			return false, err
		}
		edges, err := q.GraphEdgesFrom(ctx, path)
		if err != nil {
			return false, err
		}
		u := graphChange{id: n.NodeID, node: Node{Path: path, Title: n.Title, Entity: unique.Make(n.Entity).Value()}}
		for _, e := range edges {
			u.out = append(u.out, graphEdge{e.TargetID, unique.Make(edgeKind{e.Relation, e.Hierarchy, e.TreeScope, e.IsHierarchy != 0, e.IsProperty != 0})})
		}
		updates = append(updates, u)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := tx.Commit(); err != nil {
		return false, err
	}
	topologyChanged := len(changed) != len(updates) // A changed path with no replacement was deleted.
	for _, u := range updates {
		id, ok := g.paths[u.node.Path]
		if !ok || !slices.Equal(g.out[id], u.out) {
			topologyChanged = true
			break
		}
	}
	g.apply(changed, updates)
	g.revision = revision
	return topologyChanged, nil
}

func (g *adjacency) sameTopology(next *adjacency) bool {
	if g.supersessionRelation != next.supersessionRelation || !slices.Equal(g.folderHierarchies, next.folderHierarchies) || len(g.paths) != len(next.paths) {
		return false
	}
	for path, id := range g.paths {
		other, ok := next.paths[path]
		if !ok || !slices.EqualFunc(g.out[id], next.out[other], func(a, b graphEdge) bool {
			return a.kind == b.kind && g.nodes[a.target].Path == next.nodes[b.target].Path
		}) {
			return false
		}
	}
	return true
}

func (g *adjacency) apply(changed map[string]bool, updates []graphChange) {
	oldSources := make(map[int64]bool, len(changed))
	touched := make(map[int64]bool)
	for path := range changed {
		id, ok := g.paths[path]
		if !ok {
			continue
		}
		oldSources[id] = true
		for _, e := range g.out[id] {
			touched[e.target] = true
			if id != e.target && g.isSupersession(e.kind.Value()) {
				g.supersededCount[e.target]--
				if g.supersededCount[e.target] == 0 {
					delete(g.supersededCount, e.target)
				}
			}
		}
		delete(g.out, id)
		delete(g.paths, path)
		delete(g.nodes, id)
	}
	for target := range touched {
		g.in[target] = slices.DeleteFunc(g.in[target], func(id int64) bool { return oldSources[id] })
	}
	for _, u := range updates {
		g.nodes[u.id], g.paths[u.node.Path] = u.node, u.id
		if len(u.out) > 0 {
			g.out[u.id] = u.out
		}
		for i, e := range u.out {
			if u.id != e.target && g.isSupersession(e.kind.Value()) {
				g.supersededCount[e.target]++
			}
			if i == 0 || u.out[i-1].target != e.target {
				g.in[e.target] = append(g.in[e.target], u.id)
				touched[e.target] = true
			}
		}
	}
	for target := range touched {
		if len(g.in[target]) == 0 {
			delete(g.in, target)
			continue
		}
		slices.SortFunc(g.in[target], g.comparePaths)
	}
}

func (g *adjacency) isSupersession(kind edgeKind) bool {
	return kind.isProperty && kind.relation == g.supersessionRelation
}

func (g *adjacency) comparePaths(a, b int64) int {
	return cmp.Compare(g.nodes[a].Path, g.nodes[b].Path)
}

// adjacent merges the two path-ordered lists without allocating a set or a
// result slice. Multiple relations on an outbound edge yield one neighbor.
func (g *adjacency) adjacent(id int64, matches edgeMatch) iter.Seq2[int64, enum.EdgeDirection] {
	return func(yield func(int64, enum.EdgeDirection) bool) {
		out, in := g.out[id], g.in[id]
		for len(out) > 0 || len(in) > 0 {
			var neighbor int64
			if len(in) == 0 || (len(out) > 0 && g.comparePaths(out[0].target, in[0]) < 0) {
				neighbor = out[0].target
			} else {
				neighbor = in[0]
			}
			incoming := len(in) > 0 && in[0] == neighbor
			if incoming {
				in = in[1:]
			}
			outgoing := false
			for len(out) > 0 && out[0].target == neighbor {
				outgoing = outgoing || matches == nil || matches(out[0].kind.Value())
				out = out[1:]
			}
			if neighbor == id {
				continue
			}
			if incoming && matches != nil {
				incoming = slices.ContainsFunc(g.edgesTo(neighbor, id), func(e graphEdge) bool { return matches(e.kind.Value()) })
			}
			var direction enum.EdgeDirection
			switch {
			case incoming && outgoing:
				direction = enum.EdgeBoth
			case incoming:
				direction = enum.EdgeIn
			case outgoing:
				direction = enum.EdgeOut
			default:
				continue
			}
			if !yield(neighbor, direction) {
				return
			}
		}
	}
}

func (s *Store) Graph(ctx context.Context) (Graph, error) {
	return s.InspectGraph(ctx, GraphRequest{})
}

// Subgraph returns the induced graph on at most limit nodes within hops of
// center, walking both directions. Equal-distance neighbors of a given node
// are visited in path order so truncation is deterministic.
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
	if req.Center == "" {
		return g.export(ctx, slices.Collect(maps.Keys(g.nodes)), nil, matches)
	}
	id, found := g.paths[req.Center]
	if !found {
		return Graph{}, sql.ErrNoRows
	}
	limit := max(1, min(req.Limit, 5000))
	order := []int64{id}
	seen := map[int64]bool{id: true}
	start := 0
	for depth := 0; depth < min(req.Hops, 6) && start < len(order) && len(order) < limit; depth++ {
		end := len(order)
		for _, current := range order[start:end] {
			if err := ctx.Err(); err != nil {
				return Graph{}, err
			}
			for neighbor := range g.adjacent(current, matches) {
				if !seen[neighbor] {
					seen[neighbor] = true
					order = append(order, neighbor)
					if len(order) == limit {
						break
					}
				}
			}
			if len(order) == limit {
				break
			}
		}
		start = end
	}
	return g.export(ctx, order, seen, matches)
}

func (g *adjacency) export(ctx context.Context, ids []int64, included map[int64]bool, matches edgeMatch) (Graph, error) {
	if err := ctx.Err(); err != nil {
		return Graph{}, err
	}
	slices.SortFunc(ids, g.comparePaths)
	result := Graph{Nodes: make([]Node, 0, len(ids)), Edges: []Edge{}}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return Graph{}, err
		}
		node := g.nodes[id]
		result.Nodes = append(result.Nodes, node)
		for _, e := range g.out[id] {
			if e.target == id || (included != nil && !included[e.target]) {
				continue
			}
			kind := e.kind.Value()
			if matches.allows(kind) {
				result.Edges = append(result.Edges, Edge{
					Source: node.Path, Target: g.nodes[e.target].Path, Relation: kind.relation,
					Hierarchy: kind.hierarchy, TreeScope: kind.scope, IsHierarchy: kind.isHierarchy,
				})
			}
		}
	}
	return result, nil
}

// ParentCycle finds a cycle reachable from path, or in any component when
// path is empty. Each tree scope is independent, including the default "".
// The repeated last path makes the closing edge explicit for callers.
func (s *Store) ParentCycle(ctx context.Context, path, scope string, filter EdgeFilter) ([]string, error) {
	matches := filter.matcher()
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var roots []int64
	if path == "" {
		roots = slices.SortedFunc(maps.Keys(g.nodes), g.comparePaths)
	} else {
		id, found := g.paths[path]
		if !found {
			return nil, sql.ErrNoRows
		}
		roots = []int64{id}
	}
	type frame struct {
		id   int64
		next int
	}
	// Active nodes map to their stack offset. Finished nodes map to -1.
	position := make(map[int64]int)
	var stack []frame
	for _, root := range roots {
		if _, seen := position[root]; seen {
			continue
		}
		stack = append(stack, frame{id: root})
		position[root] = 0
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			top := &stack[len(stack)-1]
			out := g.out[top.id]
			if top.next == len(out) {
				position[top.id] = -1
				stack = stack[:len(stack)-1]
				continue
			}
			e := out[top.next]
			top.next++
			if kind := e.kind.Value(); !kind.isHierarchy || kind.scope != scope || !matches.allows(kind) {
				continue
			}
			if start, seen := position[e.target]; seen {
				if start >= 0 {
					witness := make([]string, 0, len(stack)-start+1)
					for _, node := range stack[start:] {
						witness = append(witness, g.nodes[node.id].Path)
					}
					return append(witness, g.nodes[e.target].Path), nil
				}
				continue
			}
			position[e.target] = len(stack)
			stack = append(stack, frame{id: e.target})
		}
	}
	return []string{}, nil
}
