package wuwei

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wuwei.local/app/internal/index"
)

func TestEditChecksLiveHashAndReturnsDifference(t *testing.T) {
	h := testLibrary(t, map[string]string{"note.md": "# Note\nbefore\nend\n"}, "", false)
	handler := h.handler("4317", "")
	call := func(method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:4317/api/note?path=note.md", strings.NewReader(body))
		r.Header.Set("X-Wuwei-Request", "1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}
	read := call(http.MethodGet, "")
	var note index.Note
	if err := json.Unmarshal(read.Body.Bytes(), &note); err != nil || note.ContentHash != fmt.Sprintf("%x", sha256.Sum256([]byte(note.Content))) {
		t.Fatal(read.Body, err)
	}
	const human = "# Note\n人工修改\nend\n"
	proposed := "# Note\nAgent edit\nend\n"
	writeLibraryFile(t, h.current.root, "note.md", human)
	edit := func(hash string) *httptest.ResponseRecorder {
		body, err := json.Marshal(index.EditRequest{Path: note.Path, Content: &proposed, ExpectedHash: hash})
		if err != nil {
			t.Fatal(err)
		}
		return call(http.MethodPost, string(body))
	}
	got := edit(note.ContentHash)
	var conflict index.EditConflict
	if err := json.Unmarshal(got.Body.Bytes(), &conflict); err != nil || got.Code != http.StatusConflict {
		t.Fatal(got.Code, got.Body, err)
	}
	if conflict.CurrentContent != human || conflict.ContentHash != fmt.Sprintf("%x", sha256.Sum256([]byte(human))) ||
		conflict.Difference != (index.LineDifference{StartLine: 2, Proposed: "Agent edit\n", Current: "人工修改\n"}) {
		t.Fatal(conflict)
	}
	if body, err := os.ReadFile(filepath.Join(h.current.root, "note.md")); err != nil || string(body) != human {
		t.Fatal(string(body), err)
	}
	if got := edit(""); got.Code != http.StatusBadRequest {
		t.Fatal(got.Code, got.Body)
	}
	got = edit(conflict.ContentHash)
	var result index.EditResult
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil || got.Code != http.StatusOK || !result.Updated ||
		result.ContentHash != fmt.Sprintf("%x", sha256.Sum256([]byte(proposed))) {
		t.Fatal(got.Code, got.Body, err)
	}
	waitForIndex(t, h.current)
	read = call(http.MethodGet, "")
	if err := json.Unmarshal(read.Body.Bytes(), &note); err != nil || note.ContentHash != result.ContentHash || note.Content != proposed {
		t.Fatal(read.Body, err)
	}
}

func TestNoteLifecycleAndReportHTTP(t *testing.T) {
	h := testLibrary(t, map[string]string{"index.md": "[[Missing]]"}, "", false)
	handler := h.handler("4317", "")
	call := func(method, endpoint string, args, result any, want int) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://127.0.0.1:4317"+endpoint, strings.NewReader(string(raw)))
		r.Header.Set("X-Wuwei-Request", "1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s: %s (%d), want %d", endpoint, rec.Body, rec.Code, want)
		}
		if result != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
	}
	content := "# Draft\n待归档"
	var created index.EditResult
	req := index.CreateRequest{Path: "inbox/draft.md", Content: &content}
	call(http.MethodPost, "/api/note/create", req, &created, http.StatusCreated)
	call(http.MethodPost, "/api/note/create", req, nil, http.StatusConflict)
	waitForIndex(t, h.current)
	var packed index.PackedContext
	call(http.MethodPost, "/api/context", index.ContextRequest{Query: index.QueryRequest{Mode: "keyword", Q: "待归档"}, MaxChars: 120}, &packed, http.StatusOK)
	if !strings.Contains(packed.Context, req.Path) {
		t.Fatal(packed)
	}
	var archived index.ArchiveResult
	call(http.MethodPost, "/api/note/archive", index.ArchiveRequest{Path: req.Path, Destination: "archived/draft.md", ExpectedHash: created.ContentHash}, &archived, http.StatusOK)
	waitForIndex(t, h.current)
	call(http.MethodGet, "/api/note?path=inbox/draft.md", nil, nil, http.StatusNotFound)
	var note index.Note
	call(http.MethodGet, "/api/note?path="+archived.Path, nil, &note, http.StatusOK)
	if note.Content != content {
		t.Fatal(note)
	}
	var diagnosis index.Diagnosis
	call(http.MethodGet, "/api/diagnose?limit=1", nil, &diagnosis, http.StatusOK)
	if diagnosis.LinkIssues.Total != 1 || diagnosis.LinkIssues.Items[0].Raw != "Missing" {
		t.Fatal(diagnosis)
	}
}

func TestStrictHTTPArchiveAndPropertyFilters(t *testing.T) {
	h := testLibrary(t, map[string]string{
		"schema.yaml": "lint: {enforce: true}\nproperties: {priority: {type: integer, min: 1, max: 5}}",
		"ref.md":      "[[/Target.md]]", "Target.md": "---\npriority: 4\n---\n# Target",
	}, "", false)
	handler := h.handler("4317", "")
	post := func(endpoint string, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4317/api/"+endpoint, strings.NewReader(body))
		r.Header.Set("X-Wuwei-Request", "1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s: got %d want %d: %s", endpoint, rec.Code, want, rec.Body)
		}
		return rec.Body.String()
	}
	note, err := h.current.store.Note(t.Context(), "Target.md")
	if err != nil {
		t.Fatal(err)
	}
	result := post("note/archive", fmt.Sprintf(`{"path":"Target.md","destination":"archive/Target.md","expected_hash":"%s"}`, note.ContentHash), 422)
	if !strings.Contains(result, `"path":"ref.md"`) || !strings.Contains(result, `"code":"link"`) {
		t.Fatal(result)
	}
	post("query", `{"mode":"graph_only","where":{"priority":"high"}}`, 400)
	post("query", `{"mode":"graph_only","where":{"unknown":1}}`, 400)
	q := `{"mode":"graph_only","where":{"priority":{"gte":3,"lt":5}}}`
	body := post("query", q, 200)
	if !strings.Contains(body, "Target.md") || strings.Contains(body, "ref.md") {
		t.Fatal(body)
	}
	if text := post("context", `{"query":`+q+`}`, 200); !strings.Contains(text, "Target.md") {
		t.Fatal(text)
	}
}
