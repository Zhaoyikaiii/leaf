package dbsql

import (
	"context"
)

func (q *Queries) RequirePath(ctx context.Context, path string) (string, error) {
	return scalar[string](q.db.QueryRowContext(ctx, "SELECT path FROM notes WHERE path = ?", path))
}

func (q *Queries) ReadNote(ctx context.Context, path string) (Note, error) {
	var n Note
	err := q.db.QueryRowContext(ctx, `
SELECT path, title, entity, aliases, tags, properties, content, content_hash, headings FROM notes WHERE path = ?`,
		path).Scan(&n.Path, &n.Title, &n.Entity, &n.Aliases, &n.Tags, &n.Properties, &n.Content, &n.ContentHash, &n.Headings)
	return n, err
}

type ReadLinksRow struct {
	InsertLinkParams
	Target, Status, FragmentStatus string
	TargetLine                     int64
}

func (q *Queries) ReadLinks(ctx context.Context, origin string) ([]ReadLinksRow, error) {
	return many(ctx, q, `
SELECT origin, source, ordinal, raw_source, snippet, is_hierarchy, kind, label, raw, fragment, target, status,
       fragment_status, target_line, relation, hierarchy, tree_scope
FROM links WHERE origin = ? ORDER BY ordinal`, func(l *ReadLinksRow) []any {
		return []any{&l.Origin, &l.Source, &l.Ordinal, &l.RawSource, &l.Snippet, &l.IsHierarchy, &l.Kind, &l.Label,
			&l.Raw, &l.Fragment, &l.Target, &l.Status, &l.FragmentStatus, &l.TargetLine,
			&l.Relation, &l.Hierarchy, &l.TreeScope}
	}, origin)
}

// Rank narrow rows before reading bodies. The outer order preserves ties
// even when SQLite changes its join plan. A separate scoped statement lets
// SQLite use the path index without an OR for unrestricted searches.
const fullText = `
    SELECT n.rowid AS id, instr(lower(n.title), lower(?3)) = 0 AS miss, f.rank AS score, n.path
    FROM note_search f JOIN notes n ON n.rowid = f.rowid
    WHERE f.note_search MATCH ?1`

// When SQLite doesn't case-fold any letter in the query (e.g. Chinese
// or numbers), skip lower() on every full note body.
const substring = `
WITH hits AS MATERIALIZED (
    SELECT n.rowid AS id, instr(lower(n.title), lower(?2)) = 0 AS miss, 0 AS score, n.path
    FROM notes n
    WHERE (instr(lower(n.title), lower(?2)) > 0 OR instr(lower(n.path), lower(?2)) > 0
           OR CASE WHEN lower(?2) = upper(?2) THEN instr(n.content, ?2)
                   ELSE instr(lower(n.content), lower(?2)) END > 0)`

const hitOrder = " ORDER BY miss, score, n.path LIMIT "
const hitContent = `
)
SELECT h.path, n.title, n.content FROM hits h JOIN notes n ON n.rowid = h.id
ORDER BY h.miss, h.score, h.path`

// Nearby paths usually have nearby rowids. Bounds skip irrelevant FTS
// segments, while the membership check also handles sparse or edited scopes.
const SearchScopedFtsPaths = `
WITH allowed(id) AS MATERIALIZED (SELECT rowid FROM notes WHERE path IN (SELECT value FROM json_each(?4))),
hits AS MATERIALIZED (` + fullText + `
    AND f.rowid BETWEEN (SELECT min(id) FROM allowed) AND (SELECT max(id) FROM allowed)
    AND n.rowid IN (SELECT id FROM allowed)` + hitOrder + "?2" + hitContent

// BM25 computes corpus statistics even for a single match. Probe at most
// two rowids first. LIMIT 0 skips the ranked scan for zero or one match.
const SearchFtsPaths = `
WITH sample AS MATERIALIZED (
    SELECT rowid AS id FROM note_search WHERE note_search MATCH ?1 LIMIT 2
), ranked AS (` + fullText + hitOrder + `
    CASE WHEN (SELECT count(*) FROM sample) = 2 THEN ?2 ELSE 0 END
), hits AS MATERIALIZED (
    SELECT n.rowid AS id, 0 AS miss, 0 AS score, n.path
    FROM sample s JOIN notes n ON n.rowid = s.id
    WHERE (SELECT count(*) FROM sample) = 1
    UNION ALL
    SELECT * FROM ranked
    ORDER BY miss, score, path LIMIT ?2` + hitContent

const SearchSubstringPaths = substring + hitOrder + "?1" + hitContent
const SearchScopedSubstringPaths = substring + " AND n.path IN (SELECT value FROM json_each(?3))" + hitOrder + "?1" + hitContent

// Keep both directions ordered by declaration. The caller applies the same
// predicate as graph traversal before keeping five snippets per direction.
const EdgeSnippets = `
SELECT l.source,l.target,l.relation,l.hierarchy,l.tree_scope,l.is_hierarchy,l.snippet,l.origin
FROM json_each(?) p CROSS JOIN links l
WHERE l.source = json_extract(p.value,'$[0]') AND l.target = json_extract(p.value,'$[1]')
  AND l.snippet <> ''
ORDER BY l.origin,l.ordinal`

const DiagnosticLinks = `
WITH replaced(path) AS (
    SELECT DISTINCT target FROM links
    WHERE relation = ?1 AND kind = 'property'
      AND status = 'resolved' AND source <> '' AND target <> '' AND source <> target
),
findings AS (
    SELECT l.origin, l.ordinal, l.source, l.raw_source, l.raw, l.target, l.relation, l.kind,
           l.status, l.fragment, l.fragment_status,
           l.status = 'resolved' AND (l.kind <> 'property' OR l.relation <> ?1) AND l.source <> ''
               AND replacement.path IS NOT NULL AND source_replaced.path IS NULL AS stale
    FROM links l
    LEFT JOIN replaced replacement ON replacement.path = l.target
    LEFT JOIN replaced source_replaced ON source_replaced.path = l.source
)
SELECT * FROM findings
WHERE status IN ('missing', 'ambiguous', 'outside', 'invalid')
   OR fragment_status IN ('missing', 'ambiguous') OR stale = 1
ORDER BY origin, ordinal`
