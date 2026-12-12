-- name: GraphNodes :many
SELECT CAST(n.rowid AS INTEGER) AS node_id, n.path, n.title, n.entity
FROM notes AS n;

-- name: GraphNode :one
SELECT CAST(n.rowid AS INTEGER) AS node_id, n.path, n.title, n.entity
FROM notes AS n WHERE n.path = ?;

-- name: GraphEdges :many
SELECT CAST(src.rowid AS INTEGER) AS source_id,
       CAST(dst.rowid AS INTEGER) AS target_id, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy,
       CAST(MAX(l.kind = 'property') AS INTEGER) AS is_property
FROM links AS l
JOIN notes AS src ON src.path = l.source
JOIN notes AS dst ON dst.path = l.target
WHERE l.source <> l.target OR l.is_hierarchy = 1 OR l.kind = 'property'
GROUP BY l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy
ORDER BY l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy;

-- name: GraphEdgesFrom :many
SELECT CAST(dst.rowid AS INTEGER) AS target_id, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy,
       CAST(MAX(l.kind = 'property') AS INTEGER) AS is_property
FROM links AS l JOIN notes AS dst ON dst.path = l.target
WHERE l.source = ? AND (l.source <> l.target OR l.is_hierarchy = 1 OR l.kind = 'property')
GROUP BY l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy
ORDER BY l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy;
