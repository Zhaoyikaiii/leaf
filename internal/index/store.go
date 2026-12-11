// Package index builds a derived SQLite index of a local Markdown directory.
package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"leaf.local/app/internal/dbsql"
	_ "modernc.org/sqlite"
)

type Store struct {
	db            *sql.DB // Single writer, shared with the semantic indexer.
	readDB        *sql.DB
	syncMu        sync.Mutex
	graph         *memoryGraph
	graphRevision int64 // Read and advanced under syncMu.
}

func Open(dbPath string) (*Store, error) {
	dsn := "file::memory:?cache=private"
	if dbPath != ":memory:" {
		abs, err := filepath.Abs(dbPath)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
			return nil, err
		}
		p := filepath.ToSlash(abs)
		if runtime.GOOS == "windows" && !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		u := url.URL{Scheme: "file", Path: p}
		dsn = u.String() + "?"
	}
	// DSN pragmas run on each newly opened connection. cache_size is per
	// connection, so keep a single warm reader and cap the parallel readers.
	dsn += "&_pragma=busy_timeout(8000)&_pragma=foreign_keys(1)&_pragma=cache_size(-4000)&_pragma=synchronous(NORMAL)"
	writer, err := sql.Open("sqlite", dsn+"&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	writer.SetMaxOpenConns(1)
	s := &Store{db: writer, readDB: writer}
	ctx := context.Background()
	if _, err = writer.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err == nil {
		err = dbsql.Initialize(ctx, writer)
	}
	if err == nil && dbPath != ":memory:" {
		s.readDB, err = sql.Open("sqlite", dsn+"&_pragma=query_only(1)")
		if err == nil {
			s.readDB.SetMaxOpenConns(min(4, runtime.NumCPU()))
			s.readDB.SetMaxIdleConns(1)
		}
	}
	if err == nil {
		var tx *sql.Tx
		tx, err = s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err == nil {
			s.graph, err = loadGraph(ctx, tx)
			if err == nil {
				s.graphRevision, err = dbsql.New(tx).GraphRevision(ctx)
			}
			if err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
		}
	}
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("open Markdown index: %w", err)
	}
	return s, nil
}

// Databases lends both pools to the local vector index. Store owns their lifetime.
func (s *Store) Databases() (reader, writer *sql.DB) {
	return s.readDB, s.db
}

func (s *Store) GraphRevision() int64 {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.graphRevision
}

func (s *Store) Close() error {
	if s.readDB != nil && s.readDB != s.db {
		return errors.Join(s.readDB.Close(), s.db.Close())
	}
	return s.db.Close()
}
