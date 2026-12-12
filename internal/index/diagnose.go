package index

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"

	"leaf.local/app/internal/dbsql"
)

type DiagnoseRequest struct {
	Limit int `json:"limit,omitempty" jsonschema:"Maximum findings in each category, 1 to 1000 (default 100)"`
}

type Findings[T any] struct {
	Total int `json:"total"`
	Items []T `json:"items"`
}

func (f *Findings[T]) add(item T, limit int) {
	f.Total++
	if len(f.Items) < limit {
		f.Items = append(f.Items, item)
	}
}

type Diagnosis struct {
	GraphRevision   int64                    `json:"graph_revision"`
	LinkIssues      Findings[LinkIssue]      `json:"link_issues"`
	HierarchyCycles Findings[HierarchyCycle] `json:"hierarchy_cycles"`
	RelationCycles  Findings[RelationCycle]  `json:"relation_cycles"`
	IsolatedNotes   Findings[Node]           `json:"isolated_notes"`
	StaleLinks      Findings[LinkIssue]      `json:"stale_links"`
}

type LinkIssue struct {
	Origin         string `json:"origin"`
	Ordinal        int64  `json:"ordinal"`
	Source         string `json:"source,omitempty"`
	RawSource      string `json:"raw_source,omitempty"`
	Raw            string `json:"raw"`
	Target         string `json:"target,omitempty"`
	Relation       string `json:"relation"`
	Status         string `json:"status"`
	Fragment       string `json:"fragment,omitempty"`
	FragmentStatus string `json:"fragment_status,omitempty"`
}

// A group of notes mutually reachable by hierarchy edges in one tree.
type HierarchyCycle struct {
	TreeScope string   `json:"tree_scope"`
	Paths     []string `json:"paths"`
}

// Paths follows the declared relation direction and closes the cycle.
type RelationCycle struct {
	Relation string   `json:"relation"`
	Paths    []string `json:"paths"`
}

func (s *Store) DiagnoseVault(ctx context.Context, root string, req DiagnoseRequest) (Diagnosis, error) {
	if req.Limit == 0 {
		req.Limit = 100
	}
	if req.Limit < 1 || req.Limit > 1000 {
		return Diagnosis{}, invalid("limit must be between 1 and 1000")
	}
	report := Diagnosis{
		LinkIssues:      Findings[LinkIssue]{Items: []LinkIssue{}},
		HierarchyCycles: Findings[HierarchyCycle]{Items: []HierarchyCycle{}},
		RelationCycles:  Findings[RelationCycle]{Items: []RelationCycle{}},
		IsolatedNotes:   Findings[Node]{Items: []Node{}},
		StaleLinks:      Findings[LinkIssue]{Items: []LinkIssue{}},
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return Diagnosis{}, err
	}
	defer dir.Close()
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Diagnosis{}, err
	}
	defer tx.Rollback()
	checks := make(cycleChecks)
	var supersessionRelation string
	err = s.readGraphSnapshot(ctx, tx, func(g *adjacency, revision int64) error {
		report.GraphRevision = revision
		supersessionRelation = g.supersessionRelation
		for _, path := range g.ordered {
			if err := ctx.Err(); err != nil {
				return err
			}
			connected := slices.ContainsFunc(g.in[path], func(e graphEdge) bool { return e.target != path })
			for _, e := range g.out[path] {
				connected = connected || e.target != path
				kind := e.kind.Value()
				if kind.isHierarchy {
					checks.add(cycleKey{scope: kind.scope}, path, e.target, nil)
				}
				if (kind.isProperty || kind.hierarchy != "") && rules.relations[kind.relation].Acyclic {
					checks.add(cycleKey{relation: kind.relation}, path, e.target, nil)
				}
			}
			if !connected {
				report.IsolatedNotes.add(g.nodes[path].Node, req.Limit)
			}
		}
		return nil
	})
	if err != nil {
		return Diagnosis{}, err
	}
	if err := report.readLinkIssues(ctx, tx, supersessionRelation, req.Limit); err != nil {
		return Diagnosis{}, err
	}
	if err := tx.Commit(); err != nil {
		return Diagnosis{}, err
	}
	err = checks.visit(ctx, func(key cycleKey, graph *diagnosticGraph, component []string) error {
		if key.relation == "" {
			if len(report.HierarchyCycles.Items) < req.Limit {
				component = slices.Clone(component)
				slices.Sort(component)
			}
			report.HierarchyCycles.add(HierarchyCycle{TreeScope: key.scope, Paths: component}, req.Limit)
			return nil
		}
		var paths []string
		if len(report.RelationCycles.Items) < req.Limit {
			var err error
			paths, err = graph.cyclePath(ctx, component)
			if err != nil {
				return err
			}
		}
		report.RelationCycles.add(RelationCycle{Relation: key.relation, Paths: paths}, req.Limit)
		return nil
	})
	if err != nil {
		return Diagnosis{}, err
	}
	return report, ctx.Err()
}

