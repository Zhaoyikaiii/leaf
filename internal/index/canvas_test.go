package index

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"wuwei.local/app/examples"
)

func TestWorkspacePreset(t *testing.T) {
	// 新用户可以直接保存含有插件字段和未来链接的草稿，模板创建仍会检查必要的归属关系。
	for _, tc := range []struct{ path, status string }{
		{"projects/wuwei-onboarding/tasks/draft.md", "todo"},
		{"projects/wuwei-onboarding/tasks/current.md", "in_progress"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			s, root := fixture(t)
			ctx := t.Context()
			sample, err := fs.Sub(examples.Workspace, "Workspace")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.CopyFS(root, sample); err != nil {
				t.Fatal(err)
			}
			syncNow(t, s, root)
			content := "---\nauthor: Lee\n---\n# 想法\n\n[[以后补写]]"
			if _, err := s.CreateNote(ctx, root, CreateRequest{Path: "notes/Idea.md", Content: &content}); err != nil {
				t.Fatal(err)
			}
			issues, err := Lint(ctx, root)
			if err != nil || len(issues) != 1 || issues[0].Code != "link" {
				t.Fatal(issues, err)
			}
			parent, err := s.Note(ctx, "projects/wuwei-onboarding/README.md")
			if err != nil {
				t.Fatal(err)
			}
			req := CanvasNoteRequest{Path: tc.path, Entity: "task", Source: parent.Path, ExpectedHash: parent.ContentHash, Relation: "belongs_to", Reverse: true}
			if tc.status != "todo" {
				req.Properties = map[string]string{"status": tc.status}
			}
			if _, err := s.CreateCanvasNote(ctx, root, req); err != nil {
				t.Fatal(err)
			}
			syncNow(t, s, root)
			n, err := s.Note(ctx, tc.path)
			if err != nil || n.Entity != "task" || n.Properties["status"] != tc.status || len(n.Links) != 1 || n.Links[0].Target != parent.Path || !n.Links[0].IsHierarchy {
				t.Fatal(n, err)
			}
			results, err := s.Query(ctx, root, QueryRequest{Mode: "graph_only", Scope: ScopeSpec{Anchors: []string{parent.Path}, Direction: "descendants"}, IncludeEntities: []string{"task"}, Where: map[string]any{"status": tc.status}}, nil)
			if err != nil || !slices.ContainsFunc(results.Items, func(i QueryItem) bool { return i.Path == tc.path }) {
				t.Fatal(results, err)
			}
		})
	}
}

func TestCanvasRelatedNotes(t *testing.T) {
	for _, tc := range []struct {
		relation string
		reverse  bool
		want     string
	}{
		{"links_to", false, "\r\n\r\n[[/New/A.md]]\r\n"},
		{"links_to", true, "\n\n[[/Old/A.md]]\n"},
		{"depends_on", false, "\r\n\r\ndepends_on:: [[/New/A.md]]\r\n"},
		{"自定义", true, "自定义: \"[[/Old/A.md]]\""},
	} {
		t.Run(tc.want, func(t *testing.T) {
			s, root := fixture(t)
			ctx := t.Context()
			const source = "\uFEFF---\r\n# keep\r\ntags: [old]\r\n---\r\n# Existing"
			write(t, root, "Old/A.md", source)
			syncNow(t, s, root)
			req := CanvasNoteRequest{Path: "New/A.md", Source: "Old/A.md", ExpectedHash: digest([]byte(source)), Relation: tc.relation, Reverse: tc.reverse}
			res, err := s.CreateCanvasNote(ctx, root, req)
			if err != nil || res.Path != req.Path || !res.Updated {
				t.Fatal(res, err)
			}
			syncNow(t, s, root)
			original, err := s.Note(ctx, req.Source)
			if err != nil || !strings.HasPrefix(original.Content, source) || tc.reverse && original.Content != source {
				t.Fatal(original, err)
			}
			created, err := s.Note(ctx, req.Path)
			if err != nil || created.ContentHash != res.ContentHash {
				t.Fatal(created, err)
			}
			from, to := original, created
			if tc.reverse {
				from, to = to, from
			}
			if !strings.Contains(from.Content, tc.want) || len(from.Links) != 1 || from.Links[0].Target != to.Path || from.Links[0].Relation != tc.relation || len(to.Links) != 0 {
				t.Fatal(from, to)
			}
		})
	}
}

func TestCanvasTemplateAndStrictPair(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "schema.yaml", `lint: {enforce: true}
entities:
  - entity: child
    match: {path: "Children/**"}
    required_keys: [parent]
    protected_blocks: {guide: Do not change}
relations:
  - name: parent
    from: child
    to: note
    is_hierarchy: true
  - name: depends_on
`)
	write(t, root, "Parent.md", "# Parent")
	syncNow(t, s, root)
	ctx := t.Context()
	req := CanvasNoteRequest{Path: "Children/Child.md", Source: "Parent.md", ExpectedHash: digest([]byte("# Parent")), Relation: "parent", Entity: "child", Reverse: true}
	if _, err := s.CreateCanvasNote(ctx, root, req); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	n, err := s.Note(ctx, req.Path)
	if err != nil || n.Entity != "child" || !strings.Contains(n.Content, "Do not change") || len(n.Links) != 1 || n.Links[0].Target != req.Source || !n.Links[0].IsHierarchy {
		t.Fatal(n, err)
	}
	req.Path, req.Entity, req.Reverse = "Other.md", "", false
	if _, err := s.CreateCanvasNote(ctx, root, req); !errors.Is(err, ErrInvalidEdit) {
		t.Fatal(err)
	}
	req.Relation = "unknown"
	if _, err := s.CreateCanvasNote(ctx, root, req); err == nil {
		t.Fatal("strict lint accepted undeclared relation")
	}
	req.Relation = "depends_on"
	if _, err := s.CreateCanvasNote(ctx, root, req); err != nil {
		t.Fatal(err)
	}
	if issues, err := Lint(ctx, root); err != nil || len(issues) > 0 {
		t.Fatal(issues, err)
	}
}

