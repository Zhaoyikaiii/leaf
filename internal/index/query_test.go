package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOutlineOwnershipAndSchemaReindex(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	const cfg = `entities:
  - entity: moc
    match: {frontmatter: {key: category, equals: list}}
`
	const hierarchies = `hierarchies:
  - name: moc_outline
    source: indented_list
    only_in_entities: [moc]
`
	write(t, root, schemaFilename, cfg+hierarchies)
	write(t, root, "MOC.md", "---\ncategory: list\n---\n- [[Parent]]\n  - [[Child]] rationale\n    - [[Grand]]\n")
	write(t, root, "Parent.md", "# Parent")
	syncNow(t, s, root)
	declared := func() Link {
		t.Helper()
		n, err := s.Note(ctx, "MOC.md")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range n.Links {
			if e.Kind == "outline" && e.RawSource == "Child" {
				return e
			}
		}
		t.Fatalf("missing declaration: %+v", n.Links)
		return Link{}
	}
	edge := declared()
	if edge.Source != "" || edge.Status != "missing" || edge.Origin != "MOC.md" || edge.Target != "Parent.md" || !strings.Contains(edge.Snippet, "rationale") {
		t.Fatal(edge)
	}
	write(t, root, "Child.md", "# Child")
	write(t, root, "Grand.md", "# Grand")
	syncNow(t, s, root)
	edge = declared()
	if edge.Source != "Child.md" || edge.Status != "resolved" || !edge.IsHierarchy {
		t.Fatal(edge)
	}
	check := func(want map[string]int) {
		t.Helper()
		m, e := s.ResolveScope(ScopeSpec{Anchors: []string{"Parent.md"}, TreeScope: "moc:MOC.md", Direction: "descendants"})
		if e != nil || !maps.Equal(m, want) {
			t.Fatal(m, e, want)
		}
	}
	check(map[string]int{"Child.md": 1, "Grand.md": 2})
	req := QueryRequest{Mode: "graph_only", Scope: ScopeSpec{Anchors: []string{"Grand.md"}}}
	req.Enrich.Related = 2
	req.Enrich.Ancestors = true
	res, err := s.Query(ctx, root, req, nil)
	if err != nil || len(res.Items) != 1 || len(res.Items[0].Ancestors) != 2 {
		t.Fatal(res, err)
	}
	var found bool
	for _, r := range res.Items[0].Related {
		for _, e := range r.Evidence {
			if e.Origin == "MOC.md" && e.Source == "Grand.md" && e.Target == "Child.md" && e.TreeScope == "moc:MOC.md" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal(res)
	}
	if _, err := s.db.Exec("CREATE TRIGGER preserve_chunks BEFORE DELETE ON chunks BEGIN SELECT RAISE(ABORT,'chunk rewritten'); END"); err != nil {
		t.Fatal(err)
	}
	write(t, root, schemaFilename, cfg+"hierarchies: []\n")
	syncNow(t, s, root)
	check(map[string]int{})
	if _, err := s.ResolveScope(ScopeSpec{Folder: "."}); !errors.Is(err, ErrInvalidQuery) {
		t.Fatal(err)
	}
	write(t, root, schemaFilename, cfg+hierarchies)
	syncNow(t, s, root)
	check(map[string]int{"Child.md": 1, "Grand.md": 2})
	if _, err := s.db.Exec("DROP TRIGGER preserve_chunks"); err != nil {
		t.Fatal(err)
	}
	write(t, root, "MOC.md", "---\ncategory: list\n---\n- [[Parent]]\n  - [[Grand]]\n")
	syncNow(t, s, root)
	check(map[string]int{"Grand.md": 1})
	if err := os.Remove(filepath.Join(root, "MOC.md")); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	check(map[string]int{})
}

type stubVectors struct {
	hits    []Hit
	allowed map[string]bool
}

func (v *stubVectors) Search(_ context.Context, _ string, _ int, allowed map[string]bool) ([]Hit, error) {
	v.allowed = allowed
	return v.hits, nil
}

func TestQueryScopeFiltersAndFusion(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, `ignore: {paths: ["templates/**"]}
entities:
  - entity: log
    match: {filename_regex: '^[0-9]{4}\.md$'}
  - entity: task
    match: {path: "work/**", tag_prefix: "area/"}
relations:
  - name: under
    is_hierarchy: true
  - name: replaces
supersession_relation: replaces
`)
	write(t, root, "P.md", "---\nunder: '[[Root]]'\n---\n# P")
	write(t, root, "Root.md", "# Root")
	for _, p := range []string{"A", "B", "C"} {
		write(t, root, "work/"+p+".md", "---\ntags: [area/dev, blue]\nunder: '[[P]]'\n---\n# "+p+"\n\ncommon term")
	}
	write(t, root, "archive.md", "---\nreplaces: '[[C]]'\n---")
	write(t, root, "templates/private.md", "common term")
	write(t, root, "2026.md", "# common term")
	syncNow(t, s, root)
	daily, err := s.Note(ctx, "2026.md")
	if err != nil || daily.Entity != "log" {
		t.Fatal(daily, err)
	}
	if len(s.SupersededPaths()) != 1 || !s.SupersededPaths()["work/C.md"] {
		t.Fatal("supersedes")
	}
	for _, tc := range []struct {
		s    ScopeSpec
		want map[string]int
	}{
		{ScopeSpec{Anchors: []string{"work/A.md", "work/B.md"}, Direction: "ancestors", Combine: "intersect"}, map[string]int{"P.md": 1, "Root.md": 2}},
		{ScopeSpec{Anchors: []string{"work/A.md"}, Direction: "siblings"}, map[string]int{"work/B.md": 2, "work/C.md": 2}},
		{ScopeSpec{Anchors: []string{"work/A.md", "Root.md"}, Direction: "neighbors"}, map[string]int{"P.md": 1}},
		{ScopeSpec{Anchors: []string{"work"}, TreeScope: "folder_tree", Direction: "descendants"}, map[string]int{"work/A.md": 1, "work/B.md": 1, "work/C.md": 1}},
	} {
		m, e := s.ResolveScope(tc.s)
		if e != nil || !maps.Equal(m, tc.want) {
			t.Fatal(tc, m, e)
		}
	}
	req := QueryRequest{Q: "common term", Mode: "hybrid", IncludeEntities: []string{"task"}, Tags: []string{"#blue", "area/dev"}, Scope: ScopeSpec{Anchors: []string{"P.md"}, Direction: "descendants", Folder: "work"}}
	vec := &stubVectors{hits: []Hit{{Path: "work/B.md"}, {Path: "2026.md"}}}
	res, err := s.Query(ctx, root, req, vec)
	if err != nil || !maps.Equal(vec.allowed, map[string]bool{"work/A.md": true, "work/B.md": true}) || len(res.Items) != 2 || res.Items[0].Path != "work/B.md" || res.Items[0].Score <= res.Items[1].Score {
		t.Fatal(res, err, vec.allowed)
	}
	req.Mode = "keyword"
	req.Q = "co"
	req.IncludeSuperseded = true
	req.Limit = 1
	res, err = s.Query(ctx, root, req, nil)
	if err != nil || len(res.Items) != 1 || res.Items[0].Path != "work/A.md" {
		t.Fatal(res, err)
	}
	req.ExcludeEntities = []string{"task"}
	res, err = s.Query(ctx, root, req, nil)
	if err != nil || len(res.Items) != 0 {
		t.Fatal(res, err)
	}
}
func TestGrepLiveAndSplitBlocks(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "ignore: {paths: ['private/**']}\n")
	write(t, root, "a.md", "# A")
	syncNow(t, s, root)
	needle := "准确match"
	body := "head\n" + strings.Repeat("x", (64<<10)-7) + needle + "\nend"
	write(t, root, "a.md", body)
	write(t, root, "b.md", "live "+needle)
	write(t, root, "private/c.md", needle)
	write(t, root, ".git/hidden.md", needle)
	write(t, root, "nested/.obsidian/hidden.md", needle)
	for _, regex := range []bool{false, true} {
		req := QueryRequest{Mode: "grep", Q: needle, Regex: regex}
		if regex {
			req.Q = "准确m.tch"
		}
		res, err := s.Query(ctx, root, req, nil)
		if err != nil || len(res.Items) != 2 || res.Items[0].Line != 2 || !strings.Contains(res.Items[0].Snippet, needle) {
			t.Fatal(res, err)
		}
		if res.Items[0].Title != "A" || res.Items[1].Title != "b" {
			t.Fatalf("indexed and live-only titles: %+v", res.Items)
		}
		req.Scope = ScopeSpec{Anchors: []string{"a.md"}}
		res, err = s.Query(ctx, root, req, nil)
		if err != nil || len(res.Items) != 1 || res.Items[0].Path != "a.md" {
			t.Fatal(res, err)
		}
	}
	n, err := s.Note(ctx, "a.md")
	if err != nil || !slices.Equal(n.Tags, []string{}) || n.Title != "A" {
		t.Fatal(n, err)
	}
}

