package index

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOutlineOwnershipAndSchemaReindex(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	const cfg = "node_types:\n  - type: moc\n    match: {frontmatter: {key: category, equals: list}}\n"
	write(t, root, schemaFilename, cfg)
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
	write(t, root, schemaFilename, cfg)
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
node_types:
  - type: log
    match: {filename_regex: '^[0-9]{4}\.md$'}
  - type: task
    match: {path: "work/**", tag_prefix: "area/"}
relations:
  - keys: [under]
    relation: contains_inverse
    is_hierarchy: true
  - keys: [replaces]
    relation: supersedes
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
	if err != nil || daily.NodeType != "log" {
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
	req := QueryRequest{Q: "common term", Mode: "hybrid", IncludeTypes: []string{"task"}, Tags: []string{"#blue", "area/dev"}, Scope: ScopeSpec{Anchors: []string{"P.md"}, Direction: "descendants", Folder: "work"}}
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
	req.ExcludeTypes = []string{"task"}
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
	for _, regex := range []bool{false, true} {
		req := QueryRequest{Mode: "grep", Q: needle, Regex: regex}
		if regex {
			req.Q = "准确m.tch"
		}
		res, err := s.Query(ctx, root, req, nil)
		if err != nil || len(res.Items) != 2 || res.Items[0].Line != 2 || !strings.Contains(res.Items[0].Snippet, needle) {
			t.Fatal(res, err)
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

func TestHierarchyFlagControlsCyclesAndAncestors(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "relations:\n  - keys: [within]\n    relation: contains_inverse\n    is_hierarchy: true\n  - keys: [parent]\n    relation: parent\n    is_hierarchy: false\n")
	write(t, root, "A.md", "---\nwithin: '[[B]]'\n---")
	write(t, root, "B.md", "---\nwithin: '[[A]]'\nparent: '[[C]]'\n---")
	write(t, root, "C.md", "---\nparent: '[[C]]'\n---")
	syncNow(t, s, root)
	cycle, err := s.ParentCycle(ctx, "A.md", "")
	if err != nil || !slices.Equal(cycle, []string{"A.md", "B.md", "A.md"}) {
		t.Fatal(cycle, err)
	}
	cycle, err = s.ParentCycle(ctx, "C.md", "")
	if err != nil || len(cycle) != 0 {
		t.Fatal(cycle, err)
	}
	items, err := s.Ancestors(ctx, "A.md", "")
	if err != nil || len(items) != 1 || items[0].Path != "B.md" {
		t.Fatal(items, err)
	}
}
