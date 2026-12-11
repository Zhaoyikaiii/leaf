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

func write(t *testing.T, root, name, text string) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T) (*Store, string) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "index #.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, t.TempDir()
}
func syncNow(t *testing.T, s *Store, root string) {
	t.Helper()
	if err := s.Sync(context.Background(), root); err != nil {
		t.Fatal(err)
	}
}
func TestMarkdownCatalogLinksAndSearch(t *testing.T) {
	s, root := fixture(t)
	ctx := context.Background()
	raw := "\uFEFF---\r\ntitle: [broken YAML\r\nextra: '[[fake]]'\r\n---\r\n# Example `x`\r\n\r\n[[Twin]] [left](left/Twin.MD#A%20Header) [[#Example x]] [[Missing]] [external](https://example.com) [bad](../outside.md) [[With#Second|Alias]] [asset](pic.jpg)\r\n\r\n~~~md\r\n[[code]]\r\n~~~\r\n\r\n    [[indented]]\r\n\r\n`[[inline]]`\r\n"
	write(t, root, "Index.md", raw)
	write(t, root, "left/Twin.MD", "# Same\n\n## A Header\n\nA body with 中文关键字.\n")
	write(t, root, "right/Twin.md", "# Same\n")
	write(t, root, "With.markdown", "With\n====\n\nSecond\n------\n\nbody")
	write(t, root, "Plain.md", "plain first paragraph")
	write(t, root, ".obsidian/ignored.md", "ignored")
	write(t, root, ".trash/trash.md", "ignored")
	write(t, root, "templates/My own.md", "lives here")
	write(t, root, "bin.md", string([]byte{0xff}))
	syncNow(t, s, root)
	g, err := s.Graph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 6 || len(g.Edges) != 2 {
		t.Fatalf("graph %#v", g)
	}
	n, err := s.Note(ctx, "Index.md")
	if err != nil {
		t.Fatal(err)
	}
	if n.Title != "Example x" || len(n.Headings) != 1 || n.Headings[0].Line != 5 || n.Content != raw {
		t.Fatalf("note metadata %#v", n)
	}
	if len(n.Links) != 7 {
		t.Fatalf("links %+v", n.Links)
	}
	if n.Links[0].Status != "ambiguous" || n.Links[1].Target != "left/Twin.MD" || n.Links[1].TargetLine != 3 || n.Links[1].Fragment != "A Header" || n.Links[2].Target != "Index.md" || n.Links[3].Status != "missing" || n.Links[4].Status != "outside" || n.Links[5].TargetLine != 4 || n.Links[5].Label != "Alias" {
		t.Fatalf("links %+v", n.Links)
	}
	plain, err := s.Note(ctx, "Plain.md")
	if err != nil || plain.Title != "Plain" {
		t.Fatal(plain, err)
	}
	for _, q := range []string{"中文关键", "字", "LEFT/twin", "Same"} {
		h, err := s.keyword(ctx, q, 7, sql.NullString{})
		if err != nil || len(h) == 0 {
			t.Fatal(q, h, err)
		}
	}
}
func TestIncrementalRenameAndFailureAtomicity(t *testing.T) {
	s, root := fixture(t)
	ctx := context.Background()
	write(t, root, "Index.md", "# Index\n\n[[Twin#First]]\n")
	write(t, root, "a/Twin.md", "# Old\n\n## First\n\none")
	syncNow(t, s, root)
	// An unchanged note's chunks must not be deleted and recreated by a sync.
	if _, err := s.db.Exec("CREATE TRIGGER watch BEFORE DELETE ON chunks WHEN old.path='Index.md' BEGIN SELECT RAISE(ABORT,'unchanged chunks touched'); END"); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	write(t, root, "b/Twin.md", "duplicate")
	syncNow(t, s, root)
	assertStatus := func(want, target, fragment string) {
		t.Helper()
		n, e := s.Note(ctx, "Index.md")
		if e != nil || len(n.Links) != 1 {
			t.Fatal(n, e)
		}
		l := n.Links[0]
		if l.Status != want || l.Target != target || l.FragmentStatus != fragment {
			t.Fatal(l)
		}
	}
	assertStatus("ambiguous", "", "")
	if err := os.Remove(filepath.Join(root, "b", "Twin.md")); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "a", "Twin.md")
	stat, _ := os.Stat(p)
	write(t, root, "a/Twin.md", "# New\n\n## Later\n\ntwo")
	if err := os.Chtimes(p, stat.ModTime(), stat.ModTime()); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	assertStatus("resolved", "a/Twin.md", "missing")
	h, err := s.keyword(ctx, "two", 2, sql.NullString{})
	if err != nil || len(h) != 1 {
		t.Fatal(h, err)
	}
	h, err = s.keyword(ctx, "one", 2, sql.NullString{})
	if err != nil || len(h) != 0 {
		t.Fatal(h, err)
	}
	if err = os.Rename(p, filepath.Join(root, "New.md")); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	assertStatus("missing", "", "")
	if _, err = s.Note(ctx, "a/Twin.md"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if err = s.Sync(ctx, t.TempDir()); err == nil {
		t.Fatal("reused database for a different root")
	}
	write(t, root, "Index.md", "# Changed")
	if err = s.Sync(ctx, root); err == nil {
		t.Fatal("expected fixture trigger to abort the write")
	}
	assertStatus("missing", "", "")
	n, _ := s.Note(ctx, "Index.md")
	if n.Title != "Index" {
		t.Fatal("partly committed note")
	}
}
func TestSectionChunkingAndEmptyGraph(t *testing.T) {
	schema, _ := compileSchema(nil)
	p := schema.Parse("A.md", []byte("preface\n\nSetext\n======\n\n"+strings.Repeat("片", 1400)+"\n\n## More\n\nnext"))
	if len(p.chunks) != 5 || p.chunks[0].heading != "" || p.chunks[1].heading != "Setext" || p.chunks[4].heading != "More" || p.chunks[4].content != "next" {
		t.Fatal(p.chunks)
	}
	if !strings.HasPrefix(p.chunks[1].content, "片") {
		t.Fatal("heading in embedding text")
	}
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	g, err := s.Graph(ctx)
	if err != nil || g.Nodes == nil || g.Edges == nil {
		t.Fatal(g, err)
	}
}

func TestThematicBreaksAndEmbeddedNotes(t *testing.T) {
	s, root := fixture(t)
	ctx := context.Background()
	write(t, root, "ordinary.md", "---\n# Heading\n[link](child.md)\n---\n\n![[child.md#Area]] [[#Heading]] ![[photo.png]]\n")
	write(t, root, "child.md", "# Child\n\n## Area\n")
	syncNow(t, s, root)
	n, err := s.Note(ctx, "ordinary.md")
	if err != nil || n.Title != "Heading" || len(n.Links) != 4 || n.Links[0].Target != "child.md" || n.Links[1].Kind != "embed" || n.Links[1].TargetLine != 3 || n.Links[2].Target != "ordinary.md" || n.Links[2].TargetLine != 2 || n.Links[3].Target != "" {
		t.Fatal(n, err)
	}
	g, err := s.Graph(ctx)
	if err != nil || len(g.Edges) != 1 {
		t.Fatal(g, err)
	}
}
func TestReopen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "index.db")
	root := t.TempDir()
	write(t, root, "note.md", "remains searchable")
	for i := 0; i < 2; i++ {
		s, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			syncNow(t, s, root)
		} else {
			hits, err := s.keyword(context.Background(), "searchable", 2, sql.NullString{})
			if err != nil || len(hits) != 1 {
				t.Fatal(hits, err)
			}
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