func TestGrepSkipsOversizedLinesAndInvalidUTF8(t *testing.T) {
	m, err := matcher("needle", false)
	if err != nil {
		t.Fatal(err)
	}
	atLimit := strings.Repeat("x", (1<<20)-len("needle")) + "needle"
	for _, tc := range []struct {
		name, text string
		wantLine   int
	}{
		{"at limit", atLimit + "\n", 1},
		{"oversize with newline", "needle\n" + atLimit + "x\n", 0},
		{"oversize at EOF", atLimit + "x", 0},
		{"invalid byte after hit", "needle\n" + strings.Repeat("x\n", 1<<16) + "\xff", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line, _, err := m.find(t.Context(), strings.NewReader(tc.text))
			if err != nil || line != tc.wantLine {
				t.Fatalf("line = %d, err = %v, want %d", line, err, tc.wantLine)
			}
		})
	}
}

func TestWideKeywordFilterPreservesRankAndRecall(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	if _, err := s.db.ExecContext(ctx, `
		WITH RECURSIVE numbers(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM numbers WHERE n < 1024)
		INSERT INTO notes(path, title, content, content_hash, headings)
		SELECT printf('a-excluded/%04d.md', n), 'needle', 'needle', '', '[]' FROM numbers
		UNION ALL SELECT 'z-kept/01.md', 'needle', 'needle', '', '[]'
		UNION ALL SELECT 'z-kept/02.md', 'needle', 'needle', '', '[]'
	`); err != nil {
		t.Fatal(err)
	}
	small := map[string]bool{"z-kept/01.md": true, "z-kept/02.md": true}
	wide := maps.Clone(small)
	for i := range 256 {
		wide[fmt.Sprintf("z-kept/absent-%d.md", i)] = true
	}
	for _, needle := range []string{"needle", "ne"} {
		t.Run(needle, func(t *testing.T) {
			want, err := s.keyword(ctx, needle, 2, small)
			if err != nil || len(want) != 2 {
				t.Fatal(want, err)
			}
			got, err := s.keyword(ctx, needle, 2, wide)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("wide search = %v, err = %v, small search = %v", got, err, want)
			}
		})
	}
}

