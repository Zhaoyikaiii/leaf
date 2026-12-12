package index

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStrictArchiveValidatesMoveBeforeTouchingDisk(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "lint: {enforce: true}\n")
	write(t, root, "Start.md", "[[/Research.md]]")
	write(t, root, "Research.md", "# Research")
	syncNow(t, s, root)
	req := ArchiveRequest{Path: "Research.md", Destination: "archive/Research.md", ExpectedHash: digest([]byte("# Research"))}
	var rejected *LintError
	if _, err := s.ArchiveNote(ctx, root, req); !errors.As(err, &rejected) || len(rejected.Issues) != 1 || rejected.Issues[0].Path != "Start.md" {
		t.Fatalf("missing broken backlink: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "archive")); !errors.Is(err, os.ErrNotExist) || readTestNote(t, root, "Research.md") != "# Research" {
		t.Fatalf("rejected archive changed the vault: %v", err)
	}
	write(t, root, "Start.md", "[[Research]]")
	if _, err := s.ArchiveNote(ctx, root, req); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	got, err := s.Note(ctx, "Start.md")
	if err != nil || got.Links[0].Target != req.Destination {
		t.Fatal(got, err)
	}
}

func TestLintHierarchiesAreScopedAndIncludeMixedRelations(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, `relations:
  - {name: parent, is_hierarchy: true}
  - {name: part_of, is_hierarchy: true}
hierarchies:
  - {name: views, source: indented_list}
`)
	write(t, root, "A.md", "# A")
	write(t, root, "B.md", "# B")
	write(t, root, "First.md", "- [[A]]\n  - [[B]]")
	write(t, root, "Second.md", "- [[B]]\n  - [[A]]")
	if findings, err := Lint(ctx, root); err != nil || len(findings) != 0 {
		t.Errorf("independent outlines: %v %v", findings, err)
	}
	write(t, root, "Second.md", "# Empty")
	write(t, root, "A.md", "---\npart_of: '[[B]]'\ntree_scope: moc:First.md\n---\n# A")
	syncNow(t, s, root)
	got, err := s.DiagnoseVault(ctx, root, DiagnoseRequest{})
	if err != nil || got.HierarchyCycles.Total != 1 {
		t.Fatal(got, err)
	}
	findings, err := Lint(ctx, root)
	if err != nil || len(findings) != 1 || findings[0].Code != "cycle" || !strings.Contains(findings[0].Message, "moc:First.md") {
		t.Fatal(findings, err)
	}
}

func TestLintImplicitOutlineAndExplicitGlobalCycle(t *testing.T) {
	_, root := fixture(t)
	write(t, root, schemaFilename, `relations:
  - {name: follows, acyclic: true}
hierarchies:
  - {name: views, source: indented_list}
`)
	write(t, root, "A.md", "---\ntree_scope: a\nfollows: '[[B]]'\n---")
	write(t, root, "B.md", "---\ntree_scope: b\nfollows: '[[A]]'\n---")
	write(t, root, "Map.md", "- [[A]]\n  - [[B]]\n    - [[A]]")
	issues, err := Lint(t.Context(), root)
	if err != nil || len(issues) != 2 || issues[0].Path != "A.md" || issues[1].Path != "Map.md" {
		t.Fatal(issues, err)
	}
}

func TestRelationScopeOverridesNoteScope(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, `relations:
  - {name: part_of, is_hierarchy: true, tree_scope: project}
  - {name: topic, is_hierarchy: true, tree_scope: subject}
  - {name: under, is_hierarchy: true}
`)
	write(t, root, "X.md", "---\ntree_scope: personal\npart_of: '[[A]]'\n---\ntopic:: [[B]]\nunder:: [[C]]")
	for _, name := range []string{"A", "B", "C"} {
		write(t, root, name+".md", "# "+name)
	}
	syncNow(t, s, root)
	for scope, want := range map[string]string{"project": "A.md", "subject": "B.md", "personal": "C.md"} {
		paths, err := s.ResolveScope(ScopeSpec{Anchors: []string{"X.md"}, Direction: "ancestors", TreeScope: scope})
		if err != nil || len(paths) != 1 || paths[want] != 1 {
			t.Fatalf("%s: %v %v", scope, paths, err)
		}
	}
}

func TestStrictArchiveProtectsMarkdownAndResolvedTargets(t *testing.T) {
	for _, test := range []struct{ name, src, ref string }{
		{"markdown backlink", "# Report", "[source](work/Report.md)"},
		{"redirected relative link", "[data](Data.md)", "# Reader"},
		{"redirected wiki link", "[[./Data.md]]", "# Reader"},
		{"embedded note", "# Report", "![[/work/Report.md]]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, root := fixture(t)
			write(t, root, schemaFilename, "lint: {enforce: true}\n")
			write(t, root, "reader.md", test.ref)
			write(t, root, "work/Report.md", test.src)
			write(t, root, "work/Data.md", "# Inputs")
			write(t, root, "archive/Data.md", "# Unrelated")
			syncNow(t, s, root)
			req := ArchiveRequest{Path: "work/Report.md", Destination: "archive/Report.md", ExpectedHash: digest([]byte(test.src))}
			var lint *LintError
			if _, err := s.ArchiveNote(t.Context(), root, req); !errors.As(err, &lint) || len(lint.Issues) != 1 || lint.Issues[0].Code != "link" {
				t.Fatal(err)
			}
		})
	}
}
