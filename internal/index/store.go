// Package index builds a derived SQLite index of a local Markdown directory.
package index

import (
	"context"
	"database/sql"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"fmt"
	"leaf.local/app/ent"

	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

type Store struct {
	db     *sql.DB
	syncMu sync.Mutex
	client *ent.Client
}

const searchSchema = `
CREATE VIRTUAL TABLE IF NOT EXISTS note_search USING fts5(path,title,content,content='notes',content_rowid='rowid',tokenize='trigram');
CREATE TRIGGER IF NOT EXISTS search_insert AFTER INSERT ON notes BEGIN
	INSERT INTO note_search(rowid,path,title,content) VALUES(new.rowid,new.path,new.title,new.content);
END;
CREATE TRIGGER IF NOT EXISTS search_delete AFTER DELETE ON notes BEGIN
	INSERT INTO note_search(note_search,rowid,path,title,content) VALUES('delete',old.rowid,old.path,old.title,old.content);
END;
CREATE TRIGGER IF NOT EXISTS search_update AFTER UPDATE ON notes BEGIN
	INSERT INTO note_search(note_search,rowid,path,title,content) VALUES('delete',old.rowid,old.path,old.title,old.content);
	INSERT INTO note_search(rowid,path,title,content) VALUES(new.rowid,new.path,new.title,new.content);
END;`

func Open(dbPath string) (*Store, error) {
	dsn := dbPath
	if dbPath != ":memory:" {
		abs, err := filepath.Abs(dbPath)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
			return nil, err
		}
		filePath := filepath.ToSlash(abs)
		if runtime.GOOS == "windows" && !strings.HasPrefix(filePath, "/") {
			filePath = "/" + filePath
		}
		u := url.URL{Scheme: "file", Path: filePath}
		dsn = u.String()
	}
	// Serialize writers before their first snapshot, including a concurrently running vector indexer.
	dsn += "?_txlock=immediate&_pragma=foreign_keys(1)&_pragma=busy_timeout(8000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if dbPath == ":memory:" {
		db.SetMaxOpenConns(1)
	}
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	if _, err = db.Exec("PRAGMA journal_mode=WAL"); err == nil {
		err = client.Schema.Create(context.Background())
	}
	if err == nil {
		_, err = db.Exec(searchSchema)
	}
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("open Markdown index: %w", err)
	}
	return &Store{db: db, client: client}, nil
}
func (s *Store) Close() error { return s.client.Close() }

func (s *Store) Search(ctx context.Context, q string, limit int) ([]Hit, error) {
	found := []Hit{}
	q = strings.TrimSpace(q)
	if q == "" || limit <= 0 {
		return found, nil
	}
	base := "SELECT n.path,n.title,n.content FROM notes n "
	var args []any
	if utf8.RuneCountInString(q) >= 3 && !strings.ContainsRune(q, '\x00') {
		base += "JOIN note_search f ON f.rowid=n.rowid WHERE note_search MATCH ? ORDER BY instr(lower(n.title),lower(?))=0,rank,n.path LIMIT ?"
		args = []any{"\"" + strings.ReplaceAll(q, "\"", "\"\"") + "\"", q, limit}
	} else {
		base += "WHERE instr(lower(n.title),lower(?))>0 OR instr(lower(n.path),lower(?))>0 OR instr(lower(n.content),lower(?))>0 ORDER BY instr(lower(n.title),lower(?))=0,n.path LIMIT ?"
		args = []any{q, q, q, q, limit}
	}
	rows, err := s.db.QueryContext(ctx, base, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h Hit
		var content string
		if err = rows.Scan(&h.Path, &h.Title, &content); err != nil {
			return nil, err
		}
		body := []rune(content[bodyOffset([]byte(content)):])
		folded := strings.ToLower(string(body))
		at := strings.Index(folded, strings.ToLower(q))
		start := 0
		if at > 0 {
			start = max(0, utf8.RuneCountInString(folded[:at])-45)
		}
		h.Snippet = strings.Join(strings.Fields(string(body[start:min(len(body), start+135)])), " ")
		found = append(found, h)
	}
	return found, rows.Err()
}
