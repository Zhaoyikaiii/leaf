-- name: ReadNote :one
SELECT path, title, node_type, tags, content, content_hash, headings FROM notes WHERE path = ?;

-- name: ReadLinks :many
SELECT origin, source, raw_source, snippet, is_hierarchy, kind, label, raw, fragment, target, status, fragment_status, target_line,
       relation, hierarchy, tree_scope
FROM links WHERE origin = ? ORDER BY ordinal;

-- name: SearchFtsPaths :many
WITH search(term, paths) AS (SELECT lower(CAST(sqlc.arg(needle) AS TEXT)), CAST(sqlc.narg(allowed) AS TEXT))
SELECT n.path FROM notes n JOIN note_search f ON f.rowid = n.rowid CROSS JOIN search
WHERE (search.paths IS NULL OR n.path IN (SELECT value FROM json_each((SELECT paths FROM search)))) AND f.note_search MATCH CAST(sqlc.arg(phrase) AS TEXT)
ORDER BY instr(lower(n.title), search.term) = 0, f.rank, n.path
LIMIT sqlc.arg(max_hits);

-- name: SearchSubstringPaths :many
WITH search(term, paths) AS (SELECT lower(CAST(sqlc.arg(needle) AS TEXT)), CAST(sqlc.narg(allowed) AS TEXT))
SELECT n.path FROM notes n CROSS JOIN search
WHERE (search.paths IS NULL OR n.path IN (SELECT value FROM json_each((SELECT paths FROM search)))) AND (instr(lower(n.title), search.term) > 0 OR instr(lower(n.path), search.term) > 0
   OR instr(lower(n.content), search.term) > 0)
ORDER BY instr(lower(n.title), search.term) = 0, n.path
LIMIT sqlc.arg(max_hits);

-- name: SearchResultContent :one
SELECT title, content FROM notes WHERE path = ?;

-- name: RequirePath :one
SELECT path FROM notes WHERE path = ?;

-- name: BatchEdgeSnippets :many
WITH requested(pairs) AS (SELECT CAST(sqlc.arg(pairs) AS TEXT)),
edge_filter(spec) AS (SELECT CAST(sqlc.narg(edge_filter) AS TEXT)),
pairs(source, target) AS (
    SELECT json_extract(value, '$.s'), json_extract(value, '$.t')
    FROM json_each((SELECT pairs FROM requested))
),
ranked AS (
    SELECT l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.snippet, l.origin,
           ROW_NUMBER() OVER (PARTITION BY l.source, l.target ORDER BY l.origin, l.ordinal) AS rn
    FROM pairs p CROSS JOIN links l ON l.source = p.source AND l.target = p.target
    CROSS JOIN edge_filter f
    WHERE l.snippet <> ''
      AND (f.spec IS NULL OR (
          l.is_hierarchy = COALESCE(json_extract(f.spec, '$.is_hierarchy'), l.is_hierarchy)
          AND (COALESCE(json_array_length(f.spec, '$.include_relations'), 0) = 0
               OR l.relation IN (SELECT value FROM json_each((SELECT spec FROM edge_filter), '$.include_relations')))
          AND l.relation NOT IN (SELECT value FROM json_each((SELECT spec FROM edge_filter), '$.exclude_relations'))
          AND (COALESCE(json_array_length(f.spec, '$.include_hierarchies'), 0) = 0
               OR l.hierarchy IN (SELECT value FROM json_each((SELECT spec FROM edge_filter), '$.include_hierarchies')))
          AND l.hierarchy NOT IN (SELECT value FROM json_each((SELECT spec FROM edge_filter), '$.exclude_hierarchies'))
      ))
)
SELECT source, target, relation, hierarchy, tree_scope, snippet, origin
FROM ranked WHERE rn <= 5
ORDER BY source, target, rn;

-- name: PathsWithTags :many
WITH requested(tags) AS (SELECT CAST(sqlc.arg(tags) AS TEXT))
SELECT n.path FROM notes n CROSS JOIN requested
WHERE NOT EXISTS (
    SELECT 1 FROM json_each(requested.tags) t
    WHERE t.value NOT IN (SELECT value FROM json_each(n.tags))
);
