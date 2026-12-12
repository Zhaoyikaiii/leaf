package index

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDiagnoseVaultFindingsAndLimit(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, parentSchema+"  - name: supersedes\nsupersession_relation: supersedes\n")
	for path, content := range map[string]string{
		"Readme.md":    "[[Missing]] [[Twin]] [[Old#Absent]] [outside](../outside.md) [dir](east/) [config](schema.yaml) ![[image.png]] [[manual.pdf]]",
		"Old.md":       "# Old",
		"Former.md":    "[[Old]]",
		"New.md":       "---\nsupersedes: ['[[Old]]', '[[Former]]']\n---",
		"east/Twin.md": "# Eastern",
		"west/Twin.md": "# Western",
		"A.md":         "---\nparent: '[[B]]'\ntree_scope: alpha\n---",
		"B.md":         "---\nparent: '[[A]]'\ntree_scope: alpha\n---",
		"Self.md":      "---\nparent: '[[Self]]'\ntree_scope: beta\n---",
	} {
		write(t, root, path, content)
	}
	syncNow(t, s, root)
	got, err := s.DiagnoseVault(t.Context(), root, DiagnoseRequest{})
	if err != nil || got.GraphRevision != s.GraphRevision() || got.LinkIssues.Total != 4 || got.StaleLinks.Total != 1 {
		t.Fatal(got, err)
	}
	if got.StaleLinks.Items[0].Source != "Readme.md" || got.StaleLinks.Items[0].Target != "Old.md" {
		t.Fatal(got.StaleLinks)
	}
	if got.HierarchyCycles.Total != 2 || got.HierarchyCycles.Items[0].TreeScope != "alpha" ||
		!slices.Equal(got.HierarchyCycles.Items[0].Paths, []string{"A.md", "B.md"}) ||
		!slices.Equal(got.HierarchyCycles.Items[1].Paths, []string{"Self.md"}) {
		t.Fatal(got.HierarchyCycles)
	}
	if got.RelationCycles.Total != 0 || got.RelationCycles.Items == nil {
		t.Fatal(got.RelationCycles)
	}
	limited, err := s.DiagnoseVault(t.Context(), root, DiagnoseRequest{Limit: 1})
	if err != nil || limited.LinkIssues.Total != 4 || len(limited.LinkIssues.Items) != 1 ||
		limited.IsolatedNotes.Total != 3 || len(limited.IsolatedNotes.Items) != 1 {
		t.Fatal(limited, err)
	}
}

func TestDiagnoseVaultRelationCycles(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, "relations:\n  - name: follows\n    acyclic: true\n  - name: visits\n    acyclic: true\n  - name: points_to\n")
	for path, content := range map[string]string{
		"A.md":        "---\nfollows: ['[[C]]', '[[D]]']\ntree_scope: alpha\n---",
		"B.md":        "---\nfollows: '[[A]]'\ntree_scope: beta\n---",
		"C.md":        "---\nfollows: '[[B]]'\n---",
		"D.md":        "---\npoints_to: '[[D]]'\n---\n[[D]]",
		"Research.md": "---\nfollows: '[[Review]]'\n---",
		"Review.md":   "---\nvisits: '[[Research]]'\npoints_to: '[[Missing]]'\n---",
	} {
		write(t, root, path, content)
	}
	syncNow(t, s, root)
	write(t, root, "Self.md", "---\nvisits: '[[Self]]'\n---")
	if err := s.SyncPaths(t.Context(), root, []string{"Self.md"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.DiagnoseVault(t.Context(), root, DiagnoseRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got.RelationCycles.Total != 2 || len(got.RelationCycles.Items) != 2 {
		t.Fatal(got.RelationCycles)
	}
	cycles := map[string][]string{}
	for _, cycle := range got.RelationCycles.Items {
		if len(cycle.Paths) < 2 {
			t.Fatalf("missing closed path: %v", cycle)
		}
		cycles[cycle.Relation] = cycle.Paths
	}
	if !slices.Equal(cycles["follows"], []string{"A.md", "C.md", "B.md", "A.md"}) ||
		!slices.Equal(cycles["visits"], []string{"Self.md", "Self.md"}) {
		t.Fatal(cycles)
	}
	if got.HierarchyCycles.Total != 0 || got.LinkIssues.Total != 1 || got.LinkIssues.Items[0].Status != "missing" {
		t.Fatal(got)
	}

	limited, err := s.DiagnoseVault(t.Context(), root, DiagnoseRequest{Limit: 1})
	if err != nil || limited.RelationCycles.Total != 2 || len(limited.RelationCycles.Items) != 1 ||
		!slices.Equal(limited.RelationCycles.Items[0].Paths, got.RelationCycles.Items[0].Paths) {
		t.Fatal(limited.RelationCycles, err)
	}
}

func TestPackQueryDeduplicatesEvidenceAndHonorsBudget(t *testing.T) {
	e := Evidence{Source: "x.md", Target: "y.md", Origin: "outline.md", Relation: "parent", Snippet: "同一处原文", Direction: "out"}
	items := []QueryItem{
		{Hit: Hit{Path: "x.md", Title: "条目", Snippet: "命中"}, Ancestors: []Ancestor{{Path: "y.md", Title: "父项", Depth: 1}}, Related: []RelatedNote{{Evidence: []Evidence{e}}}},
		{Hit: Hit{Path: "y.md", Title: "父项"}},
	}
	e.Direction = "in"
	items[1].Related = []RelatedNote{{Evidence: []Evidence{e}}}
	query := QueryResult{Mode: "keyword", Items: items}
	got := packQuery(query, 500)
	if got.Truncated || got.Characters != utf8.RuneCountInString(got.Context) ||
		strings.Count(got.Context, "同一处原文") != 1 || !strings.Contains(got.Context, "x.md ← y.md") {
		t.Fatal(got)
	}
	if exact := packQuery(query, got.Characters); exact != got {
		t.Fatalf("exact budget changed the complete result: %+v", exact)
	}
	if short := packQuery(query, got.Characters-1); !short.Truncated || short.Characters != got.Characters-1 {
		t.Fatalf("missing truncation at the budget boundary: %+v", short)
	}
	for _, budget := range []int{1, 12, 28} {
		got := packQuery(query, budget)
		if !got.Truncated || got.Characters != budget || !utf8.ValidString(got.Context) || utf8.RuneCountInString(got.Context) != budget {
			t.Fatal(got)
		}
	}
}
