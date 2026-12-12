package index

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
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
	dir, err := os.OpenRoot(root)
	if err != nil {
		return Diagnosis{}, err
	}
	defer dir.Close()
	rules, _, err := loadSchema(dir)
	if err != nil {
		return Diagnosis{}, err
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Diagnosis{}, err
	}
	defer tx.Rollback()
	trees := make(map[string]*diagnosticGraph)
	relations := make(map[string]*diagnosticGraph)
	for name, rule := range rules.relations {
		if rule.Acyclic {
			relations[name] = newDiagnosticGraph()
		}
	}
	var supersessionRelation string
	err = s.readGraphSnapshot(ctx, tx, func(g *adjacency, revision int64) error {
		report.GraphRevision = revision
		supersessionRelation = g.supersessionRelation
		for _, path := range slices.Sorted(maps.Keys(g.paths)) {
			if err := ctx.Err(); err != nil {
				return err
			}
			id := g.paths[path]
			connected := slices.ContainsFunc(g.in[id], func(source int64) bool { return source != id })
			for _, e := range g.out[id] {
				connected = connected || e.target != id
				kind := e.kind.Value()
				target := g.nodes[e.target].Path
				if relation := relations[kind.relation]; relation != nil && (kind.isProperty || kind.hierarchy != "") {
					relation.addEdge(path, target)
				}
				if kind.isHierarchy {
					tree := trees[kind.scope]
					if tree == nil {
						tree = newDiagnosticGraph()
						trees[kind.scope] = tree
					}
					tree.addEdge(path, target)
				}
			}
			if !connected {
				report.IsolatedNotes.add(g.nodes[id], req.Limit)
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
	for _, scope := range slices.Sorted(maps.Keys(trees)) {
		err := trees[scope].visitCyclicComponents(ctx, func(component []string) error {
			var paths []string
			if len(report.HierarchyCycles.Items) < req.Limit {
				paths = slices.Clone(component)
				slices.Sort(paths)
			}
			report.HierarchyCycles.add(HierarchyCycle{TreeScope: scope, Paths: paths}, req.Limit)
			return nil
		})
		if err != nil {
			return Diagnosis{}, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(relations)) {
		relation := relations[name]
		err := relation.visitCyclicComponents(ctx, func(component []string) error {
			var paths []string
			if len(report.RelationCycles.Items) < req.Limit {
				var err error
				paths, err = relation.cyclePath(ctx, component)
				if err != nil {
					return err
				}
			}
			report.RelationCycles.add(RelationCycle{Relation: name, Paths: paths}, req.Limit)
			return nil
		})
		if err != nil {
			return Diagnosis{}, err
		}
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
		var stale bool
		if err := rows.Scan(&issue.Origin, &issue.Ordinal, &issue.Source, &issue.RawSource, &issue.Raw, &issue.Target,
			&issue.Relation, &issue.Status, &issue.Fragment, &issue.FragmentStatus, &stale); err != nil {
			return err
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

type diagnosticGraph struct {
	out map[string][]string
	in  map[string][]string
}

func (g *diagnosticGraph) addEdge(source, target string) {
	g.out[source] = append(g.out[source], target)
	g.in[target] = append(g.in[target], source)
}

func (g *diagnosticGraph) visitCyclicComponents(ctx context.Context, visit func([]string) error) error {
	// Traverse the reversed edges in decreasing finish order to separate
	// strongly connected components. The component buffer is reused.
	type frame struct {
		path string
		next int
	}
	var stack []frame
	var finished []string
	visited := make(map[string]bool)
	for _, path := range slices.Sorted(maps.Keys(g.out)) {
		if visited[path] {
			continue
		}
		visited[path] = true
		stack = append(stack, frame{path: path})
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			top := &stack[len(stack)-1]
			neighbors := g.out[top.path]
			if top.next == len(neighbors) {
				finished = append(finished, top.path)
				stack = stack[:len(stack)-1]
				continue
			}
			next := neighbors[top.next]
			top.next++
			if !visited[next] {
				visited[next] = true
				stack = append(stack, frame{path: next})
			}
		}
	}
	clear(visited)
	var pending, component []string
	for _, path := range slices.Backward(finished) {
		if visited[path] {
			continue
		}
		visited[path] = true
		component = component[:0]
		pending = append(pending, path)
		for len(pending) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			node := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			component = append(component, node)
			for _, next := range g.in[node] {
				if !visited[next] {
					visited[next] = true
					pending = append(pending, next)
				}
			}
		}
		if len(component) > 1 || slices.Contains(g.out[path], path) {
			if err := visit(component); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *diagnosticGraph) cyclePath(ctx context.Context, component []string) ([]string, error) {
	// A breadth-first walk finds a shortest cycle through the smallest path.
	start := slices.Min(component)
	members := make(map[string]bool, len(component))
	for _, path := range component {
		members[path] = true
	}
	previous := map[string]string{start: ""}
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
			if _, seen := previous[next]; members[next] && !seen {
				previous[next] = path
				queue = append(queue, next)
			}
		}
	}
	return nil, fmt.Errorf("cyclic component has no path through %q", start)
}
