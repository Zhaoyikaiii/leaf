package semantic

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wuwei.local/app/internal/dbsql"
	"wuwei.local/app/internal/index"
)

func fixture(t *testing.T, modelDir string) *Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "笔记 #1.db")
	store, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reader, writer := store.Databases()
	s := New(reader, writer, modelDir)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func setText(t *testing.T, s *Service, path string, ordinal int, body string) string {
	t.Helper()
	if _, err := s.writer.Exec("INSERT INTO notes(path,title,content,content_hash,headings) VALUES(?,?,'','','[]') ON CONFLICT(path) DO NOTHING", path, strings.TrimSuffix(path, ".md")); err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	_, err := s.writer.Exec("INSERT OR REPLACE INTO chunks(path,ordinal,heading,content,content_hash) VALUES(?,?,'',?,?)", path, ordinal, body, hash)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestUnavailableDoesNotStartOrSearch(t *testing.T) {
	s := fixture(t, t.TempDir())
	setText(t, s, "a.md", 0, "一段文字")
	st, err := s.Status(t.Context())
	if err != nil || st.Enabled || st.Busy || st.Indexed != 0 || st.Total != 1 {
		t.Fatalf("status=%+v, err=%v", st, err)
	}
	if err := s.Start(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := s.Search(t.Context(), "文字", 10, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context()); !errors.Is(err, sql.ErrConnDone) {
		t.Fatal(err)
	}
}

func TestEditedChunkCannotPublishStaleInference(t *testing.T) {
	s := fixture(t, t.TempDir())
	old := setText(t, s, "a.md", 0, "before")
	setText(t, s, "a.md", 0, "after")
	if err := s.write(t.Context(), []dbsql.MissingVectorsRow{{ContentHash: old}}, [][]float32{{1, 0}}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.reader.QueryRow("SELECT count(*) FROM semantic_vectors").Scan(&count); err != nil || count != 0 {
		t.Fatalf("stored %d stale rows, err=%v", count, err)
	}
}

func TestRankSkipsOutOfScopeVectorsBeforeDecode(t *testing.T) {
	s := fixture(t, t.TempDir())
	for path, blob := range map[string][]byte{"included.md": {0, 0, 128, 63}, "excluded.md": {1}} {
		hash := setText(t, s, path, 0, path)
		_, err := s.writer.Exec("INSERT INTO semantic_vectors(model_key,content_hash,vector) VALUES(?,?,?)", s.model.key, hash, blob)
		if err != nil {
			t.Fatal(err)
		}
	}
	tx, err := s.reader.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	allowed := map[string]bool{"included.md": true, "excluded.md": false}
	for _, large := range []bool{false, true} {
		if large {
			for i := range 256 {
				allowed[fmt.Sprintf("missing-%d.md", i)] = true
			}
		}
		hits, err := s.rank(t.Context(), tx, []float32{1}, 1, allowed)
		if err != nil || len(hits) != 1 || hits[0].path != "included.md" || hits[0].score != 1 {
			t.Fatal(hits, err)
		}
	}
	if _, err := s.rank(t.Context(), tx, []float32{1}, 1, nil); err == nil {
		t.Fatal("unrestricted rank accepted a malformed vector")
	}
}

// Set WUWEI_TEST_BGE_DIR to a local BAAI/bge-small-zh-v1.5 export for offline
// end-to-end validation. No model assets are downloaded by this test.
func TestLocalBGE(t *testing.T) {
	dir := os.Getenv("WUWEI_TEST_BGE_DIR")
	if dir == "" {
		t.Skip("set WUWEI_TEST_BGE_DIR to test a local BGE ONNX export")
	}
	s := fixture(t, dir)
	text := "海豚用回声定位\n  寻找海里的鱼。"
	setText(t, s, "海洋.md", 0, text)
	setText(t, s, "海洋.md", 1, text)
	setText(t, s, "财务.md", 0, "应收账款和季度财务报表。")
	if _, err := s.Search(t.Context(), "海豚", 3, nil); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := s.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	wait := func() {
		for {
			st, err := s.Status(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !st.Busy {
				if st.Error != "" || st.Indexed != st.Total || !st.Enabled {
					t.Fatalf("index status %+v", st)
				}
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	wait()
	hits, err := s.Search(ctx, text, 6, nil)
	if err != nil || len(hits) != 2 || hits[0].Path != "海洋.md" || hits[0].Score < .99 || hits[0].Snippet != "海豚用回声定位 寻找海里的鱼。" {
		t.Fatalf("hits=%+v, err=%v", hits, err)
	}
	scoped, err := s.Search(ctx, text, 1, map[string]bool{"财务.md": true})
	if err != nil || len(scoped) != 1 || scoped[0].Path != "财务.md" {
		t.Fatal(scoped, err)
	}
	var unique int
	if err := s.reader.QueryRow("SELECT count(*) FROM semantic_vectors").Scan(&unique); err != nil || unique != 2 {
		t.Fatalf("distinct inferred content=%d, err=%v", unique, err)
	}
	setText(t, s, "财务.md", 0, "大熊猫生活在竹林。")
	st, err := s.Status(ctx)
	if err != nil || st.Indexed != 2 || st.Total != 3 || st.Busy {
		t.Fatalf("edited status=%+v, err=%v", st, err)
	}
	hits, err = s.Search(ctx, text, 6, nil)
	if err != nil || len(hits) != 1 || hits[0].Path != "海洋.md" {
		t.Fatalf("stale hits=%+v, err=%v", hits, err)
	}
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	wait()
	if err := s.reader.QueryRow("SELECT count(*) FROM semantic_vectors").Scan(&unique); err != nil || unique != 2 {
		t.Fatalf("after cleanup %d, err=%v", unique, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.model.pipeline != nil || s.model.session != nil || s.reader.Ping() != nil {
		t.Fatal("closing the semantic service must release the model and preserve the shared database")
	}
}

func TestSearchReusesEmbeddingButRanksLiveChunks(t *testing.T) {
	s := fixture(t, t.TempDir())
	s.model.key = "test"
	s.embeddings.Put("测试", []float32{1})
	for _, p := range []string{"a.md", "b.md", "c.md"} {
		setText(t, s, p, 0, "unused")
	}
	for i, p := range []string{"c.md", "a.md", "b.md"} {
		h := setText(t, s, p, 1, "excerpt   "+p)
		if err := s.write(t.Context(), []dbsql.MissingVectorsRow{{ContentHash: h}}, [][]float32{{1 - float32(i)/4}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(allowed map[string]bool, want ...string) {
		t.Helper()
		hits, err := s.Search(t.Context(), " 测试 ", 2, allowed)
		if err != nil || len(hits) != len(want) {
			t.Fatal(hits, err)
		}
		for i, h := range hits {
			if h.Path != want[i] || h.Snippet != "excerpt "+h.Path || h.Title != strings.TrimSuffix(h.Path, ".md") {
				t.Fatal(hits)
			}
		}
	}
	check(nil, "c.md", "a.md")
	check(map[string]bool{"a.md": true, "b.md": true}, "a.md", "b.md")
	setText(t, s, "c.md", 1, "changed")
	check(nil, "a.md", "b.md")
}
