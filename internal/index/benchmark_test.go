package index

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	// The application passes a service even when a query needs no vectors.
	vectors := &stubVectors{}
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
				r, err := s.Query(b.Context(), root, tc.req(i), vectors)
				if err != nil || len(r.Items) != tc.want {
					b.Fatalf("got %d items, want %d, err %v", len(r.Items), tc.want, err)
				}
				i = (i + 997) % 10000
			}
		})
	}
}

// BenchmarkEditAndQuery measures the first lookup after an edit, including
// invalidation of the previous result. Setup and initial indexing are untimed.
func BenchmarkEditAndQuery(b *testing.B) {
	const count = 50000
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
	name := func(i int) string { return fmt.Sprintf("group%03d/%05d.md", i/250, i) }
	body := strings.Repeat("测试缓存和索引。Text search and retrieval. ", 24)
	note := func(i int) string {
		return fmt.Sprintf("---\ntags: [tasks, t%d]\npriority: %d\n---\n# Report %05d\n\n%d\n\n%s\n\nReference ID-%05d. [[%05d]]\n", i%20, i%7, i, i, body, i, (i+1)%count)
	}
	put(schemaFilename, "properties: {priority: {type: integer}}\n")
	for i := range count {
		if i%250 == 0 {
			if err := os.Mkdir(filepath.Join(root, filepath.Dir(name(i))), 0755); err != nil {
				b.Fatal(err)
			}
		}
		put(name(i), note(i))
	}
	if err := s.Sync(b.Context(), root); err != nil {
		b.Fatal(err)
	}
	v := &stubVectors{}
	var syncTime, keywordTime, grepTime time.Duration
	i := 0
	for b.Loop() {
		n := i * 1999 % count
		p := name(n)
		q := fmt.Sprintf("change-marker-%05d", i)
		put(p, note(n)+q+"\n")
		start := time.Now()
		if err := s.SyncPaths(b.Context(), root, []string{p}); err != nil {
			b.Fatal(err)
		}
		syncTime += time.Since(start)
		for _, mode := range []string{"keyword", "grep"} {
			start = time.Now()
			res, err := s.Query(b.Context(), root, QueryRequest{Mode: mode, Q: q}, v)
			if err != nil || len(res.Items) != 1 || res.Items[0].Path != p {
				b.Fatalf("%s %q returned %d hits, error %v", mode, q, len(res.Items), err)
			}
			if mode == "keyword" {
				keywordTime += time.Since(start)
			} else {
				grepTime += time.Since(start)
			}
		}
		i++
	}
	b.ReportMetric(float64(syncTime.Microseconds())/float64(b.N), "sync-µs/op")
	b.ReportMetric(float64(keywordTime.Microseconds())/float64(b.N), "keyword-µs/op")
	b.ReportMetric(float64(grepTime.Microseconds())/float64(b.N), "grep-µs/op")
}
