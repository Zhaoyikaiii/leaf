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

	"leaf.local/app/internal/index"
)

func fixture(t *testing.T, modelDir string) *Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "笔记 #1.db")
	store, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s, err := New(path, modelDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func setText(t *testing.T, s *Service, path string, ordinal int, body string) string {
	t.Helper()
	if _, err := s.db.Exec("INSERT INTO notes(path,title,content,content_hash,headings) VALUES(?,?,'','','[]') ON CONFLICT(path) DO NOTHING", path, strings.TrimSuffix(path, ".md")); err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	_, err := s.db.Exec("INSERT OR REPLACE INTO chunks(path,ordinal,heading,content,content_hash) VALUES(?,?,'',?,?)", path, ordinal, body, hash)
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
	if _, err := s.Search(t.Context(), "文字", 10); !errors.Is(err, ErrUnavailable) {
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
	if err := s.write(t.Context(), []pendingChunk{{hash: old}}, [][]float32{{1, 0}}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM semantic_vectors").Scan(&count); err != nil || count != 0 {
		t.Fatalf("stored %d stale rows, err=%v", count, err)
	}
}

// Set LEAF_TEST_BGE_DIR to a local BAAI/bge-small-zh-v1.5 export for offline
// end-to-end validation. No model assets are downloaded by this test.
func TestLocalBGE(t *testing.T) {
	dir := os.Getenv("LEAF_TEST_BGE_DIR")
	if dir == "" {
		t.Skip("set LEAF_TEST_BGE_DIR to test a local BGE ONNX export")
	}
	s := fixture(t, dir)
	text := "海豚用回声定位寻找海里的鱼。"
	setText(t, s, "海洋.md", 0, text)
	setText(t, s, "海洋.md", 1, text)
	setText(t, s, "财务.md", 0, "应收账款和季度财务报表。")
	if _, err := s.Search(t.Context(), "海豚", 3); !errors.Is(err, ErrNotReady) {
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
	hits, err := s.Search(ctx, text, 6)
	if err != nil || len(hits) != 2 || hits[0].Path != "海洋.md" || hits[0].Score < .99 || hits[0].Snippet != text {
		t.Fatalf("hits=%+v, err=%v", hits, err)
	}
	var unique int
	if err := s.db.QueryRow("SELECT count(*) FROM semantic_vectors").Scan(&unique); err != nil || unique != 2 {
		t.Fatalf("distinct inferred content=%d, err=%v", unique, err)
	}
	setText(t, s, "财务.md", 0, "大熊猫生活在竹林。")
	st, err := s.Status(ctx)
	if err != nil || st.Indexed != 2 || st.Total != 3 || st.Busy {
		t.Fatalf("edited status=%+v, err=%v", st, err)
	}
	hits, err = s.Search(ctx, text, 6)
	if err != nil || len(hits) != 1 || hits[0].Path != "海洋.md" {
		t.Fatalf("stale hits=%+v, err=%v", hits, err)
	}
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	wait()
	if err := s.db.QueryRow("SELECT count(*) FROM semantic_vectors").Scan(&unique); err != nil || unique != 2 {
		t.Fatalf("after cleanup %d, err=%v", unique, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.model.pipeline != nil || s.model.session != nil || s.db.Ping() == nil {
		t.Fatal("a closed library still holds its model or database")
	}
}
