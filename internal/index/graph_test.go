package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const parentSchema = "relations:\n  - name: parent\n    is_hierarchy: true\n"

func TestSubgraphCyclesAndScopedRelations(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, parentSchema)
	write(t, root, "A.md", "---\nparent: '[[B]]'\ntree_scope: work\n---\n# A\n\n[[B]] [[B]] [[A]]")
	write(t, root, "B.md", "# B\n\n[[A]] [[D]]")
	write(t, root, "C.md", "# C\n\n[[A]]")
	write(t, root, "D.md", "# D\n\n[[C]]")
	write(t, root, "E.md", "# E")
	syncNow(t, s, root)
	ctx := context.Background()
	for _, tc := range []struct {
		hops, limit int
		paths       []string
		edgeCount   int
	}{
		{0, 10, []string{"A.md"}, 0},
		{6, 2, []string{"A.md", "B.md"}, 3},
		{1, 10, []string{"A.md", "B.md", "C.md"}, 4},
		{2, 10, []string{"A.md", "B.md", "C.md", "D.md"}, 6},
	} {
		g, err := s.Subgraph(ctx, "A.md", tc.hops, tc.limit)
		if err != nil || len(g.Edges) != tc.edgeCount {
			t.Fatalf("hops=%d limit=%d: %#v %v", tc.hops, tc.limit, g, err)
		}
		var paths []string
		for _, n := range g.Nodes {
			paths = append(paths, n.Path)
		}
		if !slices.Equal(paths, tc.paths) {
			t.Fatalf("paths=%v want %v", paths, tc.paths)
		}
		if len(g.Edges) > 0 && !slices.Contains(g.Edges, Edge{Source: "A.md", Target: "B.md", Relation: "parent", TreeScope: "work", IsHierarchy: true}) {
			t.Fatalf("lost property relation: %v", g.Edges)
		}
	}
	page, err := s.Neighbors(ctx, "A.md", 0, 20, EdgeFilter{})
	if err != nil || !slices.Equal(page.Items, []Neighbor{{"B.md", "B", "both"}, {"C.md", "C", "in"}}) {
		t.Fatal(page, err)
	}
	if _, err := s.Subgraph(ctx, "missing.md", 1, 10); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing center: %v", err)
	}
}

func TestSupersededPathsSurviveRemovalOfOneReference(t *testing.T) {
	root, db := t.TempDir(), filepath.Join(t.TempDir(), "graph.db")
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	write(t, root, "Old.md", "# Old")
	for _, path := range []string{"One.md", "Two.md"} {
		write(t, root, path, "---\nsupersedes: '[[Old]]'\n---")
	}
	syncNow(t, s, root)
	if got := s.SupersededPaths(); len(got) != 0 {
		t.Fatalf("undeclared relation marked notes as superseded: %v", got)
	}
	write(t, root, schemaFilename, "relations:\n  - name: supersedes\nsupersession_relation: supersedes\n")
	syncNow(t, s, root)
	write(t, root, "One.md", "# One")
	if err := s.SyncPaths(t.Context(), root, []string{"One.md"}); err != nil {
		t.Fatal(err)
	}
	if got := s.SupersededPaths(); len(got) != 1 || !got["Old.md"] {
		t.Fatal(got)
	}
	reopened, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if got := reopened.SupersededPaths(); len(got) != 1 || !got["Old.md"] {
		t.Fatal(got)
	}
	if err := os.Remove(filepath.Join(root, "Two.md")); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncPaths(t.Context(), root, []string{"Two.md"}); err != nil {
		t.Fatal(err)
	}
	if got := s.SupersededPaths(); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestGraphPublishesCommittedChangesAndReloads(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "catalog.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	// Exercise the bulk load path, including several incoming references.
	for i := 0; i < 25; i++ {
		write(t, root, fmt.Sprintf("N%02d.md", i), "[[Hub]]")
	}
	write(t, root, "Hub.md", "# Hub")
	syncNow(t, s, root)
	assertHub := func(total int) {
		t.Helper()
		p, err := s.Neighbors(ctx, "Hub.md", 0, 200, EdgeFilter{})
		if err != nil || p.Total != total || len(p.Items) != total {
			t.Fatal(p, err)
		}
		for i := 1; i < len(p.Items); i++ {
			if p.Items[i-1].Path >= p.Items[i].Path {
				t.Fatal("inbound neighbors out of order", p.Items)
			}
		}
	}
	assertHub(25)
	if err := os.Remove(filepath.Join(root, "N03.md")); err != nil {
		t.Fatal(err)
	}
	write(t, root, "N04.md", "removed outbound edge")
	syncNow(t, s, root)
	assertHub(23)
	// Let all writes and graph preparation succeed. A deferred foreign-key
	// violation at COMMIT must still leave readers on the preceding graph.
	if _, err := s.db.Exec(`CREATE TABLE require_note(path TEXT REFERENCES notes(path) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER stop_sync AFTER DELETE ON notes BEGIN INSERT INTO require_note VALUES (old.path); END`); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "Hub.md")); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx, root); err == nil {
		t.Fatal("expected rollback")
	}
	assertHub(23)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	s = reopened
	// Open restores the committed graph without reading Markdown.
	assertHub(23)
	if _, err := s.db.Exec("DROP TRIGGER stop_sync"); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	if _, err := s.Neighbors(ctx, "Hub.md", 0, 10, EdgeFilter{}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	write(t, root, "sub/Hub.md", "# Hub")
	syncNow(t, s, root)
	p, err := s.Neighbors(ctx, "sub/Hub.md", 0, 10, EdgeFilter{})
	if err != nil || p.Total != 23 {
		t.Fatal(p, err)
	}
}