func TestSemanticScores(t *testing.T) {
	s, root := fixture(t)
	for _, p := range []string{"a.md", "b.md", "c.md"} {
		write(t, root, p, "common")
	}
	write(t, root, "a/far.md", "far")
	syncNow(t, s, root)
	vectors := &stubVectors{hits: []Hit{{Path: "b.md", Score: .86}, {Path: "a.md", Score: .21}, {Path: "c.md", Score: -.4}}}
	req := QueryRequest{Mode: "semantic", Q: "common"}
	for _, scoped := range []bool{false, true} {
		factor := 1.0
		if scoped {
			req.Scope = ScopeSpec{Folder: "."}
			factor = 1.5
		}
		res, err := s.Query(t.Context(), root, req, vectors)
		if err != nil || len(res.Items) != len(vectors.hits) {
			t.Fatal(res, err)
		}
		for i, hit := range vectors.hits {
			want := hit.Score * factor
			if hit.Score < 0 {
				want = hit.Score / factor
			}
			if res.Items[i].Path != hit.Path || math.Abs(res.Items[i].Score-want) > 1e-12 {
				t.Fatalf("semantic result %d: %+v", i, res.Items[i])
			}
		}
	}
	req.Mode, req.Scope = "hybrid", ScopeSpec{}
	res, err := s.Query(t.Context(), root, req, vectors)
	if err != nil || len(res.Items) != 3 || math.Abs(res.Items[0].Score-(1.0/61+1.0/62)) > 1e-12 {
		t.Fatalf("hybrid ranking: %+v, %v", res, err)
	}

	req.Mode, req.Scope = "semantic", ScopeSpec{Folder: "."}
	vectors.hits = []Hit{{Path: "a/far.md", Score: -.4}, {Path: "c.md", Score: -.4}}
	res, err = s.Query(t.Context(), root, req, vectors)
	if err != nil || len(res.Items) != 2 || res.Items[0].Path != "c.md" ||
		res.Items[0].Depth >= res.Items[1].Depth || res.Items[0].Score <= res.Items[1].Score {
		t.Fatalf("negative scores should favor the closer note: %+v, %v", res, err)
	}
}

