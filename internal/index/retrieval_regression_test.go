package index

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestKeywordWithVectorServiceAndEmptyBody(t *testing.T) {
	s, root := fixture(t)
	const phrase = "这是一段比较长的搜索文本，里面有很多不同的汉字组合。可以直接粘贴整句话查找原文。"
	write(t, root, "Empty.md", "")
	write(t, root, "Metadata.md", "---\ntags: [solo]\n---\n")
	write(t, root, "Long.md", phrase)
	syncNow(t, s, root)
	v := &stubVectors{}
	for _, tc := range []struct{ q, path string }{{"Empty", "Empty.md"}, {"solo", "Metadata.md"}, {phrase, "Long.md"}} {
		req := QueryRequest{Mode: "keyword", Q: tc.q}
		res, err := s.Query(t.Context(), root, req, v)
		if err != nil || len(res.Items) != 1 || res.Items[0].Path != tc.path {
			t.Fatalf("query %q: %+v, %v", tc.q, res, err)
		}
		if tc.q != phrase && res.Items[0].Snippet != "" {
			t.Fatalf("unexpected body for %s", tc.path)
		}
	}
	for i := range s.qcache {
		if e := s.qcache[i].Load(); e != nil && e.key.q == phrase {
			return
		}
	}
	t.Fatal("configured vector service disabled the keyword cache")
}

func TestRegexGrepNonMatchingPrefixAndFinalNewline(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "A.md", "catdog\ncat3\n")
	syncNow(t, s, root)
	for _, tc := range []struct {
		pattern string
		hits    int
	}{{"cat[0-9]", 1}, {"^$", 0}} {
		r, err := s.Query(t.Context(), root, QueryRequest{Mode: "grep", Q: tc.pattern, Regex: true}, nil)
		if err != nil || len(r.Items) != tc.hits || (tc.hits == 1 && r.Items[0].Line != 2) {
			t.Fatalf("grep %q: %+v, %v", tc.pattern, r, err)
		}
	}
}

func TestInlineRelationBoundaries(t *testing.T) {
	rules, err := compileSchema([]byte("relations:\n  - name: depends_on\n  - name: owner\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sep := range []string{", ", "、", "，"} {
		p := rules.Parse("A.md", []byte("depends_on:: [[Cache]]"+sep+"[[Queue]] 另见 [[Guide]]"))
		l := p.note.Links
		if len(l) != 3 || l[0].Relation != "depends_on" || l[1].Relation != "depends_on" || l[2].Relation != "links_to" {
			t.Fatalf("separator %q: %+v", sep, l)
		}
	}
	for _, key := range []string{"owner", "depends_on"} {
		p := rules.Parse("A.md", []byte("---\ntags: [testing]\n---\n进展 ["+key+":: 未指定] [depends_on:: [[Cache]]]"))
		issues := rules.lintFields(p)
		if len(issues) != 1 || issues[0].Line != 4 || issues[0].Code != "relation_value" || !strings.Contains(issues[0].Message, key) {
			t.Fatalf("field %s: %+v", key, issues)
		}
	}
}

// Trigger the event after the first staged backup exists, without relying on a timer.
type stagedChangeContext struct {
	context.Context
	root    string
	trigger func()
}

func (c *stagedChangeContext) Err() error {
	if c.trigger != nil {
		entries, _ := os.ReadDir(c.root)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".wuwei-backup-") {
				c.trigger()
				c.trigger = nil
				break
			}
		}
	}
	return c.Context.Err()
}

func TestPublishChecksBeforeReplacingOriginal(t *testing.T) {
	for _, action := range []string{"cancel", "external edit"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			dir, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			notes := map[string]parsed{}
			changes := map[string]string{}
			for _, p := range []string{"A.md", "B.md"} {
				write(t, root, p, "original")
				notes[p] = parsed{note: Note{Path: p, Content: "original"}}
				changes[p] = "batch"
			}
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &stagedChangeContext{Context: base, root: root, trigger: cancel}
			want := "original"
			if action == "external edit" {
				want = "other editor"
				ctx.trigger = func() {
					write(t, root, "swap.md", want)
					if err := dir.Rename("swap.md", "A.md"); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				delete(changes, "B.md")
			}
			err = publishChanges(ctx, dir, notes, changes, func() error { t.Fatal("unexpected commit"); return nil })
			var conflict *HashConflict
			if action == "cancel" && !errors.Is(err, context.Canceled) || action == "external edit" && !errors.As(err, &conflict) {
				t.Fatalf("wrong error: %v", err)
			}
			for name, expected := range map[string]string{"A.md": want, "B.md": "original"} {
				if got := readTestNote(t, root, name); got != expected {
					t.Errorf("%s became %q, expected %q", name, got, expected)
				}
			}
		})
	}
}

