package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"leaf.local/app/internal/index"
	"leaf.local/app/internal/semantic"
)

func TestBrowserAPIWithPlainMarkdown(t *testing.T) {
	root := t.TempDir()
	data := t.TempDir()
	database, err := indexLocation(root, data)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"a.md": "# 日志\n\n详见[参考](b.md#细节)。",
		"b.md": "# 参考\n\n## 细节\n\n独立知识图测试。",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := index.Open(database)
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := semantic.New(database, filepath.Join(data, "absent-model"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &application{root: root, ctx: ctx, cancel: cancel, store: store, vectors: vectors}
	host := &libraryHost{ctx: ctx, data: data, modelDir: filepath.Join(data, "absent-model"), current: app}
	handler := host.handler("4317", "")
	defer host.close()
	request := func(method, target string, local bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:4317"+target, nil)
		if local {
			r.Header.Set("X-Leaf-Request", "1")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}
	if got := request("POST", "/api/reindex", false); got.Code != http.StatusForbidden {
		t.Fatalf("foreign write got %d", got.Code)
	}
	if got := request("POST", "/api/reindex", true); got.Code != http.StatusAccepted {
		t.Fatalf("reindex got %d: %s", got.Code, got.Body)
	}
	app.jobs.Wait()
	var graph struct{ Nodes, Edges []json.RawMessage }
	got := request("GET", "/api/graph", false)
	if err := json.Unmarshal(got.Body.Bytes(), &graph); err != nil || len(graph.Nodes) != 2 || len(graph.Edges) != 1 {
		t.Fatalf("graph: %s (%v)", got.Body, err)
	}
	var result struct{ Items []struct{ Path string } }
	got = request("GET", "/api/search?q="+url.QueryEscape("独立知识图"), false)
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil || len(result.Items) != 1 || result.Items[0].Path != "b.md" {
		t.Fatalf("search: %s (%v)", got.Body, err)
	}
	for target, want := range map[string]int{
		"/": http.StatusOK, "/api/note?path=b.md": http.StatusOK,
		"/api/neighbors?path=b.md&limit=1": http.StatusOK,
		"/api/neighbors?path=b.md&limit=0": http.StatusBadRequest,
		"/api/note?path=../other":          http.StatusNotFound,
		"/api/search?mode=semantic&q=test": http.StatusConflict,
	} {
		if got := request("GET", target, false); got.Code != want {
			t.Fatalf("%s got %d, want %d: %s", target, got.Code, want, got.Body)
		}
	}
	// Opening an invalid path must leave the original library available.
	choose := func(path string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"root": path})
		r := httptest.NewRequest("POST", "http://127.0.0.1:4317/api/library", strings.NewReader(string(body)))
		r.Header.Set("X-Leaf-Request", "1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}
	if got := choose(filepath.Join(root, "not-a-directory")); got.Code != http.StatusBadRequest {
		t.Fatalf("invalid switch got %d", got.Code)
	}
	if got := request("GET", "/api/note?path=b.md", false); got.Code != http.StatusOK {
		t.Fatal("failed switch lost current note")
	}
	second := t.TempDir()
	if got := choose(second); got.Code != http.StatusAccepted {
		t.Fatalf("open second root: %d %s", got.Code, got.Body)
	}
	host.current.jobs.Wait()
	if got := request("GET", "/api/note?path=b.md", false); got.Code != http.StatusNotFound {
		t.Fatal("note from previous root visible in empty repository")
	}
}

func TestViewerAccess(t *testing.T) {
	const origin = "http://127.0.0.1:5173"
	allowed, err := viewerOrigin(origin)
	if err != nil {
		t.Fatal(err)
	}
	host := &libraryHost{ctx: context.Background()}
	h := host.handler("4317", allowed)
	for _, tc := range []struct {
		method, origin string
		want           int
	}{
		{"GET", origin, 200}, {"OPTIONS", origin, 204}, {"GET", "http://foreign.test", 403},
	} {
		r := httptest.NewRequest(tc.method, "http://localhost:4317/api/status", nil)
		r.Header.Set("Origin", tc.origin)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if out.Code != tc.want || tc.origin == origin && out.Header().Get("Access-Control-Allow-Origin") != origin {
			t.Fatalf("%s %s got %d, %v", tc.method, tc.origin, out.Code, out.Header())
		}
	}
}
