package index

import (
	"errors"
	"strings"
	"testing"
)

const propertyConfig = `lint: {enforce: true}
properties:
  status: {type: enum, values: [draft, active, archived], default: draft}
  priority: {type: integer, min: 1, max: 10}
  confidence: {type: number, min: 0, max: 1}
  reviewed: {type: boolean, default: false}
  collected: {type: date}
  created_at: {type: datetime}
  topic: {type: string}
entities:
  - entity: experiment
    match: {path: "work/**"}
    required_keys: [status, priority]
`

func TestTypedPropertyFiltersAndContext(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, propertyConfig)
	write(t, root, "work/A.md", `---
status: active
Priority: 10
confidence: 0.9
reviewed: false
collected: 2026-12-11
created_at: 2026-12-12T01:30:00+08:00
topic: 缓存
tags: [speed]
---
# reading
`)
	write(t, root, "work/B.md", "---\nstatus: active\npriority: 2\nconfidence: 0.8\ntags: [speed]\n---\n# reading")
	write(t, root, "Missing.md", "# reading")
	syncNow(t, s, root)
	where := map[string]any{
		"status": "active", "priority": map[string]any{"gt": 2, "lte": 10},
		"confidence": map[string]any{"gte": 0.9}, "reviewed": false, "topic": "缓存",
		"collected": map[string]any{"lt": "2026-12-12"}, "created_at": "2026-12-11T17:30:00Z",
	}
	req := QueryRequest{Q: "reading", Where: where, Tags: []string{"speed"}, IncludeEntities: []string{"experiment"}, Scope: ScopeSpec{Folder: "work"}}
	const want = "work/A.md"
	vectors := &stubVectors{hits: []Hit{{Path: "work/B.md", Score: 1}, {Path: want, Score: 0.5}}}
	for _, mode := range []string{"graph_only", "grep", "keyword", "semantic", "hybrid"} {
		req.Mode = mode
		got, err := s.Query(ctx, root, req, vectors)
		if err != nil || len(got.Items) != 1 || got.Items[0].Path != want {
			t.Fatalf("%s: %+v %v", mode, got, err)
		}
	}
	if len(vectors.allowed) != 1 || !vectors.allowed[want] {
		t.Fatal(vectors.allowed)
	}
	packed, err := s.PackContext(ctx, root, ContextRequest{Query: req}, vectors)
	if err != nil || !strings.Contains(packed.Context, want) || strings.Contains(packed.Context, "B.md") {
		t.Fatal(packed, err)
	}
	for _, test := range []struct {
		where map[string]any
		count int
	}{
		{map[string]any{"STATUS": map[string]any{"ne": "archived"}}, 2},
		{map[string]any{"priority": map[string]any{"gte": 11}}, 0},
		{map[string]any{"collected": map[string]any{"gt": "2026-12-11"}}, 0},
		{map[string]any{"created_at": map[string]any{"lt": "2026-12-11T17:30:00.1Z"}}, 1},
	} {
		got, err := s.Query(ctx, root, QueryRequest{Mode: "graph_only", Where: test.where}, nil)
		if err != nil || len(got.Items) != test.count {
			t.Errorf("filter %v returned %v %v", test.where, got, err)
		}
	}
	for _, bad := range []map[string]any{
		{"no_key": "v"}, {"priority": "10"}, {"status": "other"}, {"collected": "2025-02-29"}, {"reviewed": 1},
		{"priority": map[string]any{}}, {"status": map[string]any{"gt": "active"}}, {"priority": map[string]any{"min": 1}}, {"confidence": nil},
	} {
		if _, err := s.Query(ctx, root, QueryRequest{Mode: "graph_only", Where: bad}, nil); !errors.Is(err, ErrInvalidQuery) {
			t.Errorf("invalid where %v: %v", bad, err)
		}
	}
}

