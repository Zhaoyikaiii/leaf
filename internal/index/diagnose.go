package index

import (
	"context"
	"database/sql"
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

func (s *Store) DiagnoseVault(ctx context.Context, req DiagnoseRequest) (Diagnosis, error) {
	if req.Limit == 0 {
		req.Limit = 100
	}
	if req.Limit < 1 || req.Limit > 1000 {
		return Diagnosis{}, invalid("limit must be between 1 and 1000")
	}
	report := Diagnosis{
		LinkIssues: Findings[LinkIssue]{Items: []LinkIssue{}}, StaleLinks: Findings[LinkIssue]{Items: []LinkIssue{}},
		HierarchyCycles: Findings[HierarchyCycle]{Items: []HierarchyCycle{}}, IsolatedNotes: Findings[Node]{Items: []Node{}},
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Diagnosis{}, err
	}
	defer tx.Rollback()
	trees := make(map[string]*diagnosticTree)
	err = s.readGraphSnapshot(ctx, tx, func(g *adjacency, revision int64) error {
		report.GraphRevision = revision
		for _, path := range slices.Sorted(maps.Keys(g.paths)) {
			if err := ctx.Err(); err != nil {
				return err
			}
			id := g.paths[path]
			connected := slices.ContainsFunc(g.in[id], func(source int64) bool { return source != id })
			for _, e := range g.out[id] {
				connected = connected || e.target != id
				kind := e.kind.Value()
				if kind.isHierarchy {
					tree := trees[kind.scope]
					if tree == nil {
						tree = &diagnosticTree{out: make(map[string][]string), in: make(map[string][]string)}
						trees[kind.scope] = tree
					}
					target := g.nodes[e.target].Path
					tree.out[path] = append(tree.out[path], target)
					tree.in[target] = append(tree.in[target], path)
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
	if err := report.readLinkIssues(ctx, tx, req.Limit); err != nil {
		return Diagnosis{}, err
	}
	if err := tx.Commit(); err != nil {
		return Diagnosis{}, err
	}
	for _, scope := range slices.Sorted(maps.Keys(trees)) {
		if err := trees[scope].cycles(ctx, scope, &report.HierarchyCycles, req.Limit); err != nil {
			return Diagnosis{}, err
		}
	}
	return report, ctx.Err()
}

func (r *Diagnosis) readLinkIssues(ctx context.Context, tx *sql.Tx, limit int) error {
	rows, err := tx.QueryContext(ctx, dbsql.DiagnosticLinks)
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

type diagnosticTree struct {
	out map[string][]string
	in  map[string][]string
}

func (tree *diagnosticTree) cycles(ctx context.Context, scope string, result *Findings[HierarchyCycle], limit int) error {
	// Walk the tree in finish order, then traverse the reversed edges in the
	// opposite order to separate strongly connected components.
	type frame struct {
		path string
		next int
	}
	var stack []frame
	var finished []string
	visited := make(map[string]bool)
	for _, path := range slices.Sorted(maps.Keys(tree.out)) {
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
			neighbors := tree.out[top.path]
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
			for _, next := range tree.in[node] {
				if !visited[next] {
					visited[next] = true
					pending = append(pending, next)
				}
			}
		}
		if len(component) > 1 || slices.Contains(tree.out[path], path) {
			var paths []string
			if len(result.Items) < limit {
				paths = slices.Clone(component)
				slices.Sort(paths)
			}
			result.add(HierarchyCycle{TreeScope: scope, Paths: paths}, limit)
		}
	}
	return nil
}
