package dbsql

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
)

//go:embed sql/migrations/001_base.sql
var baseSQL string

const CacheVersion = 6

func Initialize(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const appID = 0x4c454146
	var id, version int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if id == appID {
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version != CacheVersion {
			return fmt.Errorf("incompatible index cache version %d, expected %d", version, CacheVersion)
		}
		return tx.Commit()
	}
	var occupied bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&occupied); err != nil {
		return err
	}
	if occupied {
		return fmt.Errorf("incompatible index cache: clear the derived SQLite database and rebuild")
	}
	for _, stmt := range []string{baseSQL, fmt.Sprintf("PRAGMA application_id=%d", appID), fmt.Sprintf("PRAGMA user_version=%d", CacheVersion)} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type DBTX interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type Queries struct {
	db     DBTX
	writes map[string]*sql.Stmt
}

func New(db DBTX) *Queries  { return &Queries{db: db} }
func (q *Queries) DB() DBTX { return q.db }
func (q *Queries) Exec(ctx context.Context, query string, args ...any) error {
	tx, ok := q.db.(*sql.Tx)
	if !ok {
		_, err := q.db.ExecContext(ctx, query, args...)
		return err
	}
	stmt := q.writes[query]
	if stmt == nil {
		var err error
		if stmt, err = tx.PrepareContext(ctx, query); err != nil {
			return err
		}
		if q.writes == nil {
			q.writes = make(map[string]*sql.Stmt)
		}
		q.writes[query] = stmt
	}
	_, err := stmt.ExecContext(ctx, args...)
	return err
}
func PathList(allowed map[string]bool) (string, error) {
	paths := make([]string, 0, len(allowed))
	for p, ok := range allowed {
		if ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	raw, err := json.Marshal(paths)
	return string(raw), err
}

type BoundVaultRow struct {
	Root, SchemaHash, FolderHierarchies, SupersessionRelation, PropertySchema string
	GraphRevision                                                             int64
}

func (q *Queries) BoundVault(ctx context.Context) (v BoundVaultRow, err error) {
	err = q.db.QueryRowContext(ctx, `SELECT root, schema_hash, folder_hierarchies, supersession_relation, property_schema, graph_revision FROM vaults WHERE id = 1`).
		Scan(&v.Root, &v.SchemaHash, &v.FolderHierarchies, &v.SupersessionRelation, &v.PropertySchema, &v.GraphRevision)
	return
}
func (q *Queries) GraphRevision(ctx context.Context) (rev int64, err error) {
	err = q.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT graph_revision FROM vaults WHERE id = 1), 0)").Scan(&rev)
	return
}
func (q *Queries) RequirePath(ctx context.Context, path string) (out string, err error) {
	err = q.db.QueryRowContext(ctx, "SELECT path FROM notes WHERE path = ?", path).Scan(&out)
	return
}

type Note struct {
	Path, Title, Content, ContentHash, Headings, Entity, Aliases, Tags, Properties string
}
type MissingVectorsRow struct{ ContentHash, Body string }

const (
	resolvedEdges = `SELECT l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy, MAX(l.kind = 'property')
FROM links AS l JOIN notes AS src ON src.path = l.source JOIN notes AS dst ON dst.path = l.target
WHERE (l.source <> l.target OR l.is_hierarchy = 1 OR l.kind = 'property')`
	edgeOrder      = ` GROUP BY l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy ORDER BY l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy`
	GraphEdges     = resolvedEdges + edgeOrder
	GraphEdgesFrom = resolvedEdges + " AND l.source IN (SELECT value FROM json_each(?))" + edgeOrder
	AllEvidence    = `SELECT l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy, l.snippet, l.origin
FROM links l JOIN notes src ON src.path = l.source JOIN notes dst ON dst.path = l.target
WHERE l.snippet <> '' ORDER BY l.origin, l.ordinal`
	EvidenceFrom = `SELECT l.source, l.target, l.relation, l.hierarchy, l.tree_scope, l.is_hierarchy, l.snippet, l.origin
FROM links l JOIN notes src ON src.path = l.source JOIN notes dst ON dst.path = l.target
WHERE l.snippet <> '' AND l.origin IN (SELECT value FROM json_each(?)) ORDER BY l.origin, l.ordinal`
	DiagnosticLinks = `WITH replaced(path) AS (
    SELECT DISTINCT target FROM links WHERE relation = ?1 AND kind = 'property' AND status = 'resolved' AND source <> '' AND target <> '' AND source <> target
), findings AS (
    SELECT l.origin, l.ordinal, l.source, l.raw_source, l.raw, l.target, l.relation, l.kind, l.status, l.fragment, l.fragment_status,
           l.status = 'resolved' AND (l.kind <> 'property' OR l.relation <> ?1) AND l.source <> '' AND replacement.path IS NOT NULL AND source_replaced.path IS NULL AS stale
    FROM links l LEFT JOIN replaced replacement ON replacement.path = l.target LEFT JOIN replaced source_replaced ON source_replaced.path = l.source
)
SELECT * FROM findings WHERE status IN ('missing', 'ambiguous', 'outside', 'invalid') OR fragment_status IN ('missing', 'ambiguous') OR stale = 1 ORDER BY origin, ordinal`
	ChunkPreviews = `SELECT n.title, substr(c.content, 1, 176) FROM json_each(?) r CROSS JOIN chunks c CROSS JOIN notes n WHERE c.path=json_extract(r.value,'$[0]') AND c.ordinal=json_extract(r.value,'$[1]') AND n.path=c.path ORDER BY r.key`
	LiveVectors   = `SELECT c.path, c.ordinal, v.vector FROM chunks c CROSS JOIN semantic_vectors v WHERE v.model_key = ? AND v.content_hash = c.content_hash ORDER BY c.path, c.ordinal`
)