func TestPropertyRulesLintAndScaffold(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, propertyConfig)
	for _, row := range []string{"status: done", "priority: 11", "priority: 1.5", "priority: '2'", "confidence: .nan", "confidence: -1", "topic: [A,B]", "collected: 2026-02-29", "reviewed: 'false'", "created_at: 2026-11-01"} {
		_, err := s.CreateNote(ctx, root, CreateRequest{Path: "invalid.md", Content: new("---\n" + row + "\n---")})
		var lint *LintError
		if !errors.As(err, &lint) || len(lint.Issues) != 1 || lint.Issues[0].Line != 2 || lint.Issues[0].Code != "property_value" {
			t.Fatalf("%s: %v", row, err)
		}
	}
	prompt, err := SchemaPrompt(root, "experiment", nil)
	if err != nil || !strings.Contains(prompt, "priority: integer min=1 max=10") || !strings.Contains(prompt, "## Valid examples") {
		t.Fatal(prompt, err)
	}
	req := ScaffoldRequest{Path: "work/One.md", Entity: "experiment", Properties: map[string]string{"priority": "3", "confidence": "0.88"}}
	if _, err := s.Scaffold(ctx, root, req); err != nil {
		t.Fatal(err)
	}
	write(t, root, "Old.md", "# No default")
	syncNow(t, s, root)
	p, err := s.Note(ctx, req.Path)
	if err != nil || p.Properties["priority"] != 3.0 || p.Properties["status"] != "draft" || p.Properties["reviewed"] != false || p.Properties["confidence"] != 0.88 {
		t.Fatal(p, err)
	}
	old, err := s.Note(ctx, "Old.md")
	if err != nil || len(old.Properties) != 0 {
		t.Fatal(old, err)
	}
	_, err = s.EditNote(ctx, root, EditRequest{Path: req.Path, ExpectedHash: p.ContentHash, OldText: new("priority: 3"), NewText: new("priority: 0")})
	var lint *LintError
	if !errors.As(err, &lint) || readTestNote(t, root, req.Path) != p.Content {
		t.Fatal(err)
	}
}

func TestPropertyReclassificationAndRejectedSchema(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, "A.md", "---\npriority: 5\n---")
	syncNow(t, s, root)
	write(t, root, schemaFilename, propertyConfig)
	syncNow(t, s, root)
	q := QueryRequest{Mode: "graph_only", Where: map[string]any{"priority": 5}}
	check := func(want int) {
		t.Helper()
		got, err := s.Query(ctx, root, q, nil)
		if err != nil || len(got.Items) != want {
			t.Fatal(got, err)
		}
	}
	check(1)
	write(t, root, schemaFilename, "lint: {enforce: true}\nproperties: {priority: {type: string}}")
	if err := s.Sync(ctx, root); err == nil {
		t.Fatal("invalid schema change accepted")
	}
	check(1)
	write(t, root, schemaFilename, propertyConfig)
	write(t, root, "A.md", "---\npriority: 6\n---")
	if err := s.SyncPaths(ctx, root, []string{"A.md"}); err != nil {
		t.Fatal(err)
	}
	check(0)
	write(t, root, schemaFilename, "properties: {priority: {type: string}}")
	syncNow(t, s, root)
	q.Where["priority"] = "6"
	check(0)
}

func TestInvalidPropertySchemas(t *testing.T) {
	for _, raw := range []string{
		"properties: {status: {type: enum}}", "properties: {a: {type: enum, values: [x,x]}}",
		"properties: {a: {type: integer, min: 2, max: 1}}", "properties: {a: {type: number, min: 0, default: -1}}",
		"properties: {a: {type: date, max: 1}}", "properties: {a: {type: text}}",
		"properties: {A: {type: string}, a: {type: string}}",
		"properties: {a: {type: string}}\nrelations: [{name: a}]",
		"properties: {tree_scope: {type: string}}",
		"properties: {created_at: {type: datetime, default: 2026-01-01}}",
		"properties: {due: {type: date, default: 2026-01-01T12:00:00Z}}",
	} {
		if _, err := compileSchema([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestResearchExample(t *testing.T) {
	s, _ := fixture(t)
	root := "../../examples/research"
	prompt, err := SchemaPrompt(root, "experiment", nil)
	if err != nil || !strings.Contains(prompt, "part_of: '[[/projects/") || !strings.Contains(prompt, "topic: '[[/topics/") || !strings.Contains(prompt, "## Valid examples") {
		t.Fatal(prompt, err)
	}
	syncNow(t, s, root)
	ctx := t.Context()
	for tree, anchor := range map[string]string{"projects": "projects/Leaf.md", "subjects": "topics/Caching.md"} {
		req := QueryRequest{Mode: "graph_only", Scope: ScopeSpec{Anchors: []string{anchor}, Direction: "descendants", TreeScope: tree}, IncludeEntities: []string{"experiment"}}
		all, err := s.Query(ctx, root, req, nil)
		if err != nil || len(all.Items) != 2 {
			t.Fatalf("tree %s: %+v %v", tree, all, err)
		}
		req.Where = map[string]any{"status": "active", "priority": map[string]any{"gte": 3}, "confidence": map[string]any{"gte": 0.8}}
		hits, err := s.Query(ctx, root, req, nil)
		if err != nil || len(hits.Items) != 1 || hits.Items[0].Path != "experiments/Cache.md" {
			t.Fatal(hits, err)
		}
	}
}
