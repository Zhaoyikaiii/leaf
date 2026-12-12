package index

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestIgnorePathsAndCaseInsensitiveMetadata(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	const schema = `ignore: {paths: ["templates/**"]}
entities:
  - entity: " MOC "
    match: {frontmatter: {key: " tYpE ", equals: Map}, tag_prefix: "Work"}
relations:
  - name: " Up "
    is_hierarchy: true
`
	write(t, root, schemaFilename, schema)
	write(t, root, "map.md", "---\nType: Map\nTaGs: [Work/One]\nTREE_SCOPE: Design\nUP: '[[Target]]'\n---\n# Map")
	write(t, root, "Target.md", "# Target")
	ignored := []string{"templates/x.md", ".git/x.md", "nested/.obsidian/x.md", "dir/node_modules/x.md"}
	for _, p := range ignored {
		write(t, root, p, "# Hidden")
	}
	syncNow(t, s, root)
	if err := s.SyncPaths(ctx, root, ignored); err != nil {
		t.Fatal(err)
	}
	graph, err := s.Graph(ctx)
	if err != nil || len(graph.Nodes) != 2 {
		t.Fatal(graph, err)
	}
	// Existing caches used a hash of the vault YAML alone. Unchanged
	// Markdown must also pick up the new key matching on its next sync.
	if _, err := s.db.Exec("UPDATE vaults SET schema_hash = ?", digest([]byte(schema))); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE notes SET entity='note', tags='[]' WHERE path='map.md'"); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncPaths(ctx, root, []string{"Target.md"}); err != nil {
		t.Fatal(err)
	}
	n, err := s.Note(ctx, "map.md")
	if err != nil || n.Entity != "moc" || !slices.Equal(n.Tags, []string{"Work/One"}) || len(n.Links) != 1 {
		t.Fatal(n, err)
	}
	link := n.Links[0]
	if !link.IsHierarchy || link.Relation != "up" || link.TreeScope != "Design" || link.Target != "Target.md" || !strings.Contains(link.Snippet, "UP:") {
		t.Fatal(link)
	}
}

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
		if err != nil || n.Title != title || n.Entity != typ {
			t.Fatalf("%s: title %q, type %q, err %v", p, n.Title, n.Entity, err)
		}
		g, err := s.Graph(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range g.Nodes {
			if node.Path == p && node.Title == title && node.Entity == typ {
				return
			}
		}
		t.Fatalf("%s missing or stale in graph: %+v", p, g.Nodes)
	}
	syncNow(t, s, root)
	assertNode(nested, "One", "note")
	config := "entities:\n  - entity: entry\n    match: {path: 'daily/nested/*.md'}\n  - entity: daily\n    match: {path: 'daily/**/*.md'}\n"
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

	write(t, root, schemaFilename, "entities:\n  - entity: typo\n    match: {path: 'broken['}\n")
	write(t, root, nested, "# Edited")
	err := s.SyncPaths(ctx, root, []string{nested, schemaFilename})
	if err == nil || !strings.Contains(err.Error(), schemaFilename) {
		t.Fatalf("expected invalid schema error, got %v", err)
	}
	assertNode(nested, "One", "entry")
	write(t, root, schemaFilename, strings.Replace(config, "entity: entry", "entity: journal", 1))
	syncSchema()
	assertNode(nested, "Edited", "journal")
	if err := os.Remove(filepath.Join(root, schemaFilename)); err != nil {
		t.Fatal(err)
	}
	syncSchema()
	assertNode(nested, "Edited", "note")
	assertNode("daily/two.md", "Two", "note")
}

func TestSchemaRejectsInvalidRelationDeclarations(t *testing.T) {
	for _, tc := range []struct{ config, message string }{
		{"relations: [{name: ' '}]", "empty or duplicate relation name"},
		{"relations: [{name: Uses}, {name: ' uses '}]", "duplicate relation name"},
		{"relations: [{name: uses, from: [note, project]}]", `undeclared entity "project"`},
		{"relations: [{name: uses, to: [false]}]", "expected an entity name"},
		{"relations: [{name: uses, to: {entity: note}}]", "expected an entity name"},
		{"relations: [{keys: [uses], relation: uses}]", "field keys not found"},
		{"entities: [{entity: task}]", "requires an entity and a match condition"},
	} {
		if _, err := compileSchema([]byte(tc.config)); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("schema %q: got %v, expected %q", tc.config, err, tc.message)
		}
	}
}
