package index

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDiagnoseVaultFindingsAndLimit(t *testing.T) {
	s, root := fixture(t)
	for path, content := range map[string]string{
		"Readme.md":    "[[Missing]] [[Twin]] [[Old#Absent]] [outside](../outside.md)",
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
	got, err := s.DiagnoseVault(t.Context(), DiagnoseRequest{})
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
	limited, err := s.DiagnoseVault(t.Context(), DiagnoseRequest{Limit: 1})
	if err != nil || limited.LinkIssues.Total != 4 || len(limited.LinkIssues.Items) != 1 ||
		limited.IsolatedNotes.Total != 3 || len(limited.IsolatedNotes.Items) != 1 {
		t.Fatal(limited, err)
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
