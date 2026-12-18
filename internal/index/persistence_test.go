package index

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWALReadersShareCommittedSnapshotWithWriter(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "A.md", "# A")
	syncNow(t, s, root)
	reader, writer := s.Databases()
	if writer == reader || writer.Stats().MaxOpenConnections != 1 {
		t.Fatal("expected a dedicated single-connection writer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tx, err := writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE notes SET title='partial'"); err != nil {
		t.Fatal(err)
	}
	n, err := s.Note(ctx, "A.md")
	if err != nil || n.Title != "A" {
		t.Fatal(n, err)
	}
	if _, err = reader.ExecContext(ctx, "UPDATE notes SET title='wrong'"); err == nil {
		t.Fatal("reader accepted a write")
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	for _, db := range []*sql.DB{reader, writer} {
		var size, fk int
		if err = db.QueryRowContext(ctx, "PRAGMA cache_size").Scan(&size); err != nil || size != -4000 {
			t.Fatal(size, err)
		}
		if err = db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
			t.Fatal(fk, err)
		}
	}
}

func TestSyncPathsReconcilesOnlySelectedFiles(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "A.md", "# A\n[[B]]")
	write(t, root, "C.md", "# Old C")
	syncNow(t, s, root)
	write(t, root, "C.md", "# New C")
	write(t, root, "B.md", "# New B")
	ctx := context.Background()
	if err := s.SyncPaths(ctx, root, []string{"B.md", "B.md"}); err != nil {
		t.Fatal(err)
	}
	a, err := s.Note(ctx, "A.md")
	if err != nil || len(a.Links) != 1 || a.Links[0].Target != "B.md" {
		t.Fatal(a, err)
	}
	c, err := s.Note(ctx, "C.md")
	if err != nil || c.Title != "Old C" {
		t.Fatal(c, err)
	}
	if err := os.Remove(filepath.Join(root, "B.md")); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncPaths(ctx, root, []string{"B.md"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Note(ctx, "B.md"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	a, err = s.Note(ctx, "A.md")
	if err != nil || len(a.Links) != 1 || a.Links[0].Status != "missing" {
		t.Fatal(a, err)
	}
}

func TestIncrementalResolverTracksBodyAndHeadingEdits(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "A.md", "# A\n\n[[B#Area]]")
	write(t, root, "B.md", "# B\n\n## Area\n\ntext")
	write(t, root, "C.md", "# C\n\n## Area\n\ntext")
	syncNow(t, s, root)
	ctx := context.Background()
	change := func(path, content string) {
		t.Helper()
		write(t, root, path, content)
		if err := s.SyncPaths(ctx, root, []string{path}); err != nil {
			t.Fatal(err)
		}
	}
	link := func(path string, line int) {
		t.Helper()
		n, err := s.Note(ctx, "A.md")
		if err != nil || len(n.Links) != 1 || n.Links[0].Target != path || n.Links[0].TargetLine != line {
			t.Fatal(n, err)
		}
	}
	link("B.md", 3)
	change("A.md", "# A\n\n[[C#Area]]")
	link("C.md", 3)
	p, err := s.Neighbors(ctx, "B.md", 0, 10, EdgeFilter{})
	if err != nil || p.Total != 0 {
		t.Fatal(p, err)
	}
	// Same title and heading text, but an incoming fragment moved by one line.
	change("C.md", "# C\n\n\n## Area\n\ntext")
	link("C.md", 4)
}

func TestOccupiedDatabaseRequiresRebuild(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE notes(path TEXT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted incompatible cache")
	}
}

func TestRejectsPriorWuweiCacheFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, versionErr := s.db.Exec("PRAGMA user_version = 0")
	if err := errors.Join(versionErr, s.Close()); err != nil {
		t.Fatal(err)
	}
	older, err := Open(path)
	if err == nil {
		older.Close()
		t.Fatal("opened an index with a different cache format")
	}
	if !strings.Contains(err.Error(), "incompatible index cache version") {
		t.Fatal(err)
	}
}