func TestGrepAfterPartialDirectoryWalk(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "A.md", "a")
	write(t, root, "sub/note.md", "second match")
	// Short queries may stop before the first subdirectory. The next full
	// scan must still discover it, including before the initial sync.
	for _, tc := range []struct{ q, path string }{
		{"a", "A.md"}, {"second", "sub/note.md"}, {"second", "sub/note.md"},
	} {
		res, err := s.Query(t.Context(), root, QueryRequest{Mode: "grep", Q: tc.q, Limit: 1}, nil)
		if err != nil || len(res.Items) != 1 || res.Items[0].Path != tc.path {
			t.Fatalf("%q: %+v, %v", tc.q, res, err)
		}
	}
}

func TestGrepChangeWithPreservedModTime(t *testing.T) {
	s, root := fixture(t)
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, p := range []string{"A.md", "sub/B.md"} {
		write(t, root, p, "oldtoken")
	}
	syncNow(t, s, root)
	check := func(q string, want int) {
		t.Helper()
		res, err := s.Query(t.Context(), root, QueryRequest{Mode: "grep", Q: q}, nil)
		if err != nil || len(res.Items) != want {
			t.Fatalf("%q: got %+v, err %v, want %d", q, res.Items, err, want)
		}
	}
	check("oldtoken", 2)
	for _, p := range []string{"A.md", "sub/B.md"} {
		info, err := dir.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		write(t, root, p, "newtoken")
		if err := dir.Chtimes(p, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	check("newtoken", 2)
	check("oldtoken", 0)
	check("ne", 2)
}

func TestGrepUpdatedPostingsMatchRebuild(t *testing.T) {
	s, root := fixture(t)
	for _, name := range []string{"A.md", "B.md", "C.md", "D.md"} {
		write(t, root, name, "common alpha")
	}
	syncNow(t, s, root)
	check := func(term, want string) {
		t.Helper()
		res, err := s.Query(t.Context(), root, QueryRequest{Mode: "grep", Q: term}, nil)
		var names []string
		for _, it := range res.Items {
			names = append(names, it.Path)
		}
		if got := strings.Join(names, ","); err != nil || got != want {
			t.Fatalf("%q got %q (%v), want %q", term, got, err, want)
		}
	}
	write(t, root, "B.md", "common beta")
	write(t, root, "D.md", "alpha\xff")
	check("alpha", "A.md,C.md")
	check("common", "A.md,B.md,C.md")
	check("beta", "B.md")
	write(t, root, "B.md", "common alpha beta")
	write(t, root, "D.md", "alpha beta")
	check("alpha", "A.md,B.md,C.md,D.md")
	check("beta", "B.md,D.md")
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := dir.Rename("D.md", "0.md"); err != nil {
		t.Fatal(err)
	}
	check("beta", "0.md,B.md")
}

func TestSnapshotPublishedAfterPeerCommit(t *testing.T) {
	ctx, root, db := t.Context(), t.TempDir(), filepath.Join(t.TempDir(), "shared.db")
	reader, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	peer, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	write(t, root, "A.md", "# First\nfindme")
	syncNow(t, peer, root)

	// Pin the first revision while the peer commits a newer one. This
	// reproduces a slow reload without scheduling or timing assumptions.
	tx, err := reader.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	old, err := loadGraph(ctx, tx, true)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "A.md", "# Latest\nfindme")
	if err := peer.SyncPaths(ctx, root, []string{"A.md"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	reader.publishGraph(ctx, old)
	req := QueryRequest{Mode: "keyword", Q: "findme"}
	for range 2 {
		r, err := reader.Query(ctx, root, req, &stubVectors{})
		if err != nil || len(r.Items) != 1 || r.Items[0].Title != "Latest" {
			t.Fatalf("stale result after peer commit: %+v, %v", r, err)
		}
	}
}

func TestKeywordPostingsAcrossEdits(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "properties: {priority: {type: integer}}\n")
	const header = "---\npriority: 2\ntags: [work]\n---\n# Note\n"
	for _, p := range []string{"A.md", "B.md", "C.md", "D.md"} {
		write(t, root, p, header+"缓存队列 alpha")
	}
	syncNow(t, s, root)
	check := func(q string, paths ...string) {
		t.Helper()
		req := QueryRequest{Mode: "keyword", Q: q, Tags: []string{"work"}, Where: map[string]any{"priority": 2}}
		res, err := s.Query(ctx, root, req, &stubVectors{})
		if err != nil {
			t.Fatal(err)
		}
		got := mapSlice(res.Items, func(it QueryItem) string { return it.Path })
		slices.Sort(got)
		if !slices.Equal(got, paths) {
			t.Fatalf("%q matched %v, want %v", q, got, paths)
		}
	}
	check("缓存队列", "A.md", "B.md", "C.md", "D.md")
	old := s.snap.Load()
	oldIdx := old.ensureTrigrams()
	write(t, root, "A.md", header+"变更后 beta")
	write(t, root, "C.md", header+"变更后 beta")
	if err := s.SyncPaths(ctx, root, []string{"A.md", "C.md"}); err != nil {
		t.Fatal(err)
	}
	next := s.snap.Load()
	if next.trigrams == nil || &next.ordered[0] != &old.ordered[0] {
		t.Fatal("body-only edits discarded the index")
	}
	check("缓存队列", "B.md", "D.md")
	check("变更后", "A.md", "C.md")
	rebuilt := &graphSnap{docs: next.docs}
	if !maps.EqualFunc(next.ensureTrigrams(), rebuilt.ensureTrigrams(), slices.Equal[[]uint32]) {
		t.Fatal("updated postings differ from a rebuild")
	}
	if !maps.EqualFunc(oldIdx, (&graphSnap{docs: old.docs}).ensureTrigrams(), slices.Equal[[]uint32]) {
		t.Fatal("updated postings changed the previous snapshot")
	}
	write(t, root, "A.md", strings.Replace(header, "priority: 2", "priority: 1", 1)+"变更后 beta")
	write(t, root, "0.md", header+"变更后 beta")
	if err := s.SyncPaths(ctx, root, []string{"A.md", "0.md"}); err != nil {
		t.Fatal(err)
	}
	check("变更后", "0.md", "C.md")
	check("缓存队列", "B.md", "D.md")
}

func TestRelinkAfterBodyChanges(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "relations: [{name: depends_on}]\n")
	write(t, root, "A.md", "[[B#First]] [[C]]")
	write(t, root, "B.md", "# B\n## First\n## Next\n")
	write(t, root, "C.md", "# C")
	syncNow(t, s, root)
	edit := func(p, text string) Link {
		t.Helper()
		write(t, root, p, text)
		if err := s.SyncPaths(ctx, root, []string{p}); err != nil {
			t.Fatal(err)
		}
		n, err := s.Note(ctx, "A.md")
		if err != nil || len(n.Links) != 1 {
			t.Fatalf("wrong links: %+v %v", n.Links, err)
		}
		return n.Links[0]
	}
	if l := edit("A.md", "depends_on:: [[B#First|new label]]"); l.Target != "B.md" || l.TargetLine != 2 || l.Label != "new label" || l.Relation != "depends_on" || !strings.Contains(l.Snippet, "new label") {
		t.Fatalf("stale declaration %+v", l)
	}
	if l := edit("A.md", "[[B#Next]]"); l.TargetLine != 3 || l.Relation != "links_to" {
		t.Fatalf("stale fragment %+v", l)
	}
	if l := edit("B.md", "# B\n## First\n\n## Next\n"); l.TargetLine != 4 {
		t.Fatalf("stale destination %+v", l)
	}
	if l := edit("A.md", "[[missing]]"); l.Status != "missing" || l.Target != "" || l.TargetLine != 0 {
		t.Fatalf("stale target %+v", l)
	}
	if l := edit("A.md", "[[C]]"); l.Target != "C.md" || l.Status != "resolved" {
		t.Fatalf("new target %+v", l)
	}
}
