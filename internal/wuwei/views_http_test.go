package wuwei

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"wuwei.local/app/internal/index"
)

func TestSharedViewsAPI(t *testing.T) {
	h := testLibrary(t, map[string]string{
		"schema.yaml": "properties: {priority: {type: integer}}",
		"A.md":        "---\npriority: 4\n---\n# Alpha",
		"B.md":        "# Beta",
	}, "", false)
	handler := h.handler("4317", "")
	a := h.current
	a.mu.Lock()
	events := make(chan IndexEvent, 1)
	a.desktopEvents = events
	revision, graph := a.revision, a.graphRevision
	a.mu.Unlock()
	postView := func(route string, body any, authorized bool, status int, want ...index.ViewRule) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://127.0.0.1:4317/api/"+route, bytes.NewReader(raw))
		if authorized {
			r.Header.Set("X-Wuwei-Request", "1")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != status {
			t.Fatalf("%s: %d %s", route, rec.Code, rec.Body)
		}
		if status != http.StatusOK {
			select {
			case ev := <-events:
				t.Fatalf("rejected request published %+v", ev)
			default:
			}
			return
		}
		var got []index.ViewRule
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, append([]index.ViewRule{}, want...)) {
			t.Fatalf("response %s, want %+v: %v", rec.Body, want, err)
		}
		revision++
		select {
		case ev := <-events:
			if ev.Revision != revision || ev.Root != a.root || ev.GraphRevision != graph || ev.Indexing {
				t.Fatalf("unexpected event %+v", ev)
			}
		default:
			t.Fatal("missing view change event")
		}
	}
	first := index.ViewRule{Name: "重点", Where: map[string]any{"priority": float64(4)}}
	second := index.ViewRule{Name: "All"}
	save := map[string]any{"root": a.root, "view": first}
	del := map[string]string{"root": a.root, "name": first.Name}
	postView("views", save, false, 403)
	postView("views", sharedViewSave{Root: "stale", View: first}, true, 400)
	postView("views", sharedViewSave{Root: a.root, View: index.ViewRule{Name: "  "}}, true, 400)
	postView("views", sharedViewSave{Root: a.root, View: index.ViewRule{Name: "Bad", Entity: "missing"}}, true, 400)
	postView("views", save, true, 200, first)
	postView("views", sharedViewSave{Root: a.root, View: second}, true, 200, first, second)
	paths, err := a.store.ViewPaths(t.Context(), a.root, index.ViewRequest{Name: first.Name})
	if err != nil || !slices.Equal(paths, []string{"A.md"}) {
		t.Fatal(paths, err)
	}
	updated := index.ViewRule{Name: first.Name, Query: "Beta"}
	postView("views", sharedViewSave{Root: a.root, View: updated}, true, 200, updated, second)
	postView("views/delete", del, false, 403)
	postView("views/delete", sharedViewDelete{Root: "stale", Name: first.Name}, true, 400)
	postView("views/delete", del, true, 200, second)
	postView("views/delete", del, true, 400)
	postView("views/delete", sharedViewDelete{Root: a.root, Name: second.Name}, true, 200)
}
