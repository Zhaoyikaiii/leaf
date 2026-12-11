package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestPropertyLinksAndScopedAncestors(t *testing.T) {
	store, root := fixture(t)
	ctx := context.Background()
	write(t, root, schemaFilename, "node_types:\n  - type: leaf\n    match: {frontmatter: {key: node_type, equals: leaf}}\n")
	write(t, root, "leaf.md", "---\nkind: task\ntype: work\nnode_type: leaf\nparent: ['[[P1#Heading|First]]', '[[Other]]']\nrelated: '[[missing]]'\ntree_scope: work\ncomment: free text\n---\n# Leaf\n\n[[Other]]")
	for i := 1; i <= 7; i++ {
		write(t, root, fmt.Sprintf("P%d.md", i), fmt.Sprintf("---\ntree_scope: work\nparent: '[[P%d]]'\n---\n# P%d\n## Heading", i+1, i))
	}
	write(t, root, "Other.md", "---\ntree_scope: personal\nparent: ['[[leaf]]', '[[P1]]', '[[Shared]]']\n---\n# Other")
	write(t, root, "Shared.md", "# Shared")
	syncNow(t, store, root)
	n, err := store.Note(ctx, "leaf.md")
	if err != nil || n.NodeType != "leaf" || n.Title != "Leaf" || len(n.Links) != 4 {
		t.Fatal(n, err)
	}
	parent := n.Links[0]
	if parent.Kind != "property" || parent.Relation != "parent" || parent.TreeScope != "work" ||
		parent.Label != "First" || parent.Raw != "P1#Heading" || parent.Target != "P1.md" || parent.TargetLine != 6 {
		t.Fatal(parent)
	}
	if n.Links[2].Status != "missing" || n.Links[2].Relation != "related" || n.Links[3].Relation != "links_to" || n.Links[3].TreeScope != "" {
		t.Fatal(n.Links)
	}
	want := []Ancestor{{"P6.md", "P6", 6}, {"P5.md", "P5", 5}, {"P4.md", "P4", 4}, {"P3.md", "P3", 3}, {"P2.md", "P2", 2}, {"Other.md", "Other", 1}, {"P1.md", "P1", 1}}
	items, err := store.Ancestors(ctx, "leaf.md", "work", EdgeFilter{})
	if err != nil || !slices.Equal(items, want) {
		t.Fatal(items, err)
	}
	items, err = store.Ancestors(ctx, "leaf.md", "", EdgeFilter{})
	want = slices.Insert(want, 5, Ancestor{"Shared.md", "Shared", 2})
	if err != nil || !slices.Equal(items, want) {
		t.Fatal(items, err)
	}
	empty, err := store.Ancestors(ctx, "leaf.md", "personal", EdgeFilter{})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
	if _, err = store.Ancestors(ctx, "missing.md", "", EdgeFilter{}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
}

func TestLiteralSearchAndSnippets(t *testing.T) {
	store, root := fixture(t)
	ctx := context.Background()
	write(t, root, "title.md", "---\ninternal: private metadata\n---\n# Needle\n")
	write(t, root, "body.md", "# Body\n\nquoted \"needle\" and metadata")
	syncNow(t, store, root)
	for _, q := range []string{"needle", "ne"} {
		hits, err := store.keyword(ctx, q, 1, sql.NullString{})
		if err != nil || len(hits) != 1 || hits[0].Path != "title.md" || hits[0].Snippet != "# Needle" {
			t.Fatal(hits, err)
		}
	}
	hits, err := store.keyword(ctx, "\"needle\"", 10, sql.NullString{})
	if err != nil || len(hits) != 1 || hits[0].Path != "body.md" {
		t.Fatal(hits, err)
	}
}
