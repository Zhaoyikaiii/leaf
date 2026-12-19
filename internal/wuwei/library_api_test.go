package wuwei

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"wuwei.local/app/internal/acp"
	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/workflow"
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
	if !slices.Equal(methods, []string{"ArchiveNote", "CreateCanvasNote", "CreateFolder", "CreateNote", "DeleteSharedView", "EditNote", "ExplainNote", "Graph", "InspectSchema", "LintVault", "MoveNote", "Note", "Query", "ReadAsset", "Reindex", "RenameFolder", "RenameNote", "Replace", "RunWorkflow", "SaveAsset", "SaveSharedView", "SaveWorkflows", "SetWorkflowAcknowledged", "SetWorkflowPaused", "SimulateWorkflow", "Status", "TrashNote", "Vectors", "ViewPaths", "WorkflowFollowUp", "Workflows", "Workspace"}) {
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
	_, saveViewErr := l.SaveSharedView(ctx, "", index.ViewRule{Name: "重点"})
	_, deleteViewErr := l.DeleteSharedView(ctx, "", "重点")
	_, runErr := l.RunWorkflow(ctx, WorkflowRunRequest{})
	_, reviewErr := l.SetWorkflowAcknowledged(ctx, WorkflowReviewRequest{})
	_, pauseErr := l.SetWorkflowPaused(ctx, WorkflowPauseRequest{})
	_, followUpErr := l.WorkflowFollowUp(ctx, index.WorkflowFollowUpRequest{})
	for _, err := range []error{noteErr, queryErr, viewErr, saveViewErr, deleteViewErr, runErr, reviewErr, pauseErr, followUpErr, l.Reindex(ctx), l.Vectors(ctx)} {
		if !errors.Is(err, errNoLibrary) {
			t.Fatalf("empty library: %v", err)
		}
	}
}

func TestLibrarySharedViews(t *testing.T) {
	l := desktopLibrary(t)
	ctx := t.Context()
	root, err := OpenFolder(l, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	view := index.ViewRule{Name: "Recent", Query: "launch"}
	if _, err := l.SaveSharedView(ctx, root+"-old", view); !errors.Is(err, errLibraryChanged) {
		t.Fatal(err)
	}
	saved, err := l.SaveSharedView(ctx, root, view)
	if err != nil || !reflect.DeepEqual(saved, []index.ViewRule{view}) {
		t.Fatal(saved, err)
	}
	if _, err := l.DeleteSharedView(ctx, root+"-old", view.Name); !errors.Is(err, errLibraryChanged) {
		t.Fatal(err)
	}
	ws, err := l.Workspace(ctx, root)
	if err != nil || !reflect.DeepEqual(ws.Views, saved) {
		t.Fatal(ws.Views, err)
	}
	remaining, err := l.DeleteSharedView(ctx, root, view.Name)
	if err != nil || remaining == nil || len(remaining) != 0 {
		t.Fatal(remaining, err)
	}
	overview, err := l.InspectSchema(ctx, root)
	if err != nil || overview.ViewsError != "" || len(overview.Views) != 0 {
		t.Fatal(overview.Views, overview.ViewsError, err)
	}
}

func startLibraryWorkflow(t *testing.T, l *Library, agent index.WorkflowAgentResult) WorkflowPauseRequest {
	t.Helper()
	root, err := OpenFolder(l, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	l.host.current.store.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
		return agent, nil
	})
	if _, err := l.SaveWorkflows(t.Context(), index.WorkflowSave{Root: root, YAML: disabledAgentSchedule}); err != nil {
		t.Fatal(err)
	}
	plan, err := l.RunWorkflow(t.Context(), WorkflowRunRequest{Root: root, WorkflowID: "check", SkipNext: true})
	if err != nil || len(plan.Actions) != 1 || plan.Actions[0].Status != "running" {
		t.Fatal(plan, err)
	}
	rec := plan.Actions[0]
	return WorkflowPauseRequest{Root: root, WorkflowID: rec.WorkflowID, CausationID: rec.CausationID, RecordID: rec.ID, Paused: true}
}

func TestLibraryWorkflowControlsAndFollowUp(t *testing.T) {
	l := desktopLibrary(t)
	ctx := t.Context()
	var update func(string, string, string, bool)
	pause := startLibraryWorkflow(t, l, index.WorkflowAgentResult{
		Track: func(fn func(string, string, string, bool)) { update = fn },
		SetPaused: func(_ context.Context, paused bool) error {
			if !paused {
				return errors.New("expected pause")
			}
			update("paused", "", "", false)
			return nil
		},
	})
	stale := pause
	stale.Root = "stale"
	if _, err := l.SetWorkflowPaused(ctx, stale); err == nil {
		t.Fatal("paused with stale root")
	}
	view, err := l.SetWorkflowPaused(ctx, pause)
	if err != nil || len(view.Recent) != 1 || view.Recent[0].Status != "paused" {
		t.Fatal(view, err)
	}
	update("applied", "result", "", true)
	review := WorkflowReviewRequest{Root: "stale", CausationID: pause.CausationID, Acknowledged: true}
	if _, err := l.SetWorkflowAcknowledged(ctx, review); err == nil {
		t.Fatal("acknowledged with stale root")
	}
	review.Root = pause.Root
	view, err = l.SetWorkflowAcknowledged(ctx, review)
	if err != nil || len(view.Recent) != 1 || !view.Recent[0].Acknowledged || view.Recent[0].Output != "result" {
		t.Fatal(view, err)
	}
	content := `{"version":1,"runId":"` + pause.CausationID + `","threads":[]}`
	follow := index.WorkflowFollowUpRequest{Root: "stale", CausationID: pause.CausationID, Content: content}
	if _, err := l.WorkflowFollowUp(ctx, follow); err == nil {
		t.Fatal("wrote follow-up with stale root")
	}
	follow.Root = pause.Root
	saved, err := l.WorkflowFollowUp(ctx, follow)
	if err != nil || saved.ContentHash == "" {
		t.Fatal(saved, err)
	}
	follow.Content = ""
	got, err := l.WorkflowFollowUp(ctx, follow)
	if err != nil || got.ContentHash != saved.ContentHash || got.Content != content {
		t.Fatal(got, err)
	}
}