func TestEmptyQueryCandidatesPreserveValidation(t *testing.T) {
	s, root := fixture(t)
	absent := filepath.Join(root, "absent")
	req := QueryRequest{Mode: "grep", Q: "needle", IncludeEntities: []string{"missing"}}
	results, err := s.Query(t.Context(), absent, req, nil)
	if err != nil || results.Items == nil || len(results.Items) != 0 {
		t.Fatal(results, err)
	}
	req.Regex, req.Q = true, "["
	if _, err := s.Query(t.Context(), absent, req, nil); !errors.Is(err, ErrInvalidQuery) {
		t.Fatalf("invalid regex: %v", err)
	}
	req.Mode, req.Regex = "semantic", false
	if _, err := s.Query(t.Context(), absent, req, nil); !errors.Is(err, ErrVectorsUnavailable) {
		t.Fatalf("unavailable model: %v", err)
	}
}

func TestRelatedFiltersEachHopAndItsEvidence(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, parentSchema+"  - name: supersedes\nsupersession_relation: supersedes\n")
	write(t, root, "Root.md", "---\nmentions:\n"+strings.Repeat("  - '[[Keep]]'\n", 6)+"depends_on: ['[[Keep]]', '[[Old]]']\n---")
	write(t, root, "Keep.md", "---\nparent: '[[Root]]'\n---\n[[Other]]")
	write(t, root, "Other.md", "# Other")
	write(t, root, "Second.md", "---\nparent: '[[Keep]]'\n---")
	write(t, root, "New.md", "---\nsupersedes: '[[Old]]'\n---")
	write(t, root, "Old.md", "---\nparent: '[[Beyond]]'\n---")
	write(t, root, "Beyond.md", "# Beyond")
	for i := range 51 {
		write(t, root, fmt.Sprintf("A%02d.md", i), "[[Root]]")
	}
	syncNow(t, s, root)
	req := QueryRequest{Mode: "graph_only", Scope: ScopeSpec{Anchors: []string{"Root.md"}}}
	req.Enrich.Related = 2
	req.Enrich.Relations = []string{"depends_on", "parent"}
	query := func() map[string]RelatedNote {
		t.Helper()
		res, err := s.Query(t.Context(), root, req, nil)
		if err != nil || len(res.Items) != 1 {
			t.Fatal(res, err)
		}
		notes := make(map[string]RelatedNote)
		for _, n := range res.Items[0].Related {
			notes[n.Path] = n
		}
		return notes
	}
	notes := query()
	keep, second := notes["Keep.md"], notes["Second.md"]
	if len(notes) != 2 || keep.Via != "Root.md" || keep.Depth != 1 || second.Via != "Keep.md" || second.Depth != 2 {
		t.Fatal(notes)
	}
	if len(keep.Evidence) != 2 || keep.Evidence[0].Relation != "depends_on" || keep.Evidence[0].Direction != "out" ||
		keep.Evidence[1].Relation != "parent" || keep.Evidence[1].Direction != "in" {
		t.Fatal(keep.Evidence)
	}
	if len(second.Evidence) != 1 || second.Evidence[0].Direction != "in" || second.Evidence[0].Source != second.Path || second.Evidence[0].Target != second.Via {
		t.Fatal(second.Evidence)
	}
	req.IncludeSuperseded = true
	notes = query()
	if len(notes) != 4 || notes["Old.md"].Depth != 1 || notes["Beyond.md"].Via != "Old.md" {
		t.Fatal(notes)
	}
}