func (r *Diagnosis) readLinkIssues(ctx context.Context, tx *sql.Tx, supersessionRelation string, limit int) error {
	rows, err := tx.QueryContext(ctx, dbsql.DiagnosticLinks, supersessionRelation)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var issue LinkIssue
		var kind string
		var stale bool
		if err := rows.Scan(&issue.Origin, &issue.Ordinal, &issue.Source, &issue.RawSource, &issue.Raw, &issue.Target,
			&issue.Relation, &kind, &issue.Status, &issue.Fragment, &issue.FragmentStatus, &stale); err != nil {
			return err
		}
		if issue.Status == "missing" && !isNoteLink(kind, issue.Raw) {
			continue
		}
		if stale {
			r.StaleLinks.add(issue, limit)
		}
		if issue.Status != "resolved" || issue.FragmentStatus == "missing" || issue.FragmentStatus == "ambiguous" {
			r.LinkIssues.add(issue, limit)
		}
	}
	return rows.Err()
}

// Hierarchies share a graph per scope. Acyclic relations have their own
// vault-wide graph. Only lint needs the first declaration for each edge.
type cycleKey struct{ relation, scope string }
type cycleChecks map[cycleKey]*diagnosticGraph
type diagnosticGraph struct {
	out, in   map[string][]string
	locations map[[2]string]*Link
}

func (c cycleChecks) add(key cycleKey, source, target string, link *Link) {
	g := c[key]
	if g == nil {
		g = &diagnosticGraph{out: make(map[string][]string), in: make(map[string][]string)}
		c[key] = g
	}
	if link != nil {
		if g.locations == nil {
			g.locations = make(map[[2]string]*Link)
		}
		edge := [2]string{source, target}
		if g.locations[edge] != nil {
			return
		}
		g.locations[edge] = link
	}
	g.out[source] = append(g.out[source], target)
	g.in[target] = append(g.in[target], source)
}

func (c cycleChecks) visit(ctx context.Context, visit func(cycleKey, *diagnosticGraph, []string) error) error {
	keys := slices.SortedFunc(maps.Keys(c), func(a, b cycleKey) int {
		return cmp.Or(cmp.Compare(a.relation, b.relation), cmp.Compare(a.scope, b.scope))
	})
	identity := func(path string) string { return path }
	for _, key := range keys {
		// Kosaraju's algorithm: finish the forward pass before visiting
		// reverse edges. Each reverse DFS tree is a strongly connected component.
		g := c[key]
		var order []string
		_, err := depthFirst(ctx, slices.Sorted(maps.Keys(g.out)), g.out, identity, func(paths []string) error {
			order = append(order, paths...)
			return nil
		})
		if err != nil {
			return err
		}
		slices.Reverse(order)
		_, err = depthFirst(ctx, order, g.in, identity, func(component []string) error {
			if len(component) > 1 || slices.Contains(g.out[component[0]], component[0]) {
				return visit(key, g, component)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// With no finish callback, return the first back edge as a closed path.
// Otherwise emit each DFS tree in postorder, reusing its slice.
// An empty target skips an edge.
func depthFirst[E any](ctx context.Context, roots []string, edges map[string][]E, target func(E) string, finish func([]string) error) ([]string, error) {
	position := make(map[string]int, len(roots)) // Stack index while active, -1 when finished.
	var stack, tree []string
	var next []int
	for _, root := range roots {
		if _, seen := position[root]; seen {
			continue
		}
		stack, next = append(stack, root), append(next, 0)
		position[root] = 0
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			i := len(stack) - 1
			path := stack[i]
			out := edges[path]
			if next[i] == len(out) {
				if finish != nil {
					tree = append(tree, path)
				}
				position[path] = -1
				stack, next = stack[:i], next[:i]
				continue
			}
			child := target(out[next[i]])
			next[i]++
			if child == "" {
				continue
			}
			if at, seen := position[child]; !seen {
				position[child] = len(stack)
				stack, next = append(stack, child), append(next, 0)
			} else if at >= 0 && finish == nil {
				return append(slices.Clone(stack[at:]), child), nil
			}
		}
		if finish != nil {
			if err := finish(tree); err != nil {
				return nil, err
			}
			tree = tree[:0]
		}
	}
	return []string{}, nil
}

func (g *diagnosticGraph) cyclePath(ctx context.Context, component []string) ([]string, error) {
	// A breadth-first walk finds a shortest cycle through the smallest path.
	start := slices.Min(component)
	previous := make(map[string]string, len(component))
	for _, path := range component {
		previous[path] = ""
	}
	queue := []string{start}
	for i := 0; i < len(queue); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := queue[i]
		for _, next := range g.out[path] {
			if next == start {
				cycle := []string{start}
				for node := path; node != start; node = previous[node] {
					cycle = append(cycle, node)
				}
				cycle = append(cycle, start)
				slices.Reverse(cycle)
				return cycle, nil
			}
			if prev, member := previous[next]; member && prev == "" {
				previous[next] = path
				queue = append(queue, next)
			}
		}
	}
	return nil, fmt.Errorf("cyclic component has no path through %q", start)
}