func TestLibraryWorkflowUsesLiveAgentConfig(t *testing.T) {
	l := desktopLibrary(t)
	if _, err := l.host.setAgentConfig(acp.Config{Providers: map[string]acp.ProviderConfig{
		"web": {Command: "web-agent"},
	}}); err != nil {
		t.Fatal(err)
	}
	cfg := acp.Config{Providers: map[string]acp.ProviderConfig{
		"herdr:custom": {Command: "desktop-agent"},
	}}
	SetAgentConfigSource(l, func() acp.Config { return acp.CleanConfig(cfg) })
	root, err := OpenFolder(l, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, l.host.current)
	if _, _, err := workflowAgentCommand(l.host.getAgentConfig(), "web"); !errors.Is(err, index.ErrInvalidEdit) {
		t.Fatalf("desktop inherited an agent.json provider: %v", err)
	}
	// A bad model stops before SpawnHerdr and distinguishes an allowed agent
	// from a provider that was removed from the live desktop settings.
	action := workflow.WorkflowAction{Agent: "custom", Model: "--invalid"}
	dispatch := func(want string) {
		t.Helper()
		_, err := l.host.dispatchWorkflowAgent(l.host.current, l.host.ensureAgent(), t.Context(), root, "", action)
		if !errors.Is(err, index.ErrInvalidEdit) || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
	dispatch("invalid workflow model")
	cfg = acp.Config{}
	dispatch("unsupported workflow agent")
}

func TestLibrarySwitchDuringManualWorkflow(t *testing.T) {
	for _, transport := range []string{"desktop", "http"} {
		t.Run(transport, func(t *testing.T) {
			l := desktopLibrary(t)
			root, err := OpenFolder(l, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			old := l.host.current
			waitForIndex(t, old)
			if _, err := l.SaveWorkflows(t.Context(), index.WorkflowSave{Root: root, YAML: disabledAgentSchedule}); err != nil {
				t.Fatal(err)
			}
			started := make(chan context.Context, 1)
			block, release := context.WithCancel(t.Context())
			defer release()
			old.store.SetWorkflowAgentRunner(func(ctx context.Context, _ string, _ workflow.EntityChange, _ workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
				started <- ctx
				<-block.Done()
				return index.WorkflowAgentResult{}, ctx.Err()
			})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			req := WorkflowRunRequest{Root: root, WorkflowID: "check"}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if transport == "desktop" {
					_, _ = l.RunWorkflow(ctx, req)
					return
				}
				raw, _ := json.Marshal(req)
				r := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:4317/api/workflows/run", bytes.NewReader(raw))
				r.Header.Set("X-Wuwei-Request", "1")
				l.host.handler("4317", "").ServeHTTP(httptest.NewRecorder(), r)
			}()
			var dispatch context.Context
			select {
			case dispatch = <-started:
			case <-done:
				t.Fatal("manual run returned before dispatch")
			case <-ctx.Done():
				t.Fatal("manual run never reached dispatch")
			}
			next := t.TempDir()
			switched := make(chan error, 1)
			go func() {
				_, err := OpenFolder(l, next)
				switched <- err
			}()
			select {
			case err := <-switched:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("vault switch waited for the in-flight dispatch")
			}
			select {
			case <-dispatch.Done():
				if !errors.Is(dispatch.Err(), context.Canceled) {
					t.Errorf("switch did not cancel dispatch: %v", dispatch.Err())
				}
			case <-ctx.Done():
				t.Error("dispatch was not canceled")
			}
			reader, _ := old.store.Databases()
			if err := reader.PingContext(t.Context()); err != nil {
				t.Errorf("old store closed during dispatch: %v", err)
			}
			release()
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("manual run did not return")
			}
		})
	}
}

func TestLibrarySwitchCancelsPendingWorkflowPause(t *testing.T) {
	l := desktopLibrary(t)
	started := make(chan struct{})
	req := startLibraryWorkflow(t, l, index.WorkflowAgentResult{
		Track: func(func(string, string, string, bool)) {},
		SetPaused: func(ctx context.Context, _ bool) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	})
	oldAgent := l.host.ensureAgent()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := l.SetWorkflowPaused(ctx, req)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("pause did not reach the control")
	}
	if _, err := OpenFolder(l, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("switch did not cancel the in-flight RPC: %v", err)
	}
	if l.host.ensureAgent() == oldAgent {
		t.Fatal("new vault shares the retiring manager")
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
	if err := os.Mkdir(filepath.Join(first, ".wuwei"), 0700); err != nil {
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
			Anchors:   []string{"projects/Wuwei.md"},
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