func TestRelatedEvidenceBatchPreservesDirectionAndLimit(t *testing.T) {
	s, root := fixture(t)
	var anchors []string
	for i := range 3 {
		center := fmt.Sprintf("Center%d", i)
		anchors = append(anchors, center+".md")
		var links strings.Builder
		for j := range 45 {
			peer := fmt.Sprintf("Peer%d-%02d", i, j)
			if j == 0 {
				var backlinks strings.Builder
				for n := range 6 {
					fmt.Fprintf(&links, "out-%d [[%s]]\n\n", n, peer)
					fmt.Fprintf(&backlinks, "in-%d [[%s]]\n\n", n, center)
				}
				write(t, root, peer+".md", backlinks.String())
			} else {
				fmt.Fprintf(&links, "[[%s]]\n\n", peer)
				write(t, root, peer+".md", "# "+peer)
			}
		}
		write(t, root, center+".md", links.String())
	}
	syncNow(t, s, root)
	req := QueryRequest{Mode: "graph_only", Scope: ScopeSpec{Anchors: anchors}}
	req.Enrich.Related = 1
	res, err := s.Query(t.Context(), root, req, nil)
	if err != nil || len(res.Items) != len(anchors) {
		t.Fatalf("items = %d, err = %v", len(res.Items), err)
	}
	for _, item := range res.Items {
		if len(item.Related) != 45 || len(item.Related[0].Evidence) != 10 || len(item.Related[44].Evidence) != 1 {
			t.Fatalf("unexpected evidence counts for %s", item.Path)
		}
		for i, e := range item.Related[0].Evidence {
			direction := "out"
			if i >= 5 {
				direction = "in"
			}
			if string(e.Direction) != direction || !strings.Contains(e.Snippet, fmt.Sprintf("%s-%d ", direction, i%5)) {
				t.Fatalf("evidence %d: %+v", i, e)
			}
		}
	}
}

func TestRelatedEvidenceReadsSharedCacheRevision(t *testing.T) {
	root, cache := t.TempDir(), filepath.Join(t.TempDir(), "shared.db")
	reader, err := Open(cache)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	write(t, root, "Root.md", "old declaration [[Old]]")
	write(t, root, "Old.md", "# Old")
	write(t, root, "New.md", "# New")
	syncNow(t, reader, root)
	writer, err := Open(cache)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	write(t, root, "Root.md", "new declaration [[New]]")
	syncNow(t, writer, root)
	if writer.GraphRevision() <= reader.GraphRevision() {
		t.Fatal("reader graph was not stale")
	}
	req := QueryRequest{Mode: "graph_only", Scope: ScopeSpec{Anchors: []string{"Root.md"}}}
	req.Enrich.Related = 1
	res, err := reader.Query(t.Context(), root, req, nil)
	if err != nil || len(res.Items) != 1 || len(res.Items[0].Related) != 1 {
		t.Fatal(res, err)
	}
	note := res.Items[0].Related[0]
	if note.Path != "New.md" || len(note.Evidence) != 1 || note.Evidence[0].Snippet != "new declaration [[New]]" {
		t.Fatalf("related note and evidence came from different revisions: %+v", note)
	}
}