func TestCanvasCreationFailuresKeepSource(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, "Source.md", "body")
	write(t, root, "Exists.md", "existing")
	syncNow(t, s, root)
	req := CanvasNoteRequest{Source: "Source.md", Path: "New.md", Relation: "links_to", ExpectedHash: digest([]byte("wrong"))}
	if _, err := s.CreateCanvasNote(ctx, root, req); err == nil {
		t.Fatal("stale hash accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "New.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	req.ExpectedHash = digest([]byte("body"))
	for _, p := range []string{"Exists.md", "../New.md", "Bad#Link.md", ".trash/New.md", "Source.md/New.md"} {
		req.Path = p
		if _, err := s.CreateCanvasNote(ctx, root, req); err == nil {
			t.Fatal("unexpected create", p)
		}
		raw, err := os.ReadFile(filepath.Join(root, req.Source))
		if err != nil || string(raw) != "body" {
			t.Fatal(p, string(raw), err)
		}
	}
}

func TestCanvasNoteWithBody(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, "Source.md", "# Source\n")
	syncNow(t, s, root)

	req := CanvasNoteRequest{
		Path: "Source - AI解释.md",
		Properties: map[string]string{
			"kind":    "ai_explanation",
			"author":  "Wuwei AI",
			"created": "2026-12-12",
		},
		Body:         "## 核心结论\n\n```mermaid\ngraph LR\nA-->B\n```",
		Source:       "Source.md",
		ExpectedHash: digest([]byte("# Source\n")),
		Relation:     "ai_explains",
		Reverse:      true,
	}
	res, err := s.CreateCanvasNote(ctx, root, req)
	if err != nil || !res.Updated {
		t.Fatal(res, err)
	}
	syncNow(t, s, root)
	note, err := s.Note(ctx, req.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(note.Content, "ai_explains:") ||
		!strings.Contains(note.Content, "[[/Source.md]]") ||
		!strings.Contains(note.Content, "kind: ai_explanation") ||
		!strings.Contains(note.Content, "author: Wuwei AI") ||
		!strings.Contains(note.Content, "```mermaid") {
		t.Fatalf("unexpected note content:\n%s", note.Content)
	}
	if len(note.Links) != 1 || note.Links[0].Target != "Source.md" || note.Links[0].Relation != "ai_explains" {
		t.Fatalf("unexpected note links: %+v", note.Links)
	}

	standalone := CanvasNoteRequest{
		Path:       "Standalone.md",
		Properties: map[string]string{"kind": "ai_explanation"},
		Body:       "Standalone AI summary",
	}
	if _, err := s.CreateCanvasNote(ctx, root, standalone); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	n2, err := s.Note(ctx, "Standalone.md")
	if err != nil || !strings.Contains(n2.Content, "Standalone AI summary") || !strings.Contains(n2.Content, "kind: ai_explanation") {
		t.Fatal(n2, err)
	}
}

func TestCanvasEntityValidatesFinalBody(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "schema.yaml", `lint: {enforce: false}
entities:
  - entity: child
    match: {path: "Children/**"}
    required_keys: [owner]
`)
	syncNow(t, s, root)
	req := CanvasNoteRequest{Entity: "child", Path: "Children/Brief.md", Body: "Generated text"}
	assertRejected := func() {
		t.Helper()
		if _, err := s.CreateCanvasNote(t.Context(), root, req); err == nil {
			t.Fatal("invalid entity was written")
		}
		if _, err := os.Stat(filepath.Join(root, req.Path)); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	assertRejected()
	req.Properties = map[string]string{"owner": "Wuwei"}
	req.Body = "[[Missing]]"
	assertRejected()
	req.Body = "Generated text"
	if _, err := s.CreateCanvasNote(t.Context(), root, req); err != nil {
		t.Fatal(err)
	}
}

func TestCanvasPlainNoteUsesScopedScalarTypes(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "schema.yaml", "lint: {enforce: true}\nproperties:\n  status: {type: boolean}\n")
	write(t, root, "docs/schema.yaml", "properties:\n  priority: {type: integer}\n")
	write(t, root, "Source.md", "# Source\n")
	syncNow(t, s, root)
	for _, req := range []CanvasNoteRequest{
		{Path: "docs/Standalone.md"},
		{Path: "docs/Related.md", Source: "Source.md", Relation: "links_to", Reverse: true, ExpectedHash: digest([]byte("# Source\n"))},
	} {
		req.Properties = map[string]string{"status": "false", "priority": "4"}
		req.Body = "Summary"
		if _, err := s.CreateCanvasNote(t.Context(), root, req); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(root, req.Path))
		if err != nil || !strings.Contains(string(raw), "status: false") || !strings.Contains(string(raw), "priority: 4") {
			t.Fatalf("%s: %v", raw, err)
		}
	}
}
