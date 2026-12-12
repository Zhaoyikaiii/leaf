package index

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkQuery includes candidate selection, ranking and snippets. Build a
// real on-disk index outside the timer. Rotate inputs to exercise new searches.
func BenchmarkQuery(b *testing.B) {
	root := b.TempDir()
	s, err := Open(filepath.Join(b.TempDir(), "index.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	put := func(name, content string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0644); err != nil {
			b.Fatal(err)
		}
	}
	put(schemaFilename, "properties:\n  priority: {type: integer}\n  status: {type: string}\n")
	for i := range 10000 {
		name := fmt.Sprintf("group%02d", i/200)
		if i%200 == 0 {
			if err := os.Mkdir(filepath.Join(root, name), 0755); err != nil {
				b.Fatal(err)
			}
		}
		put(fmt.Sprintf("%s/%05d.md", name, i), fmt.Sprintf(`---
tags: [project, t%d]
priority: %d
status: %s
---
# Report %05d
测试缓存和索引。Text search and retrieval. Reference ID-%05d.
`, i%20, i%7, []string{"active", "draft", "closed"}[i%3], i, i))
	}
	if err := s.Sync(b.Context(), root); err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		req  func(int) QueryRequest
		want int
	}{
		{"Graph", func(int) QueryRequest { return QueryRequest{Mode: "graph_only"} }, 25},
		{"Anchor", func(i int) QueryRequest {
			return QueryRequest{Mode: "graph_only", Scope: ScopeSpec{Anchors: []string{fmt.Sprintf("group%02d/%05d.md", i/200, i)}}}
		}, 1},
		{"Tags", func(i int) QueryRequest {
			return QueryRequest{Mode: "graph_only", Tags: []string{"project", fmt.Sprintf("#t%d", i%20)}}
		}, 25},
		{"Where", func(i int) QueryRequest {
			return QueryRequest{Mode: "graph_only", Where: map[string]any{"status": "active", "priority": map[string]any{"gte": i % 7}}}
		}, 25},
		{"RepeatedShort", func(int) QueryRequest { return QueryRequest{Mode: "keyword", Q: "缓存"} }, 25},
		{"RepeatedPhrase", func(int) QueryRequest { return QueryRequest{Mode: "keyword", Q: "text search"} }, 25},
		{"Unique", func(i int) QueryRequest { return QueryRequest{Mode: "keyword", Q: fmt.Sprintf("ID-%05d", i)} }, 1},
		{"Scoped", func(i int) QueryRequest {
			q := []string{"retrieval", "Reference", "Report", "索引。Text"}[(i/50)%4]
			return QueryRequest{Mode: "keyword", Q: q, Scope: ScopeSpec{Folder: fmt.Sprintf("group%02d", i%50)}}
		}, 25},
		{"GrepRare", func(i int) QueryRequest { return QueryRequest{Mode: "grep", Q: fmt.Sprintf("ID-%05d", i)} }, 1},
		{"GrepCommon", func(int) QueryRequest { return QueryRequest{Mode: "grep", Q: "retrieval"} }, 25},
	} {
		b.Run(tc.name, func(b *testing.B) {
			i := 0
			for b.Loop() {
				r, err := s.Query(b.Context(), root, tc.req(i), nil)
				if err != nil || len(r.Items) != tc.want {
					b.Fatalf("got %d items, want %d, err %v", len(r.Items), tc.want, err)
				}
				i = (i + 997) % 10000
			}
		})
	}
}