func TestHierarchyFlagControlsCyclesAndAncestors(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "relations:\n  - name: within\n    is_hierarchy: true\n  - name: parent\n    is_hierarchy: false\n")
	write(t, root, "A.md", "---\nwithin: '[[B]]'\n---")
	write(t, root, "B.md", "---\nwithin: '[[A]]'\nparent: '[[C]]'\n---")
	write(t, root, "C.md", "---\nparent: '[[C]]'\n---")
	syncNow(t, s, root)
	cycle, err := s.ParentCycle(ctx, "A.md", "", EdgeFilter{})
	if err != nil || !slices.Equal(cycle, []string{"A.md", "B.md", "A.md"}) {
		t.Fatal(cycle, err)
	}
	cycle, err = s.ParentCycle(ctx, "A.md", "", EdgeFilter{ExcludeRelations: []string{"within"}})
	if err != nil || len(cycle) != 0 {
		t.Fatal(cycle, err)
	}
	cycle, err = s.ParentCycle(ctx, "C.md", "", EdgeFilter{})
	if err != nil || len(cycle) != 0 {
		t.Fatal(cycle, err)
	}
	items, err := s.Ancestors(ctx, "A.md", "", EdgeFilter{})
	if err != nil || len(items) != 1 || items[0].Path != "B.md" {
		t.Fatal(items, err)
	}
	items, err = s.Ancestors(ctx, "A.md", "", EdgeFilter{ExcludeRelations: []string{"within"}})
	if err != nil || items == nil || len(items) != 0 {
		t.Fatal(items, err)
	}
}

func TestQuerySnapshotsAndKeywordCache(t *testing.T) {
	root, db := t.TempDir(), filepath.Join(t.TempDir(), "shared.db")
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	req := QueryRequest{Mode: "keyword", Q: "cache", Where: map[string]any{"priority": 1}}
	if _, err := s.Query(ctx, root, req, &stubVectors{}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("before initial sync: %v", err)
	}
	write(t, root, schemaFilename, "properties: {priority: {type: integer}}\n")
	write(t, root, "A.md", "---\npriority: 1\ntags: [a]\n---\n# Before\ncache")
	write(t, root, "B.md", "---\npriority: 2\ntags: [b]\n---\n# Other\ncache")
	syncNow(t, s, root)
	check := func(want string) {
		t.Helper()
		r, err := s.Query(ctx, root, req, &stubVectors{})
		if err != nil || len(r.Items) != 1 || r.Items[0].Title != want || r.Items[0].Score != 1 {
			t.Fatalf("query %+v = %+v, %v", req, r, err)
		}
		r.Items[0].Score = -1
		r.Items[0].Title = "caller changed"
	}
	check("Before")
	check("Before")
	req.Where["priority"] = 2
	check("Other")
	req.Where = nil
	req.Tags = []string{"a"}
	check("Before")
	peer, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	write(t, root, "A.md", "---\npriority: 2\ntags: [a]\n---\n# After\ncache")
	if err := peer.SyncPaths(ctx, root, []string{"A.md"}); err != nil {
		t.Fatal(err)
	}
	check("After")
	req.Where = map[string]any{"priority": 2}
	check("After")
}

func TestLiveGrepCutoffAndReplacedDirectory(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, "relations: [{name: replaces}]\nsupersession_relation: replaces\n")
	write(t, root, "old.md", "ignored")
	write(t, root, "new.md", "---\nreplaces: '[[old]]'\n---")
	syncNow(t, s, root)
	if err := os.Remove(filepath.Join(root, "old.md")); err != nil {
		t.Fatal(err)
	}
	write(t, root, "old.md/child.md", "new match")
	write(t, root, "a/deep.md", "match")
	write(t, root, "a.md", "match")
	for _, tc := range []struct{ q, want string }{{"match", "a.md"}, {"new match", "old.md/child.md"}} {
		res, err := s.Query(t.Context(), root, QueryRequest{Mode: "grep", Q: tc.q, Limit: 1}, nil)
		if err != nil || len(res.Items) != 1 || res.Items[0].Path != tc.want {
			t.Fatal(res, err)
		}
	}
}

