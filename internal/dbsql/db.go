// Package dbsql owns Leaf's SQLite schema, statements, and row mappings.
package dbsql

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

type DBTX interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// A scan uses one Queries per transaction, confined to the writer goroutine.
type Queries struct {
	db     DBTX
	writes map[string]*sql.Stmt
}

func New(db DBTX) *Queries {
	return &Queries{db: db}
}

// Prepare repeated writes once per scan. Commit and Rollback both close
// all statements prepared on the transaction.
func (q *Queries) exec(ctx context.Context, query string, args ...any) error {
	tx, ok := q.db.(*sql.Tx)
	if !ok {
		_, err := q.db.ExecContext(ctx, query, args...)
		return err
	}
	stmt := q.writes[query]
	if stmt == nil {
		var err error
		stmt, err = tx.PrepareContext(ctx, query)
		if err != nil {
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

func scalar[T any](row *sql.Row) (T, error) {
	var value T
	err := row.Scan(&value)
	return value, err
}

// Reuse scan destinations for all rows. Each row consists of owned Go
// values, so copying it into the slice does not depend on driver buffers.
func many[T any](ctx context.Context, q *Queries, query string, fields func(*T) []any, args ...any) ([]T, error) {
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	var row T
	dest := fields(&row)
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// PathList is also the canonical scope key for the keyword cache.
func PathList(allowed map[string]bool) (string, error) {
	paths := make([]string, 0, len(allowed))
	for path, include := range allowed {
		if include {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	raw, err := json.Marshal(paths)
	return string(raw), err
}
