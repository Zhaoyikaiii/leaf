package wuwei

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/semantic"
)

func testLibrary(t *testing.T, notes map[string]string, model string, auto bool) *libraryHost {
	t.Helper()
	root, data := t.TempDir(), t.TempDir()
	for name, content := range notes {
		writeLibraryFile(t, root, name, content)
	}
	db, err := indexLocation(root, data)
	if err != nil {
		t.Fatal(err)
	}
	store, err := index.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	reader, writer := store.Databases()
	if model == "" {
		model = filepath.Join(data, "absent-model")
	}
	ctx, cancel := context.WithCancel(t.Context())
	a := &application{ctx: ctx, cancel: cancel, root: root, dataDir: data, store: store, vectors: semantic.New(reader, writer, model), autoVectors: auto}
	h := &libraryHost{ctx: t.Context(), data: data, modelDir: model, current: a}
	t.Cleanup(h.close)
	a.startIndex()
	waitForIndex(t, a)
	return h
}

func writeLibraryFile(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func waitForIndex(t *testing.T, a *application) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := a.awaitIndex(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestWatcherGatesSchemaDriftAndRecovers(t *testing.T) {
	h := testLibrary(t, map[string]string{
		"schema.yaml": "lint: {enforce: true}\n",
		"a.md":        "# A\n\naccepted\n",
	}, "", false)
	a := h.current
	done, err := index.Watch(a.ctx, a.root, a.scheduleIndex, a.watchStatus)
	if err != nil {
		t.Fatal(err)
	}
	a.watchDone = done
	wait := func(test func() bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for !test() {
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	writeLibraryFile(t, a.root, "a.md", "---\nneeds: '[[A]]'\n---\n# A\n\nunaccepted\n")
	wait(func() bool {
		a.mu.RLock()
		defer a.mu.RUnlock()
		return !a.indexing && strings.Contains(a.indexErr, `a.md:2: unknown property key "needs"`)
	})
	note, err := a.store.Note(t.Context(), "a.md")
	if err != nil || note.Content != "# A\n\naccepted\n" {
		t.Fatal(note, err)
	}
	writeLibraryFile(t, a.root, "a.md", "# A\n\nrepaired\n")
	wait(func() bool {
		note, err := a.store.Note(t.Context(), "a.md")
		return err == nil && note.Content == "# A\n\nrepaired\n"
	})
	waitForIndex(t, a)
}

func TestIndexEventsAfterCommit(t *testing.T) {
	h := testLibrary(t, map[string]string{"a.md": "# A", "b.md": "# B"}, "", false)
	a := h.current
	server := httptest.NewTestServer(t, h.handler("4317", ""))
	clientHTTP := server.Client()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "127.0.0.1:4317"
	resp, err := clientHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatal(resp.Status, resp.Header)
	}
	reader := bufio.NewReader(resp.Body)
	assertEvent := func(name string, revision uint64, paths []string, topology bool) IndexEvent {
		t.Helper()
		event, err := reader.ReadString('\n')
		if err != nil || event != "event: "+name+"\n" {
			t.Fatalf("event %q, err %v", event, err)
		}
		data, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		var e IndexEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &e); err != nil {
			t.Fatal(err)
		}
		if sep, err := reader.ReadString('\n'); err != nil || sep != "\n" {
			t.Fatal(sep, err)
		}
		if e.Root != a.root || e.Revision != revision || e.Indexing || e.TopologyChanged != topology || !slices.Equal(e.Paths, paths) {
			t.Fatalf("unexpected %s: %+v", name, e)
		}
		return e
	}
	initial := assertEvent("status", 1, nil, false)
	writeLibraryFile(t, a.root, "a.md", "# A\n\nOnly text")
	a.scheduleIndex([]string{"a.md"})
	text := assertEvent("index", 2, []string{"a.md"}, false)
	n, err := a.store.Note(ctx, "a.md")
	if err != nil || n.Content != "# A\n\nOnly text" || text.GraphRevision <= initial.GraphRevision {
		t.Fatal(n, err, text)
	}
	writeLibraryFile(t, a.root, "a.md", "# A\n\n[[B]]")
	a.scheduleIndex([]string{"a.md"})
	changed := assertEvent("index", 3, []string{"a.md"}, true)
	g, err := a.store.Graph(ctx)
	if err != nil || len(g.Edges) != 1 || changed.GraphRevision <= text.GraphRevision {
		t.Fatal(g, err, changed)
	}
	writeLibraryFile(t, a.root, "schema.yaml", "unknown_property: true")
	a.startIndex()
	failed := assertEvent("index_error", 3, nil, false)
	if failed.Error == "" || failed.GraphRevision != changed.GraphRevision {
		t.Fatal(failed)
	}
	// 修改共享视图只刷新工作区，并保留上次索引失败的原因。
	a.scheduleIndex([]string{index.ViewsFilename})
	views := assertEvent("index", 4, nil, false)
	if views.Error != failed.Error || views.GraphRevision != failed.GraphRevision {
		t.Fatal(views)
	}
	// A stream for the old library ends on switch, letting EventSource reconnect.
	if _, err := h.open(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("old stream still active: %v", err)
	}
}

func TestAutoVectorsAfterIndexCommit(t *testing.T) {
	model := os.Getenv("WUWEI_TEST_BGE_DIR")
	if model == "" {
		t.Skip("set WUWEI_TEST_BGE_DIR for local inference")
	}
	h := testLibrary(t, map[string]string{"a.md": "鲸鱼在海洋里游泳。"}, model, true)
	a := h.current
	waitForVectors := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		for {
			status, err := a.vectors.Status(ctx)
			if err != nil || status.Error != "" || !status.Enabled || status.Total != 1 {
				t.Fatal(status, err)
			}
			if !status.Busy && status.Indexed == status.Total {
				return
			}
			select {
			case <-time.After(25 * time.Millisecond):
			case <-ctx.Done():
				t.Fatal(status, ctx.Err())
			}
		}
	}
	waitForVectors()
	writeLibraryFile(t, a.root, "a.md", "大熊猫喜欢吃竹子。")
	a.scheduleIndex([]string{"a.md"})
	waitForIndex(t, a)
	waitForVectors()
}

func TestDesktopIndexEvents(t *testing.T) {
	l := desktopLibrary(t)
	updates := make(chan IndexEvent, 16)
	for _, path := range []string{"First.md", "Second.md"} {
		dir, err := OpenFolder(l, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		ObserveIndex(l, func(ev IndexEvent) { updates <- ev })
		if _, err := l.CreateNote(t.Context(), dir, index.CreateRequest{Path: path, Content: new("# Title")}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	wait:
		for {
			select {
			case ev := <-updates:
				if ev.Root == dir && ev.Revision > 0 && (slices.Contains(ev.Paths, path) || ev.PathsIncomplete) {
					break wait
				}
			case <-ctx.Done():
				t.Fatalf("no update for %s", path)
			}
		}
		cancel()
	}
}
