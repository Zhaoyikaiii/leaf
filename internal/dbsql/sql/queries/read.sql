-- name: ReadNote :one
SELECT path, title, entity, tags, properties, content, content_hash, headings FROM notes WHERE path = ?;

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

-- name: DiagnosticLinks :many
WITH replaced(path) AS (
    SELECT DISTINCT target FROM links
    WHERE relation = CAST(sqlc.arg(supersession_relation) AS TEXT) AND kind = 'property'
      AND status = 'resolved' AND source <> '' AND target <> '' AND source <> target
),
findings AS (
    SELECT l.origin, l.ordinal, l.source, l.raw_source, l.raw, l.target, l.relation,
           l.status, l.fragment, l.fragment_status,
           CAST(l.status = 'resolved' AND (l.kind <> 'property' OR l.relation <> CAST(sqlc.arg(supersession_relation) AS TEXT)) AND l.source <> ''
                AND replacement.path IS NOT NULL AND source_replaced.path IS NULL AS INTEGER) AS stale
    FROM links l
    LEFT JOIN replaced replacement ON replacement.path = l.target
    LEFT JOIN replaced source_replaced ON source_replaced.path = l.source
)
SELECT origin, ordinal, source, raw_source, raw, target, relation, status, fragment, fragment_status, stale
FROM findings
WHERE status IN ('missing', 'ambiguous', 'outside', 'invalid')
   OR fragment_status IN ('missing', 'ambiguous') OR stale = 1
ORDER BY origin, ordinal;

-- name: PropertySchema :one
SELECT property_schema FROM vaults WHERE id = 1;

-- name: PathsWithProperties :many
-- Each predicate requires a matching key. A missing value also fails ne.
WITH requested(filters) AS (SELECT CAST(sqlc.arg(filters) AS TEXT)), predicates AS (
    SELECT json_extract(value, '$.key') AS name, json_extract(value, '$.op') AS op,
           json_extract(value, '$.value') AS operand
    FROM json_each((SELECT filters FROM requested))
)
SELECT n.path FROM notes n
WHERE n.properties <> '{}' AND NOT EXISTS (
    SELECT 1 FROM predicates f
    WHERE NOT EXISTS (
        SELECT 1 FROM json_each(n.properties) p
        WHERE p.key = f.name AND CASE f.op
            WHEN 'eq' THEN p.value = f.operand
            WHEN 'ne' THEN p.value <> f.operand
            WHEN 'gt' THEN p.value > f.operand
            WHEN 'gte' THEN p.value >= f.operand
            WHEN 'lt' THEN p.value < f.operand
            WHEN 'lte' THEN p.value <= f.operand
        END
    )
);
