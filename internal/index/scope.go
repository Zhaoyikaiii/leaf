package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"slices"
	"strings"
)

var ErrInvalidQuery = errors.New("invalid query")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidQuery, fmt.Sprintf(format, args...))
}

type ScopeSpec struct {
	Anchors     []string `json:"anchors,omitempty"`
	Direction   string   `json:"direction,omitempty"`
	Combine     string   `json:"combine,omitempty"`
	TreeScope   string   `json:"tree_scope,omitempty"`
	Folder      string   `json:"folder,omitempty"`
	MaxDepth    int      `json:"max_depth,omitempty"`
	IncludeSelf bool     `json:"include_self,omitempty"`
}

func (s *Store) ResolveScope(spec ScopeSpec) (map[string]int, error) {
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.scope(context.Background(), spec)
}

// nil denotes the whole vault. An allocated empty map is an empty result.
func (g *adjacency) scope(ctx context.Context, spec ScopeSpec) (map[string]int, error) {
	if spec.Combine != "" && spec.Combine != "union" && spec.Combine != "intersect" {
		return nil, invalid("unknown scope combination %q", spec.Combine)
	}
	if spec.MaxDepth < 0 {
		return nil, invalid("negative max_depth")
	}
	if spec.Direction == "" {
		spec.Direction = "self"
	}
	switch spec.Direction {
	case "self", "ancestors", "descendants", "siblings", "neighbors":
	default:
		return nil, invalid("unknown scope direction %q", spec.Direction)
	}
	if len(spec.Anchors) == 0 && (spec.Direction != "self" || spec.Combine != "" || spec.TreeScope != "") {
		return nil, invalid("scope traversal requires anchors")
	}
	if spec.Folder != "" && (!g.folderTree || !validFolder(spec.Folder)) {
		return nil, invalid("invalid or disabled folder scope %q", spec.Folder)
	}
	var result map[string]int
	for _, p := range spec.Anchors {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var part map[string]int
		if spec.TreeScope == "folder_tree" {
			if !g.folderTree || spec.Direction != "descendants" || !validFolder(p) {
				return nil, invalid("folder_tree requires an enabled directory descendants scope")
			}
			part = g.folderPaths(p, spec.MaxDepth)
		} else {
			id, ok := g.paths[p]
			if !ok {
				return nil, fmt.Errorf("%s: %w", p, sql.ErrNoRows)
			}
			var err error
			part, err = g.reachable(ctx, id, spec)
			if err != nil {
				return nil, err
			}
		}
		if result == nil {
			result = part
			continue
		}
		if spec.Combine == "intersect" {
			for p, d := range result {
				other, ok := part[p]
				if !ok {
					delete(result, p)
				} else {
					result[p] = min(d, other)
				}
			}
		} else {
			for p, d := range part {
				if old, ok := result[p]; !ok || d < old {
					result[p] = d
				}
			}
		}
	}
	if spec.Folder != "" {
		if result == nil {
			return g.folderPaths(spec.Folder, spec.MaxDepth), nil
		}
		for p := range result {
			if _, ok := folderDistance(spec.Folder, p); !ok {
				delete(result, p)
			}
		}
	}
	return result, nil
}
func validFolder(p string) bool { return fs.ValidPath(p) && !strings.Contains(p, "\\") }
func folderDistance(folder, p string) (int, bool) {
	rel := p
	if folder != "." {
		var ok bool
		rel, ok = strings.CutPrefix(p, folder+"/")
		if !ok {
			return 0, false
		}
	}
	return strings.Count(rel, "/") + 1, true
}
func (g *adjacency) folderPaths(folder string, maxDepth int) map[string]int {
	result := map[string]int{}
	for p := range g.paths {
		if d, ok := folderDistance(folder, p); ok && (maxDepth == 0 || d <= maxDepth) {
			result[p] = d
		}
	}
	return result
}
func (g *adjacency) hierarchy(id int64, up bool, scope string) iter.Seq[int64] {
	return func(yield func(int64) bool) {
		matches := func(e graphEdge) bool {
			k := e.kind.Value()
			return k.isHierarchy && (scope == "" || scope == k.scope)
		}
		if up {
			for _, e := range g.out[id] {
				if matches(e) && !yield(e.target) {
					return
				}
			}
			return
		}
		for _, child := range g.in[id] {
			for _, e := range g.edgesTo(child, id) {
				if matches(e) {
					if !yield(child) {
						return
					}
					break
				}
			}
		}
	}
}
func (g *adjacency) reachable(ctx context.Context, start int64, s ScopeSpec) (map[string]int, error) {
	result := map[string]int{}
	if s.Direction == "self" || s.IncludeSelf {
		result[g.nodes[start].Path] = 0
	}
	if s.Direction == "self" {
		return result, nil
	}
	if s.Direction == "siblings" {
		if s.MaxDepth == 0 || s.MaxDepth >= 2 {
			for parent := range g.hierarchy(start, true, s.TreeScope) {
				for child := range g.hierarchy(parent, false, s.TreeScope) {
					if child != start {
						result[g.nodes[child].Path] = 2
					}
				}
			}
		}
		return result, ctx.Err()
	}
	depthLimit := s.MaxDepth
	if depthLimit == 0 && s.Direction == "neighbors" {
		depthLimit = 1
	}
	queue := []int64{start}
	seen := map[int64]bool{start: true}
	for depth := 1; len(queue) > 0 && (depthLimit == 0 || depth <= depthLimit); depth++ {
		var next []int64
		visit := func(id int64) {
			if !seen[id] {
				seen[id] = true
				result[g.nodes[id].Path] = depth
				next = append(next, id)
			}
		}
		for _, id := range queue {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if s.Direction == "neighbors" {
				for n := range g.adjacent(id) {
					if s.TreeScope == "" || g.connectedInScope(id, n, s.TreeScope) {
						visit(n)
					}
				}
			} else {
				for n := range g.hierarchy(id, s.Direction == "ancestors", s.TreeScope) {
					visit(n)
				}
			}
		}
		queue = next
	}
	return result, nil
}
func (g *adjacency) connectedInScope(a, b int64, scope string) bool {
	for _, e := range g.edgesTo(a, b) {
		if e.kind.Value().scope == scope {
			return true
		}
	}
	for _, e := range g.edgesTo(b, a) {
		if e.kind.Value().scope == scope {
			return true
		}
	}
	return false
}
func (s *Store) SupersededPaths() map[string]bool {
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.superseded()
}
func (g *adjacency) superseded() map[string]bool {
	out := map[string]bool{}
	for _, edges := range g.out {
		for _, e := range edges {
			if e.kind.Value().relation == "supersedes" {
				out[g.nodes[e.target].Path] = true
			}
		}
	}
	return out
}

// Outgoing edges are ordered by target path, then by relation and tree.
func (g *adjacency) edgesTo(from, to int64) []graphEdge {
	edges := g.out[from]
	start, ok := slices.BinarySearchFunc(edges, to, func(e graphEdge, id int64) int { return g.comparePaths(e.target, id) })
	if !ok {
		return nil
	}
	end := start + 1
	for end < len(edges) && edges[end].target == to {
		end++
	}
	return edges[start:end]
}
