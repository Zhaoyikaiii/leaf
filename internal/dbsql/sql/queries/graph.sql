-- name: GraphNodes :many
SELECT CAST(n.rowid AS INTEGER) AS node_id, n.path, n.title, n.node_type
FROM notes AS n;

-- name: GraphNode :one
SELECT CAST(n.rowid AS INTEGER) AS node_id, n.path, n.title, n.node_type
FROM notes AS n WHERE n.path = ?;

-- name: GraphEdges :many
SELECT DISTINCT CAST(src.rowid AS INTEGER) AS source_id,
       CAST(dst.rowid AS INTEGER) AS target_id, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy
FROM links AS l
JOIN notes AS src ON src.path = l.source
JOIN notes AS dst ON dst.path = l.target
WHERE l.source <> l.target OR l.is_hierarchy = 1
ORDER BY l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy;

-- name: GraphEdgesFrom :many
SELECT DISTINCT CAST(dst.rowid AS INTEGER) AS target_id, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy
FROM links AS l JOIN notes AS dst ON dst.path = l.target
WHERE l.source = ? AND (l.source <> l.target OR l.is_hierarchy = 1)
ORDER BY l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy;
