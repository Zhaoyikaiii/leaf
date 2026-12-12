package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"slices"
	"strings"

	"leaf.local/app/internal/enum"
)

var ErrInvalidQuery = errors.New("invalid query")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidQuery, fmt.Sprintf(format, args...))
}

type ScopeSpec struct {
	Anchors     []string              `json:"anchors,omitempty" jsonschema:"Vault-relative note paths. To scope a view to a project, pass its project note path and omit direction to include descendants."`
	Direction   enum.ScopeDirection   `json:"direction,omitempty" jsonschema:"Traversal from anchors: self, ancestors, descendants, siblings, neighbors, outgoing or incoming. Use descendants for project tasks."`
	Combine     enum.ScopeCombination `json:"combine,omitempty"`
	TreeScope   string                `json:"tree_scope,omitempty"`
	Folder      string                `json:"folder,omitempty" jsonschema:"Vault-relative directory, including subfolders. A trailing slash is optional. No anchors or direction needed."`
	MaxDepth    int                   `json:"max_depth,omitempty"`
	IncludeSelf bool                  `json:"include_self,omitempty"`
	EdgeFilter
}

func (s *Store) ResolveScope(spec ScopeSpec) (map[string]int, error) {
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.scope(context.Background(), spec)
}

// nil denotes the whole vault. An allocated empty map is an empty result.
func (g *adjacency) scope(ctx context.Context, spec ScopeSpec) (map[string]int, error) {
	if spec.Combine != "" && spec.Combine != enum.ScopeUnion && spec.Combine != enum.ScopeIntersect {
		return nil, invalid("unknown scope combination %q", spec.Combine)
	}
	if spec.MaxDepth < 0 {
		return nil, invalid("negative max_depth")
	}
	if spec.Direction == "" {
		spec.Direction = enum.ScopeSelf
	}
	switch spec.Direction {
	case enum.ScopeSelf, enum.ScopeAncestors, enum.ScopeDescendants, enum.ScopeSiblings, enum.ScopeNeighbors, enum.ScopeOutgoing, enum.ScopeIncoming:
	default:
		return nil, invalid("unknown scope direction %q", spec.Direction)
	}
	if len(spec.Anchors) == 0 && (spec.Direction != enum.ScopeSelf || spec.Combine != "" || spec.TreeScope != "") {
		return nil, invalid("scope traversal requires anchors")
	}
	if spec.Folder != "" {
		// describe_schema 显示的目录带末尾斜杠。保留对绝对路径和上级路径的校验。
		folder := strings.TrimSuffix(spec.Folder, "/")
		if len(g.folderHierarchies) == 0 || !validFolder(folder) {
			return nil, invalid("invalid or disabled folder scope %q", spec.Folder)
		}
		spec.Folder = folder
	}
	matches := spec.EdgeFilter.matcher()
	folderScope := slices.Contains(g.folderHierarchies, spec.TreeScope)
	treeMatches := matches.inTree(spec.TreeScope)
	var result map[string]int
	for _, p := range spec.Anchors {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var part map[string]int
		if folderScope {
			p = strings.TrimSuffix(p, "/")
			if spec.Direction != enum.ScopeDescendants || !validFolder(p) {
				return nil, invalid("filesystem hierarchy %q requires directory anchors and descendants", spec.TreeScope)
			}
			part = map[string]int{}
			if matches.allows(edgeKind{hierarchy: spec.TreeScope, isHierarchy: true}) {
				part = g.folderPaths(p, spec.MaxDepth)
			}
		} else {
			if _, ok := g.nodes[p]; !ok {
				return nil, fmt.Errorf("%s: %w", p, sql.ErrNoRows)
			}
			var err error
			part, err = g.reachable(ctx, p, spec, treeMatches)
			if err != nil {
				return nil, err
			}
		}
		if result == nil {
			result = part
			continue
		}
		if spec.Combine == enum.ScopeIntersect {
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
	start := 0
	if folder != "." {
		start, _ = slices.BinarySearch(g.ordered, folder+"/")
	}
	for _, p := range g.ordered[start:] {
		d, ok := folderDistance(folder, p)
		if !ok {
			break
		}
		if maxDepth == 0 || d <= maxDepth {
			result[p] = d
		}
	}
	return result
}
func (g *adjacency) step(id string, direction enum.ScopeDirection, matches edgeMatch) iter.Seq[string] {
	return func(yield func(string) bool) {
		if direction == enum.ScopeNeighbors {
			for p := range g.adjacent(id, matches) {
				if !yield(p) {
					return
				}
			}
			return
		}
		hierarchyOnly := direction == enum.ScopeAncestors || direction == enum.ScopeDescendants
		edges := g.out[id]
		if direction == enum.ScopeDescendants || direction == enum.ScopeIncoming {
			edges = g.in[id]
		}
		var seen map[string]bool
		for _, e := range edges {
			k := e.kind.Value()
			if (hierarchyOnly && !k.isHierarchy) || !matches.allows(k) {
				continue
			}
			if !hierarchyOnly {
				if seen == nil {
					seen = map[string]bool{}
				}
				if seen[e.target] {
					continue
				}
				seen[e.target] = true
			}
			if !yield(e.target) {
				return
			}
		}
	}
}

func (g *adjacency) reachable(ctx context.Context, start string, s ScopeSpec, matches edgeMatch) (map[string]int, error) {
	result := map[string]int{}
	if s.Direction == enum.ScopeSelf || s.IncludeSelf {
		result[start] = 0
	}
	if s.Direction == enum.ScopeSelf {
		return result, nil
	}
	if s.Direction == enum.ScopeSiblings {
		if s.MaxDepth == 0 || s.MaxDepth >= 2 {
			for parent := range g.step(start, enum.ScopeAncestors, matches) {
				for child := range g.step(parent, enum.ScopeDescendants, matches) {
					if child != start {
						result[child] = 2
					}
				}
			}
		}
		return result, ctx.Err()
	}
	depthLimit := s.MaxDepth
	if depthLimit == 0 && (s.Direction == enum.ScopeNeighbors || s.Direction == enum.ScopeOutgoing || s.Direction == enum.ScopeIncoming) {
		depthLimit = 1
	}
	if depthLimit == 0 {
		depthLimit = len(g.nodes)
	}
	g.walk(ctx, start, s.Direction, depthLimit, matches, true, func(_, peer string, depth int) bool {
		result[peer] = depth
		return true
	})
	return result, ctx.Err()
}

// Visit each shortest path once. Related evidence needs the actual previous hop.
func (g *adjacency) walk(ctx context.Context, start string, direction enum.ScopeDirection, limit int, matches edgeMatch, includeSuperseded bool, visit func(string, string, int) bool) {
	queue := []string{start}
	seen := map[string]bool{start: true}
	for depth := 1; len(queue) > 0 && depth <= limit; depth++ {
		var next []string
		for _, p := range queue {
			if ctx.Err() != nil {
				return
			}
			for peer := range g.step(p, direction, matches) {
				if seen[peer] || !includeSuperseded && g.superseded[peer] {
					continue
				}
				if !visit(p, peer, depth) {
					return
				}
				seen[peer] = true
				if depth < limit {
					next = append(next, peer)
				}
			}
		}
		queue = next
	}
}

func (s *Store) SupersededPaths() map[string]bool {
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	return maps.Clone(g.superseded)
}
