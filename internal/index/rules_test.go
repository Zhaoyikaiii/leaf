package index

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeRulesReclassifyUnchangedFiles(t *testing.T) {
	s, root := fixture(t)
	ctx := context.Background()
	const nested = "daily/nested/one.md"
	write(t, root, nested, "# One")
	write(t, root, "daily/two.md", "# Two")
	write(t, root, "daily/override.md", "---\nkind: note\n---\n# Override")
	assertNode := func(p, title, typ string) {
		t.Helper()
		n, err := s.Note(ctx, p)
		if err != nil || n.Title != title || n.NodeType != typ {
			t.Fatalf("%s: title %q, type %q, err %v", p, n.Title, n.NodeType, err)
		}
		g, err := s.Graph(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range g.Nodes {
			if node.Path == p && node.Title == title && node.NodeType == typ {
				return
			}
		}
		t.Fatalf("%s missing or stale in graph: %+v", p, g.Nodes)
	}
	syncNow(t, s, root)
	assertNode(nested, "One", "note")
	config := "node_types:\n  - type: entry\n    match: {path: 'daily/nested/*.md'}\n  - type: daily\n    match: {path: 'daily/**/*.md'}\n"
	write(t, root, schemaFilename, config)
	syncSchema := func() {
		t.Helper()
		if err := s.SyncPaths(ctx, root, []string{schemaFilename}); err != nil {
			t.Fatal(err)
		}
	}
	syncSchema()
	assertNode(nested, "One", "entry")
	assertNode("daily/two.md", "Two", "daily")
	assertNode("daily/override.md", "Override", "daily")

	write(t, root, schemaFilename, "node_types:\n  - type: typo\n    match: {path: 'broken['}\n")
	write(t, root, nested, "# Edited")
	err := s.SyncPaths(ctx, root, []string{nested, schemaFilename})
	if err == nil || !strings.Contains(err.Error(), schemaFilename) {
		t.Fatalf("expected invalid schema error, got %v", err)
	}
	assertNode(nested, "One", "entry")
	write(t, root, schemaFilename, strings.Replace(config, "type: entry", "type: journal", 1))
	syncSchema()
	assertNode(nested, "Edited", "journal")
	if err := os.Remove(filepath.Join(root, schemaFilename)); err != nil {
		t.Fatal(err)
	}
	syncSchema()
	assertNode(nested, "Edited", "note")
	assertNode("daily/two.md", "Two", "note")
}
