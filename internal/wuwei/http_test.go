package wuwei

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/semantic"
)

func TestReportErrorHidesInternalDetails(t *testing.T) {
	rec := httptest.NewRecorder()
	reportError(rec, errors.New("internal SQLite details"))
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusInternalServerError || body["error"] != "服务器内部错误" {
		t.Fatalf("unexpected internal error response: %d %s", rec.Code, rec.Body)
	}
}

func TestReportErrorReturnsServiceUnavailableForSQLiteLock(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(t.Context(), `CREATE TABLE notes (title TEXT); INSERT INTO notes VALUES ('heading')`); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.QueryContext(t.Context(), `SELECT title FROM notes`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("expected an open result set, rows error: %v", rows.Err())
	}
	// The active result set locks the table against DROP in the same connection.
	_, err = tx.ExecContext(t.Context(), `DROP TABLE notes`)
	if err == nil {
		t.Fatal("expected SQLite to reject DROP while reading the table")
	}
	rec := httptest.NewRecorder()
	reportError(rec, errors.Join(errors.New("drop table"), err))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("unexpected response to %v: %d %v %s", err, rec.Code, rec.Header(), rec.Body)
	}
}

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
	reader, writer := store.Databases()
	vectors := semantic.New(reader, writer, filepath.Join(data, "absent-model"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &application{root: root, ctx: ctx, cancel: cancel, store: store, vectors: vectors}
	host := &libraryHost{ctx: ctx, data: data, modelDir: filepath.Join(data, "absent-model"), current: app}
	handler := host.handler("4317", "")
	defer host.close()
	request := func(method, target string, local bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:4317"+target, nil)
		if local {
			r.Header.Set("X-Wuwei-Request", "1")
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
	got = request("GET", "/api/graph?center=a.md&hops=0&limit=1", false)
	if err := json.Unmarshal(got.Body.Bytes(), &graph); err != nil || len(graph.Nodes) != 1 || len(graph.Edges) != 0 {
		t.Fatalf("subgraph: %s (%v)", got.Body, err)
	}
	got = request("GET", "/api/graph?center=a.md&exclude_relations=links_to", false)
	if err := json.Unmarshal(got.Body.Bytes(), &graph); err != nil || got.Code != http.StatusOK || len(graph.Nodes) != 1 || len(graph.Edges) != 0 {
		t.Fatalf("filtered subgraph: %s (%v)", got.Body, err)
	}
	var result index.QueryResult
	query := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://127.0.0.1:4317/api/query", strings.NewReader(body))
		r.Header.Set("X-Wuwei-Request", "1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}
	got = query(`{"mode":"keyword","q":"独立知识图"}`)
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil || len(result.Items) != 1 || result.Items[0].Path != "b.md" {
		t.Fatalf("search: %s (%v)", got.Body, err)
	}
	got = query(`{"mode":"graph_only","scope":{"anchors":["b.md"]},"enrich":{"related":1,"relations":["links_to"]}}`)
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil || got.Code != http.StatusOK || len(result.Items) != 1 || len(result.Items[0].Related) != 1 {
		t.Fatalf("related query: %s (%v)", got.Body, err)
	}
	neighbor := result.Items[0].Related[0]
	if neighbor.Path != "a.md" || neighbor.Via != "b.md" || len(neighbor.Evidence) != 1 || neighbor.Evidence[0].Direction != "in" {
		t.Fatalf("incoming reference: %+v", neighbor)
	}
	got = query(`{"mode":"graph_only","scope":{"anchors":["b.md"],"direction":"neighbors","exclude_relations":["links_to"]}}`)
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil || got.Code != http.StatusOK || len(result.Items) != 0 {
		t.Fatalf("filtered query: %s (%v)", got.Body, err)
	}
	for target, want := range map[string]int{
		"/": http.StatusOK, "/api/note?path=b.md": http.StatusOK,
		"/api/neighbors?path=b.md&limit=1": http.StatusOK,
		"/api/neighbors?path=b.md&limit=0": http.StatusBadRequest,
		"/api/graph?hops=2":                http.StatusBadRequest,
		"/api/graph?is_hierarchy=invalid":  http.StatusBadRequest,
		"/api/graph?center=b.md&hops=-1":   http.StatusBadRequest,
		"/api/graph?center=missing.md":     http.StatusNotFound,
		"/api/ancestors?path=b.md":         http.StatusOK,
		"/api/ancestors?path=missing.md":   http.StatusNotFound,
		"/api/parent-cycle?path=b.md":      http.StatusOK,
		"/api/note?path=../other":          http.StatusNotFound,
		"/api/search?q=test":               http.StatusNotFound,
	} {
		if got := request("GET", target, false); got.Code != want {
			t.Fatalf("%s got %d, want %d: %s", target, got.Code, want, got.Body)
		}
	}
	for body, want := range map[string]int{
		`{"mode":"semantic","q":"查找"}`:         409,
		`{"mode":"bad"}`:                       400,
		`{"mode":"graph_only","unknown":true}`: 400,
		`{"mode":"grep","q":"[","regex":true}`: 400,
		`{}{}`:                                 400,
	} {
		if got := query(body); got.Code != want {
			t.Fatalf("query %s: %d, %s", body, got.Code, got.Body)
		}
	}
	const graphQuery = `{"mode":"graph_only"}`
	atLimit := graphQuery + strings.Repeat(" ", (64<<10)-len(graphQuery))
	if got := query(atLimit); got.Code != http.StatusOK {
		t.Fatalf("64 KiB request: %d", got.Code)
	}
	if got := query(atLimit + " "); got.Code != http.StatusBadRequest {
		t.Fatalf("oversize request: %d", got.Code)
	}
	// Opening an invalid path must leave the original library available.
	choose := func(path string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"root": path})
		r := httptest.NewRequest("POST", "http://127.0.0.1:4317/api/library", strings.NewReader(string(body)))
		r.Header.Set("X-Wuwei-Request", "1")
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

func TestWatcherPublishesChanges(t *testing.T) {
	root, data := t.TempDir(), t.TempDir()
	host := &libraryHost{ctx: t.Context(), data: data, modelDir: data}
	if _, err := host.open(root); err != nil {
		t.Fatal(err)
	}
	defer host.close()
	app := host.current
	check := func(file, title string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			n, err := app.store.Note(t.Context(), file)
			if (title == "" && errors.Is(err, sql.ErrNoRows)) || (err == nil && n.Title == title) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s got title %q, err %v; want %q", file, n.Title, err, title)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// Move a populated directory into the vault, then edit and delete inside it.
	staging := filepath.Join(t.TempDir(), "folder")
	if err := os.Mkdir(staging, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "child.md"), []byte("# First"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staging, filepath.Join(root, "folder")); err != nil {
		t.Fatal(err)
	}
	const name = "folder/child.md"
	check(name, "First")
	if err := os.WriteFile(filepath.Join(root, name), []byte("# Second"), 0600); err != nil {
		t.Fatal(err)
	}
	check(name, "Second")
	if err := os.Remove(filepath.Join(root, name)); err != nil {
		t.Fatal(err)
	}
	check(name, "")
}

func TestCacheOutsideVault(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "new", "cache")
	if _, err := indexLocation(root, cache); err == nil {
		t.Fatal("accepted a cache inside the source directory")
	}
	if _, err := os.Stat(cache); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache directory created in vault: %v", err)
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

func TestCanvasAPIGuardsVaultAndIndexesBothFiles(t *testing.T) {
	l := desktopLibrary(t)
	root, err := OpenFolder(l, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	handler := l.host.handler("4317", "")
	call := func(route, vault string, note any, status int, out any) {
		t.Helper()
		raw, err := json.Marshal(canvasRequest[any]{Root: vault, Note: note})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://127.0.0.1:4317/api/canvas/"+route, strings.NewReader(string(raw)))
		r.Header.Set("X-Wuwei-Request", "1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != status {
			t.Fatalf("%s: %d %s", route, rec.Code, rec.Body)
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, route := range []string{"new", "workspace", "view-paths", "lint", "upload", "asset", "edit", "create"} {
		call(route, root+"-old", struct{}{}, http.StatusBadRequest, nil)
	}
	var created index.EditResult
	call("new", root, index.CanvasNoteRequest{Path: "A.md"}, http.StatusCreated, &created)
	if created.ContentHash == "" {
		t.Fatal(created)
	}
	req := index.CanvasNoteRequest{Source: created.Path, Path: "B.md", ExpectedHash: created.ContentHash, Relation: "links_to"}
	call("new", root, req, http.StatusCreated, nil)
	if err := os.MkdirAll(filepath.Join(root, ".wuwei"), 0700); err != nil {
		t.Fatal(err)
	}
	writeLibraryFile(t, root, index.ViewsFilename, "views: [{name: 所有笔记}]")
	old := time.Now().AddDate(0, 0, -4)
	if err := os.Chtimes(filepath.Join(root, "B.md"), old, old); err != nil {
		t.Fatal(err)
	}
	for days, want := range map[int]int{3: 1, 7: 2, 0: 2} {
		var paths []string
		call("view-paths", root, index.ViewRequest{Name: "所有笔记", RecentDays: days}, http.StatusOK, &paths)
		if len(paths) != want || days == 3 && paths[0] != "A.md" {
			t.Fatalf("%d days: %v", days, paths)
		}
	}
	call("view-paths", root, index.ViewRequest{Name: "所有笔记", RecentDays: -1}, http.StatusBadRequest, nil)
	ctx := t.Context()
	doc, err := l.Note(ctx, created.Path)
	if err != nil {
		t.Fatal(err)
	}
	note := doc.(index.Note)
	if len(note.Links) != 1 || note.Links[0].Target != "B.md" {
		t.Fatal(note)
	}
	req.Path = "C.md"
	call("new", root, req, http.StatusConflict, nil)
	req.ExpectedHash = note.ContentHash
	if _, err := l.CreateCanvasNote(ctx, root, req); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Note(ctx, "C.md"); err != nil {
		t.Fatal(err)
	}
	var issues []index.LintIssue
	draft := "[[Missing]]"
	call("lint", root, index.LintRequest{Path: "A.md", Content: &draft}, http.StatusOK, &issues)
	if len(issues) != 1 || issues[0].Code != "link" {
		t.Fatal(issues)
	}
	var name, asset string
	const png = "iVBORw0KGgo="
	call("upload", root, assetUpload{Folder: "Files", Name: "a.png", Data: png}, http.StatusCreated, &name)
	call("asset", root, assetRead{Origin: "A.md", Target: name, Wiki: true}, http.StatusOK, &asset)
	if asset != "data:image/png;base64,"+png {
		t.Fatal(asset)
	}
}