func TestSyncGraphAfterAnotherWriter(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cache.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	root := t.TempDir()
	write(t, root, "A.md", "# A\n\n[[B]]")
	syncNow(t, first, root)
	second, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	write(t, root, "B.md", "# B")
	syncNow(t, second, root)
	// Files already match the database when the first store scans again.
	syncNow(t, first, root)
	p, err := first.Neighbors(ctx, "A.md", 0, 10, EdgeFilter{})
	if err != nil || !slices.Equal(p.Items, []Neighbor{{"B.md", "B", "out"}}) {
		t.Fatal(p, err)
	}
}

func TestParentCycleScopeAndSelfReference(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, parentSchema)
	property := func(name, parent, scope string) {
		t.Helper()
		write(t, root, name+".md", fmt.Sprintf("---\nparent: '[[%s]]'\ntree_scope: %s\n---\n# %s", parent, scope, name))
	}
	property("A", "B", "work")
	property("B", "C", "work")
	property("C", "B", "work")
	property("Self", "Self", "private")
	property("X", "Y", "work")
	property("Y", "X", "private")
	syncNow(t, s, root)
	ctx := context.Background()
	for _, tc := range []struct {
		root, scope string
		want        []string
	}{
		{"", "work", []string{"B.md", "C.md", "B.md"}},
		{"C.md", "work", []string{"C.md", "B.md", "C.md"}},
		{"", "private", []string{"Self.md", "Self.md"}},
		{"X.md", "work", nil},
		{"A.md", "private", nil},
		{"", "", nil},
	} {
		got, err := s.ParentCycle(ctx, tc.root, tc.scope, EdgeFilter{})
		if err != nil || got == nil || !slices.Equal(got, tc.want) {
			t.Fatalf("%#v: got %v, err %v", tc, got, err)
		}
	}
	sub, err := s.Subgraph(ctx, "Self.md", 1, 25)
	if err != nil || len(sub.Edges) != 0 || len(sub.Nodes) != 1 {
		t.Fatal(sub, err)
	}
	p, err := s.Neighbors(ctx, "Self.md", 0, 10, EdgeFilter{})
	if err != nil || p.Total != 0 {
		t.Fatal(p, err)
	}
	if _, err := s.ParentCycle(ctx, "missing.md", "work", EdgeFilter{}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	write(t, root, "C.md", "[[B]]")
	syncNow(t, s, root)
	if got, err := s.ParentCycle(ctx, "", "work", EdgeFilter{}); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}
