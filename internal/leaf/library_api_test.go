package leaf

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"leaf.local/app/internal/index"
)

func desktopLibrary(t *testing.T) *Library {
	t.Helper()
	l := NewLibrary(t.Context(), t.TempDir(), t.TempDir())
	t.Cleanup(func() { CloseLibrary(l) })
	return l
}

func TestLibraryBindingsAndEmptyState(t *testing.T) {
	l := desktopLibrary(t)
	// The bridge exposes every exported method. Folder selection must stay native.
	typ := reflect.TypeOf(l)
	var methods []string
	for i := range typ.NumMethod() {
		methods = append(methods, typ.Method(i).Name)
	}
	if !slices.Equal(methods, []string{"Graph", "Note", "Query", "Reindex", "Status", "Vectors"}) {
		t.Fatal(methods)
	}

	ctx := t.Context()
	if status, err := l.Status(ctx); err != nil || !reflect.DeepEqual(status, emptyStatus()) {
		t.Fatal(status, err)
	}
	if graph, err := l.Graph(ctx); err != nil || !reflect.DeepEqual(graph, emptyGraph()) {
		t.Fatal(graph, err)
	}
	_, noteErr := l.Note(ctx, "a.md")
	_, queryErr := l.Query(ctx, index.QueryRequest{Mode: "graph_only"})
	for _, err := range []error{noteErr, queryErr, l.Reindex(ctx), l.Vectors(ctx)} {
		if !errors.Is(err, errNoLibrary) {
			t.Fatalf("empty library: %v", err)
		}
	}
}

func TestLibraryOperationsAndSwitch(t *testing.T) {
	ctx := t.Context()
	first, second := t.TempDir(), t.TempDir()
	writeLibraryFile(t, first, "schema.yaml", "properties:\n  priority: {type: integer}\n")
	writeLibraryFile(t, first, "a.md", "# A\n\n[[B]]")
	writeLibraryFile(t, first, "B.md", "---\npriority: 4\n---\n# B\n\n检索目标")
	writeLibraryFile(t, second, "a.md", "# Another")
	l := desktopLibrary(t)
	open := func(root string) {
		t.Helper()
		dir, err := OpenFolder(l, root)
		if err != nil {
			t.Fatal(err)
		}
		waitForIndex(t, l.host.current)
		status, err := l.Status(ctx)
		if err != nil || status.(map[string]any)["root"] != dir {
			t.Fatal(status, err)
		}
	}
	open(first)
	graph, err := l.Graph(ctx)
	if err != nil || len(graph.(index.Graph).Nodes) != 2 || len(graph.(index.Graph).Edges) != 1 {
		t.Fatal(graph, err)
	}
	for _, mode := range []string{"graph_only", "keyword", "grep", "hybrid"} {
		req := index.QueryRequest{Mode: mode, Q: "检索目标", Where: map[string]any{"priority": 4}}
		if mode == "grep" {
			req.Regex, req.Q = true, "检索.*标"
		}
		result, err := l.Query(ctx, req)
		if err != nil || result.Mode != mode || len(result.Items) != 1 || result.Items[0].Path != "B.md" {
			t.Fatalf("%s: %+v %v", mode, result, err)
		}
	}
	if _, err := l.Query(ctx, index.QueryRequest{Mode: "semantic", Q: "检索"}); !errors.Is(err, index.ErrVectorsUnavailable) {
		t.Fatal(err)
	}
	if _, err := l.Query(ctx, index.QueryRequest{Mode: "other"}); !errors.Is(err, index.ErrInvalidQuery) {
		t.Fatal(err)
	}
	if _, err := OpenFolder(l, filepath.Join(first, "a.md")); err == nil {
		t.Fatal("accepted a file as a directory")
	}
	if note, err := l.Note(ctx, "a.md"); err != nil || note.(index.Note).Title != "A" {
		t.Fatal(note, err)
	}

	// Hold the writer to keep reindexing in progress until the vector check.
	_, writer := l.host.current.store.Databases()
	tx, err := writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := l.Reindex(ctx); err != nil {
		t.Fatal(err)
	}
	if err := l.Vectors(ctx); !errors.Is(err, errIndexing) {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	if err := l.Vectors(ctx); !errors.Is(err, index.ErrVectorsUnavailable) {
		t.Fatal(err)
	}
	open(second)
	if _, err := l.Note(ctx, "B.md"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if note, err := l.Note(ctx, "a.md"); err != nil || note.(index.Note).Title != "Another" {
		t.Fatal(note, err)
	}
	open(first)
	if _, err := l.Note(ctx, "B.md"); err != nil {
		t.Fatal(err)
	}
}

func TestLibraryCancellation(t *testing.T) {
	l := desktopLibrary(t)
	if _, err := OpenFolder(l, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := l.Reindex(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// Block a read on the connection pool. Closing must interrupt it before
	// waiting for readers, even when the caller has no deadline.
	reader, _ := l.host.current.store.Databases()
	reader.SetMaxOpenConns(1)
	conn, err := reader.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before := reader.Stats().WaitCount
	done := make(chan error, 1)
	go func() {
		_, err := l.Note(context.Background(), "a.md")
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for reader.Stats().WaitCount == before {
		if time.Now().After(deadline) {
			t.Fatal("note did not enter the connection queue")
		}
		time.Sleep(time.Millisecond)
	}
	go CloseLibrary(l)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("closing did not cancel the blocked note read")
	}
	if _, err := OpenFolder(l, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
