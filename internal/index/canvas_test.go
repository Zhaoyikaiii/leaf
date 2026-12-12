package index

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
