package leaf

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	if !slices.Equal(methods, []string{"ArchiveNote", "CreateCanvasNote", "CreateFolder", "CreateNote", "EditNote", "ExplainNote", "Graph", "InspectSchema", "LintVault", "MoveNote", "Note", "Query", "ReadAsset", "Reindex", "RenameFolder", "RenameNote", "Replace", "RunWorkflow", "SaveAsset", "SaveWorkflows", "SimulateWorkflow", "Status", "TrashNote", "Vectors", "ViewPaths", "Workflows", "Workspace"}) {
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
	_, viewErr := l.ViewPaths(ctx, "", index.ViewRequest{Name: "重点"})
	for _, err := range []error{noteErr, queryErr, viewErr, l.Reindex(ctx), l.Vectors(ctx)} {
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
	if err := os.Mkdir(filepath.Join(first, ".leaf"), 0700); err != nil {
		t.Fatal(err)
	}
	writeLibraryFile(t, first, index.ViewsFilename, "views: [{name: 重点, where: {priority: 4}}]")
	view := index.ViewRequest{Name: "重点", RecentDays: 3}
	if paths, err := l.ViewPaths(ctx, l.host.current.root, view); err != nil || !slices.Equal(paths, []string{"B.md"}) {
		t.Fatal(paths, err)
	}
	if _, err := l.ViewPaths(ctx, second, view); err == nil {
		t.Fatal("must reject stale vault roots")
	}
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

func TestDesktopWriteConflictAndSwitch(t *testing.T) {
	ctx := t.Context()
	l := desktopLibrary(t)
	root, err := OpenFolder(l, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	text := "# One"
	created, err := l.CreateNote(ctx, root, index.CreateRequest{Path: "A.md", Content: &text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Note(ctx, created.Path); err != nil {
		t.Fatal(err)
	}
	draft := "[[Missing]]"
	issues, err := l.LintVault(ctx, root, index.LintRequest{Path: "A.md", Content: &draft})
	if err != nil || len(issues) != 1 || issues[0].Line != 1 {
		t.Fatal(issues, err)
	}
	writeLibraryFile(t, root, "A.md", "external")
	req := index.EditRequest{Path: "A.md", ExpectedHash: created.ContentHash, Content: &draft}
	conflict, err := l.EditNote(ctx, root, req)
	if err != nil || conflict.Conflict == nil || conflict.Conflict.CurrentContent != "external" {
		t.Fatal(conflict, err)
	}
	req.ExpectedHash = conflict.Conflict.ContentHash
	if saved, err := l.EditNote(ctx, root, req); err != nil || saved.Conflict != nil || saved.ContentHash == "" {
		t.Fatal(saved, err)
	}
	second := t.TempDir()
	writeLibraryFile(t, second, "A.md", text)
	if _, err := OpenFolder(l, second); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	req.ExpectedHash = created.ContentHash
	if _, err := l.EditNote(ctx, root, req); err == nil {
		t.Fatal("old tab changed a new vault")
	}
	if doc, err := l.Note(ctx, "A.md"); err != nil || doc.(index.Note).Content != text {
		t.Fatal(doc, err)
	}
}

func TestLibrarySchemaQueryEngine(t *testing.T) {
	ctx := t.Context()
	l := desktopLibrary(t)
	researchRoot, err := filepath.Abs(filepath.Join("..", "..", "examples", "research"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := OpenFolder(l, researchRoot)
	if err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	w, err := l.Workspace(ctx, root)
	if err != nil || !strings.Contains(w.Schema, "experiment") || len(w.Relations) == 0 {
		t.Fatalf("expected research schema workspace: %+v %v", w, err)
	}
	issues, err := l.LintVault(ctx, root, index.LintRequest{})
	if err != nil || len(issues) != 0 {
		t.Fatalf("research example should pass tightened lint: %+v %v", issues, err)
	}
	req := index.QueryRequest{
		Mode:            "graph_only",
		IncludeEntities: []string{"experiment"},
		Scope: index.ScopeSpec{
			Anchors:   []string{"projects/Leaf.md"},
			Direction: "descendants",
			TreeScope: "projects",
		},
		Where: map[string]any{
			"status":     "active",
			"priority":   map[string]any{"gte": 3},
			"confidence": map[string]any{"gte": 0.8},
		},
	}
	req.Enrich.Ancestors = true
	res, err := l.Query(ctx, req)
	if err != nil || len(res.Items) != 1 || res.Items[0].Path != "experiments/Cache.md" || len(res.Items[0].Ancestors) == 0 {
		t.Fatalf("full schema query failed: %+v %v", res, err)
	}
}
