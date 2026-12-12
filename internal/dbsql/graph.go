package dbsql

import "context"

type GraphNodesRow struct{ Path, Title, Entity, Tags, Properties string }

func (q *Queries) GraphNodes(ctx context.Context, paths string) ([]GraphNodesRow, error) {
	filter, args := pathFilter(paths)
	return many(ctx, q, "SELECT path, title, entity, tags, properties FROM notes"+filter+" ORDER BY path", func(n *GraphNodesRow) []any {
		return []any{&n.Path, &n.Title, &n.Entity, &n.Tags, &n.Properties}
	}, args...)
}

// Both bulk and incremental loads stream edges in the same order.
const resolvedEdges = `
SELECT l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy, MAX(l.kind = 'property')
FROM links AS l
JOIN notes AS src ON src.path = l.source
JOIN notes AS dst ON dst.path = l.target
WHERE (l.source <> l.target OR l.is_hierarchy = 1 OR l.kind = 'property')`

const edgeOrder = `
GROUP BY l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy
ORDER BY l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy`

const GraphEdges = resolvedEdges + edgeOrder
const GraphEdgesFrom = resolvedEdges + " AND l.source IN (SELECT value FROM json_each(?))" + edgeOrder
