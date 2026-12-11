package main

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

	"leaf.local/app/internal/index"
)

func TestEditChecksLiveHashAndReturnsDifference(t *testing.T) {
	h := testLibrary(t, map[string]string{"note.md": "# Note\nbefore\nend\n"}, "", false)
	handler := h.handler("4317", "")
	call := func(method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:4317/api/note?path=note.md", strings.NewReader(body))
		r.Header.Set("X-Leaf-Request", "1")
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
