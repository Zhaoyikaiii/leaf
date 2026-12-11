package dbsql

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
)

//go:generate sqlc generate -f ../../sqlc.yaml

//go:embed sql/migrations/001_base.sql
var baseSQL string

//go:embed sql/search.sql
var searchSQL string

// CacheVersion identifies the baseline format and the corresponding file name.
const CacheVersion = 2

func Initialize(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const appID = 0x4c454146
	var id int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if id == appID {
		var version int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version != CacheVersion {
			return fmt.Errorf("incompatible index cache version %d, expected %d", version, CacheVersion)
		}
	} else {
		var occupied bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&occupied); err != nil {
			return err
		}
		if occupied {
			return fmt.Errorf("incompatible index cache: clear the derived SQLite database and rebuild")
		}
		if _, err := tx.ExecContext(ctx, baseSQL+searchSQL); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id=%d", appID)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", CacheVersion)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
