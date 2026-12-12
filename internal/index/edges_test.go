package index

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

func TestNamedHierarchyFilters(t *testing.T) {
	root, cache := t.TempDir(), filepath.Join(t.TempDir(), "index.sqlite")
	s, err := Open(cache)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const schema = `entities:
  - entity: moc
    match: {path: "Map.md"}
relations:
  - name: parent
    is_hierarchy: true
hierarchies:
  - name: release_outline
    source: indented_list
    only_in_entities: [moc]
  - name: planning_outline
    source: indented_list
    only_in_entities: [moc]
  - name: workspace
    source: filesystem_path
`
	write(t, root, schemaFilename, schema)
	write(t, root, "Map.md", "- [[Parent]]\n  - [[Child]] review context")
	write(t, root, "Parent.md", "# Parent\n\n[[Child]]")
	write(t, root, "projects/Child.md", "---\nparent: ['[[Parent]]', '[[Extra]]']\n---\n# Child")
	write(t, root, "Extra.md", "# Extra")
	syncNow(t, s, root)
	filter := EdgeFilter{
		IncludeRelations:   []string{"parent", "depends_on"},
		IncludeHierarchies: []string{"release_outline", "planning_outline"},
		ExcludeHierarchies: []string{"planning_outline"},
	}
	ctx := t.Context()
	graph, err := s.InspectGraph(ctx, GraphRequest{Center: "Parent.md", Hops: 2, Limit: 20, EdgeFilter: filter})
	if err != nil || len(graph.Nodes) != 2 || len(graph.Edges) != 1 {
		t.Fatal(graph, err)
	}
	edge := graph.Edges[0]
	if edge.Hierarchy != "release_outline" || edge.Source != "projects/Child.md" || edge.Target != "Parent.md" || edge.TreeScope != "moc:Map.md" {
		t.Fatal(edge)
	}
	page, err := s.Neighbors(ctx, "Parent.md", 0, 20, filter)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Direction != "in" {
		t.Fatal(page, err)
	}
	wantChild := map[string]int{"projects/Child.md": 1}
	scope := ScopeSpec{Anchors: []string{"Parent.md"}, Direction: "descendants", EdgeFilter: filter}
	if result, err := s.ResolveScope(scope); err != nil || !maps.Equal(result, wantChild) {
		t.Fatal(result, err)
	}
	req := QueryRequest{Mode: "graph_only", Scope: scope}
	req.Enrich.Ancestors, req.Enrich.Related = true, 1
	result, err := s.Query(ctx, root, req, nil)
	if err != nil || len(result.Items) != 1 || len(result.Items[0].Ancestors) != 1 || len(result.Items[0].Related) != 1 {
		t.Fatal(result, err)
	}
	item := result.Items[0]
	evidence := item.Related[0].Evidence
	if item.Ancestors[0].Path != "Parent.md" || len(evidence) != 1 || evidence[0].Hierarchy != "release_outline" {
		t.Fatal(item)
	}
	req.Enrich.Relations = []string{"links_to"}
	result, err = s.Query(ctx, root, req, nil)
	if err != nil || len(result.Items) != 1 || len(result.Items[0].Related) != 0 {
		t.Fatal(result, err)
	}
	nonHierarchy := false
	graph, err = s.InspectGraph(ctx, GraphRequest{EdgeFilter: EdgeFilter{
		ExcludeRelations: []string{"links_to"}, IsHierarchy: &nonHierarchy,
	}})
	if err != nil || len(graph.Nodes) != 4 || len(graph.Edges) != 0 {
		t.Fatal(graph, err)
	}
	onlyProperties := EdgeFilter{IncludeRelations: []string{"parent"}, ExcludeHierarchies: []string{"release_outline", "planning_outline"}}
	graph, err = s.InspectGraph(ctx, GraphRequest{EdgeFilter: onlyProperties})
	if err != nil || len(graph.Edges) != 2 || graph.Edges[0].Hierarchy != "" || graph.Edges[1].Hierarchy != "" {
		t.Fatal(graph, err)
	}

	reopened, err := Open(cache)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	dirScope := ScopeSpec{Anchors: []string{"projects"}, Direction: "descendants", TreeScope: "workspace",
		EdgeFilter: EdgeFilter{IncludeHierarchies: []string{"workspace"}}}
	if result, err := reopened.ResolveScope(dirScope); err != nil || !maps.Equal(result, wantChild) {
		t.Fatal(result, err)
	}
	dirScope.ExcludeHierarchies = []string{"workspace"}
	if result, err := reopened.ResolveScope(dirScope); err != nil || len(result) != 0 {
		t.Fatal(result, err)
	}
	graph, err = reopened.InspectGraph(ctx, GraphRequest{Center: "Parent.md", Hops: 2, Limit: 20, EdgeFilter: filter})
	if err != nil || len(graph.Edges) != 1 || graph.Edges[0] != edge {
		t.Fatal(graph, err)
	}
	write(t, root, schemaFilename, strings.Replace(schema, "release_outline", "published_outline", 1))
	synced, err := reopened.Reconcile(ctx, root, []string{schemaFilename})
	if err != nil || !synced.TopologyChanged || synced.ChunksChanged {
		t.Fatal(synced, err)
	}
	graph, err = reopened.InspectGraph(ctx, GraphRequest{
		Center: "Parent.md", Hops: 1, Limit: 20, EdgeFilter: EdgeFilter{IncludeHierarchies: []string{"published_outline"}},
	})
	if err != nil || len(graph.Edges) != 1 || graph.Edges[0].Hierarchy != "published_outline" {
		t.Fatal(graph, err)
	}
}

func TestHierarchyRuleValidation(t *testing.T) {
	for _, raw := range []string{
		"hierarchies: [{name: broken, source: unknown}]",
		"hierarchies: [{source: indented_list}]",
		"hierarchies: [{name: tree, source: indented_list}, {name: tree, source: filesystem_path}]",
	} {
		if _, err := compileSchema([]byte(raw)); err == nil {
			t.Fatalf("accepted invalid schema %s", raw)
		}
	}
}