func TestProjectIncompleteTasksAndDirectionalRelations(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, `lint: {enforce: true}
entities:
  - entity: project
    match: {path: "projects/**"}
  - entity: task
    match: {path: "tasks/**"}
    required_keys: [status]
properties:
  status: {type: enum, values: [todo, doing, done], default: todo}
relations:
  - name: parent
    is_hierarchy: true
  - name: depends_on
    acyclic: true
`)
	write(t, root, "projects/Alpha.md", "# Alpha\n")
	write(t, root, "projects/Beta.md", "# Beta\n")
	write(t, root, "tasks/T1.md", "---\nstatus: todo\nparent: \"[[/projects/Alpha.md]]\"\ndepends_on: \"[[/tasks/T2.md]]\"\n---\n# T1\n")
	write(t, root, "tasks/T2.md", "---\nstatus: doing\nparent: \"[[/projects/Alpha.md]]\"\ndepends_on: \"[[/tasks/T3.md]]\"\n---\n# T2\n")
	write(t, root, "tasks/T3.md", "---\nstatus: done\nparent: \"[[/projects/Alpha.md]]\"\n---\n# T3\n")
	write(t, root, "tasks/Other.md", "---\nstatus: todo\nparent: \"[[/projects/Beta.md]]\"\n---\n# Other\n")
	syncNow(t, s, root)

	// 1. Relation query: Which tasks in Alpha are not done yet?
	res, err := s.Query(ctx, root, QueryRequest{
		Mode:            "graph_only",
		IncludeEntities: []string{"task"},
		Scope: ScopeSpec{
			Anchors:   []string{"projects/Alpha.md"},
			Direction: "descendants",
		},
		Where: map[string]any{
			"status": map[string]any{"ne": "done"},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(res.Items))
	for i, item := range res.Items {
		got[i] = item.Path
	}
	if !slices.Equal(got, []string{"tasks/T1.md", "tasks/T2.md"}) {
		t.Fatalf("incomplete tasks in Alpha = %v", got)
	}
	if len(res.EntityCounts) != 1 || res.EntityCounts["task"] != 3 {
		t.Fatalf("scoped entity counts for Alpha descendants = %v, want map[task:3]", res.EntityCounts)
	}
	if len(res.PropertyCounts) != 1 || res.PropertyCounts["status"] != 3 {
		t.Fatalf("scoped property counts for Alpha task descendants = %v, want map[status:3]", res.PropertyCounts)
	}

	// 2. Directional outgoing relation (1-hop vs 2-hop depends_on from T1).
	out1, err := s.Query(ctx, root, QueryRequest{
		Mode: "graph_only",
		Scope: ScopeSpec{
			Anchors:    []string{"tasks/T1.md"},
			Direction:  "outgoing",
			EdgeFilter: EdgeFilter{IncludeRelations: []string{"depends_on"}},
		},
	}, nil)
	if err != nil || len(out1.Items) != 1 || out1.Items[0].Path != "tasks/T2.md" {
		t.Fatalf("outgoing 1-hop depends_on = %+v, %v", out1, err)
	}
	out2, err := s.Query(ctx, root, QueryRequest{
		Mode: "graph_only",
		Scope: ScopeSpec{
			Anchors:    []string{"tasks/T1.md"},
			Direction:  "outgoing",
			MaxDepth:   2,
			EdgeFilter: EdgeFilter{IncludeRelations: []string{"depends_on"}},
		},
	}, nil)
	if err != nil || len(out2.Items) != 2 || out2.Items[0].Path != "tasks/T2.md" || out2.Items[1].Path != "tasks/T3.md" {
		t.Fatalf("outgoing 2-hop depends_on = %+v, %v", out2, err)
	}

	// 3. Directional incoming relation (who depends on T2? Only T1, NOT T3).
	in1, err := s.Query(ctx, root, QueryRequest{
		Mode: "graph_only",
		Scope: ScopeSpec{
			Anchors:    []string{"tasks/T2.md"},
			Direction:  "incoming",
			EdgeFilter: EdgeFilter{IncludeRelations: []string{"depends_on"}},
		},
	}, nil)
	if err != nil || len(in1.Items) != 1 || in1.Items[0].Path != "tasks/T1.md" {
		t.Fatalf("incoming depends_on to T2 = %+v, %v", in1, err)
	}
}
