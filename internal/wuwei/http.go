package wuwei

import (
	"cmp"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"wuwei.local/app/internal/acp"
	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/semantic"
	"wuwei.local/app/internal/workflow"
)

var (
	errNoLibrary      = errors.New("请先打开一个 Markdown 文件夹")
	errLibraryChanged = errors.New("当前笔记库已切换，请重新打开笔记")
	errIndexing       = errors.New("请等 Markdown 索引建立完成后再生成向量")
	noteBody          = requestBody{16 << 20, "笔记写入请求格式错误", true}
	agentBody         = requestBody{256 << 10, "AI 助手请求格式错误", true}
	graphCompressors  = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed); return w }}
)

func emptyStatus() map[string]any {
	return map[string]any{"root": "", "name": "", "indexing": false, "revision": 0, "graph_revision": 0, "vectors": semantic.Status{}, "has_workflows": false}
}

func emptyGraph() index.Graph { return index.Graph{Nodes: []index.Node{}, Edges: []index.Edge{}} }

type IndexEvent struct {
	Root            string            `json:"root"`
	Revision        uint64            `json:"revision"`
	GraphRevision   int64             `json:"graph_revision"`
	Indexing        bool              `json:"indexing"`
	Paths           []string          `json:"paths"`
	PathsIncomplete bool              `json:"paths_incomplete,omitempty"`
	TopologyChanged bool              `json:"topology_changed"`
	Error           string            `json:"error,omitempty"`
	Issues          []index.LintIssue `json:"issues,omitempty"`
}

type DiagnosticsEvent struct {
	Root     string            `json:"root"`
	Revision uint64            `json:"revision"`
	Issues   []index.LintIssue `json:"issues"`
	Error    string            `json:"error,omitempty"`
}

func sseFrame(name string, v any) string {
	body, _ := json.Marshal(v)
	return fmt.Sprintf("event: %s\ndata: %s\n\n", name, body)
}

type application struct {
	workspace              workspaceState
	ctx                    context.Context
	cancel                 context.CancelFunc
	root                   string
	dataDir                string
	store                  *index.Store
	vectors                *semantic.Service
	autoVectors            bool
	mu                     sync.RWMutex
	indexing, lintRejected bool
	pending                map[string]struct{}
	indexErr, watchErr     string
	watchDone              <-chan struct{}
	indexDone              chan struct{}
	revision               uint64
	graphRevision          int64
	subscribers            map[chan string]struct{}
	desktopEvents          chan IndexEvent
	diagIssues             []index.LintIssue
	diagnostics            *diagnosticSubscriptions
	jobs                   sync.WaitGroup
}

// The current vault changes over the lifetime of a desktop MCP connection.
// Subscribers follow the host, while each notification uses the live vault's context.
type diagnosticSubscriptions struct {
	mu        sync.Mutex
	next      uint64
	listeners map[uint64]func(context.Context)
}

func (a *application) subscriptions() *diagnosticSubscriptions {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.diagnostics == nil {
		a.diagnostics = &diagnosticSubscriptions{listeners: make(map[uint64]func(context.Context))}
	}
	return a.diagnostics
}

func (d *diagnosticSubscriptions) listen(fn func(context.Context)) func() {
	d.mu.Lock()
	id := d.next
	d.next++
	d.listeners[id] = fn
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		delete(d.listeners, id)
		d.mu.Unlock()
	}
}

func (a *application) notifyDiagnosticsLocked() {
	a.workspace.signal()
	d := a.diagnostics
	if d == nil {
		return
	}
	d.mu.Lock()
	listeners := slices.Collect(maps.Values(d.listeners))
	d.mu.Unlock()
	if len(listeners) != 0 {
		a.jobs.Go(func() {
			for _, fn := range listeners {
				if a.ctx.Err() != nil {
					return
				}
				fn(a.ctx)
			}
		})
	}
}

func (a *application) startIndex() { a.scheduleIndex(nil) }

func (a *application) startVectors(ctx context.Context) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.indexing {
		return errIndexing
	}
	return a.vectors.Start(ctx)
}

func (a *application) scheduleIndex(paths []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return
	}
	if len(paths) > 0 && !slices.ContainsFunc(paths, func(p string) bool { return p != index.ViewsFilename && p != index.WorkflowsFilename }) {
		a.revision++
		a.publishIndex("index", index.SyncResult{}, a.indexing)
		return
	}
	if paths == nil {
		a.pending = map[string]struct{}{}
	} else if len(paths) > 0 && (a.pending == nil || len(a.pending) > 0) {
		if a.pending == nil {
			a.pending = make(map[string]struct{}, len(paths))
		}
		for _, p := range paths {
			a.pending[p] = struct{}{}
		}
	}
	if !a.indexing {
		a.indexing, a.indexErr, a.lintRejected, a.indexDone = true, "", false, make(chan struct{})
		a.jobs.Go(a.runIndex)
	}
}

func (a *application) runIndex() {
	a.mu.Lock()
	defer func() { a.indexing = false; close(a.indexDone); a.mu.Unlock() }()
	for retry := true; a.ctx.Err() == nil && a.pending != nil; {
		pending, initial := a.pending, a.revision == 0
		a.pending = nil
		a.mu.Unlock()
		res, err := a.store.Reconcile(a.ctx, a.root, slices.Collect(maps.Keys(pending)))
		if (err == nil || len(res.Paths) > 0) && a.autoVectors && (res.ChunksChanged || res.ExternalChanges || initial) {
			if verr := a.vectors.Start(a.ctx); verr != nil && !errors.Is(verr, semantic.ErrUnavailable) && a.ctx.Err() == nil {
				log.Printf("auto-vectors: %v", verr)
			}
		}
		a.mu.Lock()
		if err != nil {
			if a.ctx.Err() != nil {
				return
			}
			log.Printf("index: %v", err)
			a.indexErr = err.Error()
			lintErr, isLint := errors.AsType[*index.LintError](err)
			a.lintRejected = isLint
			if isLint {
				a.diagIssues = slices.Clone(lintErr.Issues)
			} else {
				a.diagIssues = nil
			}
			if len(res.Paths) > 0 {
				// Checked writes advanced the snapshot while other files remain rejected.
				a.graphRevision = res.GraphRevision
				a.revision++
				a.publishIndex("index", res, a.pending != nil)
				a.notifyDiagnosticsLocked()
				retry = true
				continue
			}
			arrived := a.pending != nil
			a.pending = map[string]struct{}{}
			if !retry && !arrived {
				a.publishIndex("index_error", index.SyncResult{}, false)
				a.notifyDiagnosticsLocked()
				break
			}
			retry = false
			a.mu.Unlock()
			select {
			case <-time.After(200 * time.Millisecond):
			case <-a.ctx.Done():
			}
			a.mu.Lock()
		} else {
			a.indexErr, a.lintRejected, a.diagIssues, a.graphRevision, retry = "", false, nil, res.GraphRevision, true
			a.revision++
			a.publishIndex("index", res, a.pending != nil)
			a.notifyDiagnosticsLocked()
		}
	}
}

func (a *application) indexEvent(indexing bool) IndexEvent {
	return IndexEvent{Root: a.root, Revision: a.revision, GraphRevision: a.graphRevision, Indexing: indexing, Paths: []string{}, Error: a.indexErr, Issues: slices.Clone(a.diagIssues)}
}

func (a *application) broadcastLocked(frame string) {
	for ch := range a.subscribers {
		select {
		case ch <- frame:
		default:
			close(ch)
			delete(a.subscribers, ch)
		}
	}
}

func (a *application) publishIndex(name string, res index.SyncResult, indexing bool) {
	if len(a.subscribers) == 0 && a.desktopEvents == nil {
		return
	}
	ev := a.indexEvent(indexing)
	ev.TopologyChanged, ev.PathsIncomplete = res.TopologyChanged, res.ExternalChanges || len(res.Paths) > 1024
	if len(res.Paths) > 0 {
		ev.Paths = res.Paths[:min(len(res.Paths), 1024)]
	}
	if a.desktopEvents != nil {
		select {
		case a.desktopEvents <- ev:
		default:
			select {
			case <-a.desktopEvents:
				ev.PathsIncomplete = true
			default:
			}
			a.desktopEvents <- ev
		}
	}
	if len(a.subscribers) > 0 {
		a.broadcastLocked(sseFrame(name, ev))
	}
}

func (a *application) close() {
	a.cancel()
	if a.watchDone != nil {
		<-a.watchDone
	}
	a.vectors.Close()
	a.jobs.Wait()
	a.store.Close()
}

func (a *application) watchStatus(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.watchErr = ""
	if err != nil {
		a.watchErr = err.Error()
	}
}

type libraryHost struct {
	ctx               context.Context
	data, modelDir    string
	autoVectors       bool
	switchMu          sync.Mutex
	mu                sync.RWMutex
	current           *application
	retiring          sync.WaitGroup
	agentMu           sync.Mutex
	agent             *acp.Manager
	acpCfg            *acp.Config
	agentConfigSource func() acp.Config
	mcpPort           int
	mcpToken          string
	watchOnce         sync.Once
}

func (h *libraryHost) getAgentConfig() acp.Config {
	h.agentMu.Lock()
	if source := h.agentConfigSource; source != nil {
		h.agentMu.Unlock()
		return source()
	}
	defer h.agentMu.Unlock()
	if h.acpCfg == nil {
		var cfg acp.Config
		if h.data != "" {
			if raw, err := os.ReadFile(filepath.Join(h.data, "agent.json")); err == nil {
				_ = json.Unmarshal(raw, &cfg)
			}
		}
		clean := acp.CleanConfig(cfg)
		h.acpCfg = &clean
	}
	return *h.acpCfg
}

func (h *libraryHost) setAgentConfig(cfg acp.Config) (acp.Config, error) {
	if err := cfg.ValidateCapabilities(); err != nil {
		return acp.Config{}, err
	}
	clean := acp.CleanConfig(cfg)
	h.agentMu.Lock()
	defer h.agentMu.Unlock()
	if h.data != "" {
		if err := os.MkdirAll(h.data, 0700); err != nil {
			return acp.Config{}, err
		}
		raw, err := json.Marshal(clean)
		if err != nil {
			return acp.Config{}, err
		}
		if err = os.WriteFile(filepath.Join(h.data, "agent.json"), raw, 0600); err != nil {
			return acp.Config{}, err
		}
	}
	h.acpCfg = &clean
	return clean, nil
}

func (h *libraryHost) activeRoot() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.current == nil {
		return ""
	}
	return h.current.root
}

func (h *libraryHost) activeApp() (*application, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.current == nil {
		return nil, errNoLibrary
	}
	return h.current, nil
}

func (a *application) broadcastSSE(name string, v any) {
	if a == nil {
		return
	}
	frame := sseFrame(name, v)
	a.mu.Lock()
	defer a.mu.Unlock()
	// The host cancels the owner before publishing a different vault.
	if a.ctx.Err() == nil {
		a.broadcastLocked(frame)
	}
}

func (h *libraryHost) setMCPInfo(port int, token string) {
	h.agentMu.Lock()
	h.mcpPort = port
	h.mcpToken = token
	h.agentMu.Unlock()
}

func (h *libraryHost) mcpInfoFor(root string) *acp.MCPInfo {
	info := h.mcpInfo()
	if info != nil {
		info.VaultRoot = root
	}
	return info
}

func (h *libraryHost) mcpInfo() *acp.MCPInfo {
	h.agentMu.Lock()
	port, token := h.mcpPort, h.mcpToken
	h.agentMu.Unlock()
	if port <= 0 {
		return nil
	}
	return &acp.MCPInfo{
		URL:   fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		Token: token,
		Port:  port,
	}
}

func (h *libraryHost) ensureAgent() *acp.Manager {
	h.mu.RLock()
	defer h.mu.RUnlock()
	h.agentMu.Lock()
	defer h.agentMu.Unlock()
	if h.agent == nil {
		h.agent = acp.NewManager(h.agentOptions(h.current))
	}
	return h.agent
}

func (h *libraryHost) agentOptions(owner *application) acp.Options {
	var root string
	if owner != nil {
		root = owner.root
	}
	return acp.Options{
		Workspace: h,
		HerdrOnly: true,
		MCPTarget: func() (string, string, string, error) {
			exe, err := os.Executable()
			if err != nil {
				return "", "", "", err
			}
			h.agentMu.Lock()
			model := h.modelDir
			h.agentMu.Unlock()
			return exe, root, model, nil
		},
		MCPInfo: func() *acp.MCPInfo { return h.mcpInfoFor(root) },
		Config:  h.getAgentConfig,
		Emit: func(ev acp.Event) {
			owner.broadcastSSE("agent", ev)
		},
		OnHerdrChange: func() {
			if owner != nil {
				owner.workspace.signal()
			}
			owner.broadcastSSE("herdr", map[string]bool{"changed": true})
		},
	}
}

func (h *libraryHost) open(root string) (string, error) {
	h.switchMu.Lock()
	defer h.switchMu.Unlock()
	if err := h.ctx.Err(); err != nil {
		return "", err
	}
	if !filepath.IsAbs(root) {
		return "", errors.New("请输入本机文件夹的绝对路径")
	}
	dir, err := filepath.EvalSymlinks(filepath.Clean(root))
	if err != nil {
		return "", fmt.Errorf("无法打开文件夹 %s: %w", root, err)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", cmp.Or(err, errors.New("请选择文件夹"))
	}
	old := h.current
	if old != nil && (old.root == dir || runtime.GOOS == "windows" && strings.EqualFold(old.root, dir)) {
		old.startIndex()
		return old.root, nil
	}
	dbPath, err := indexLocation(dir, h.data)
	if err != nil {
		return "", err
	}
	h.retiring.Wait()
	store, err := index.Open(dbPath)
	if err != nil {
		return "", fmt.Errorf("打开 SQLite 索引: %w", err)
	}
	reader, writer := store.Databases()
	ctx, cancel := context.WithCancel(h.ctx)
	next := &application{ctx: ctx, cancel: cancel, root: dir, dataDir: h.data, store: store, vectors: semantic.New(reader, writer, h.modelDir), autoVectors: h.autoVectors, graphRevision: store.GraphRevision()}
	// Keep each vault's dispatches on its own manager, including dispatches
	// already in flight when a switch starts.
	mgr := acp.NewManager(h.agentOptions(next))
	if old != nil {
		next.diagnostics = old.subscriptions()
	}
	store.SetWorkflowAgentRunner(func(ctx context.Context, root string, event workflow.EntityChange, action workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
		return h.dispatchWorkflowAgent(next, mgr, ctx, root, event.WorkflowID, action)
	})
	if next.watchDone, err = index.Watch(ctx, dir, next.scheduleIndex, next.watchStatus); err != nil {
		next.watchStatus(err)
	}
	h.mu.Lock()
	if old != nil {
		old.cancel()
	}
	// A manager created before the first vault opened has no owner.
	h.agentMu.Lock()
	retiringAgent := h.agent
	h.agent = mgr
	h.agentMu.Unlock()
	h.current = next
	next.startWorkflowScheduler()
	next.startIndex()
	h.mu.Unlock()
	if old != nil || retiringAgent != nil {
		h.retiring.Go(func() {
			if old != nil {
				old.close()
			}
			if retiringAgent != nil {
				retiringAgent.Retire()
			}
		})
	}
	return dir, nil
}

func (h *libraryHost) close() {
	h.switchMu.Lock()
	defer h.switchMu.Unlock()
	h.mu.Lock()
	old := h.current
	if old != nil {
		old.cancel()
	}
	h.current = nil
	h.agentMu.Lock()
	ag := h.agent
	h.agent = nil
	h.agentMu.Unlock()
	h.mu.Unlock()
	if old != nil {
		old.close()
	}
	h.retiring.Wait()
	if ag != nil {
		ag.Retire()
	}
}

func (h *libraryHost) choose(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root string `json:"root"`
	}
	if !(requestBody{32 << 10, "请输入 Markdown 文件夹路径", false}).decode(w, r, &input) {
		return
	}
	root, err := h.open(input.Root)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"root": root})
}

func (h *libraryHost) using(fn func(*application, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.mu.RLock()
		defer h.mu.RUnlock()
		if h.current != nil {
			fn(h.current, w, r)
			return
		}
		switch r.URL.Path {
		case "/api/status":
			writeJSON(w, http.StatusOK, emptyStatus())
		case "/api/graph":
			writeJSON(w, http.StatusOK, emptyGraph())
		default:
			apiError(w, http.StatusConflict, errNoLibrary)
		}
	}
}

func (h *libraryHost) events(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	a := h.current
	h.mu.RUnlock()
	if a == nil {
		apiError(w, http.StatusConflict, errNoLibrary)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	updates := make(chan string, 64)
	a.mu.Lock()
	if a.subscribers == nil {
		a.subscribers = make(map[chan string]struct{})
	}
	a.subscribers[updates] = struct{}{}
	snapshot := a.indexEvent(a.indexing)
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.subscribers, updates); a.mu.Unlock() }()

	rc := http.NewResponseController(w)
	send := func(frame string) error {
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
		defer rc.SetWriteDeadline(time.Time{})
		if _, err := io.WriteString(w, frame); err != nil {
			return err
		}
		return rc.Flush()
	}
	if send(sseFrame("status", snapshot)) != nil {
		return
	}
	hb := time.NewTicker(15 * time.Second)
	defer hb.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.ctx.Done():
			return
		case up, ok := <-updates:
			if !ok || send(up) != nil {
				return
			}
		case <-hb.C:
			if send(": keepalive\n\n") != nil {
				return
			}
		}
	}
}

func ObserveIndex(l *Library, emit func(IndexEvent)) {
	l.host.mu.RLock()
	a := l.host.current
	l.host.mu.RUnlock()
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.desktopEvents != nil {
		return
	}
	ch := make(chan IndexEvent, 1)
	a.desktopEvents = ch
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case ev := <-ch:
				emit(ev)
			}
		}
	}()
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func apiError(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func viewerOrigin(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", errors.New("viewer-origin must be an exact local HTTP origin")
	}
	if host := u.Hostname(); host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return "", errors.New("viewer-origin must use a loopback address or localhost")
	}
	return u.Scheme + "://" + u.Host, nil
}

func agentPost[Req any](h *libraryHost, status int, fn func(context.Context, *acp.Manager, Req) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req Req
		if !agentBody.decode(w, r, &req) {
			return
		}
		res, err := fn(r.Context(), h.ensureAgent(), req)
		if err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, status, res)
	}
}

func (h *libraryHost) handler(port, viewer string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/library", h.choose)
	mux.HandleFunc("GET /api/events", h.events)
	for _, route := range []string{"status", "note", "diagnose", "graph", "neighbors", "ancestors", "parent-cycle"} {
		mux.HandleFunc("GET /api/"+route, h.using((*application).read))
	}
	mux.HandleFunc("GET /api/workflows", h.using(func(a *application, w http.ResponseWriter, r *http.Request) {
		if root := r.URL.Query().Get("root"); root != "" && root != a.root {
			reportError(w, index.ErrInvalidEdit)
			return
		}
		view, err := a.store.Workflows(a.root)
		if err != nil {
			reportError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	}))
	mux.HandleFunc("PUT /api/workflows", h.using(post(saveWorkflows, noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/workflows/simulate", h.using(post(simulateWorkflow, noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/workflows/run", workflowPost(h, runScheduledWorkflow))
	mux.HandleFunc("POST /api/workflows/review", h.using(post(setWorkflowAcknowledged, noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/workflows/follow-up", h.using(post(workflowFollowUp, noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/workflows/pause", workflowPost(h, setWorkflowPaused))
	mux.HandleFunc("POST /api/views", h.using(post(saveSharedView, noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/views/delete", h.using(post(deleteSharedView, noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/edit", h.using(post(canvasOperation(canvasEdit), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/create", h.using(post(canvasOperation(canvasCreate), noteBody, http.StatusCreated)))
	mux.HandleFunc("POST /api/canvas/new", h.using(post(canvasOperation(createCanvasNote), noteBody, http.StatusCreated)))
	mux.HandleFunc("POST /api/canvas/workspace", h.using(post(canvasOperation(func(a *application, ctx context.Context, _ struct{}) (index.Workspace, error) {
		return a.store.Workspace(ctx, a.root)
	}), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/view-paths", h.using(post(canvasOperation(func(a *application, ctx context.Context, req index.ViewRequest) ([]string, error) {
		return a.store.ViewPaths(ctx, a.root, req)
	}), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/schema", h.using(post(canvasOperation(func(a *application, ctx context.Context, _ struct{}) (index.SchemaOverview, error) {
		return a.store.InspectSchema(ctx, a.root)
	}), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/explain", h.using(post(canvasOperation(func(a *application, ctx context.Context, req struct {
		Path string `json:"path"`
	}) (index.NoteSchemaExplanation, error) {
		return a.store.ExplainNote(ctx, a.root, req.Path)
	}), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/lint", h.using(post(canvasOperation(canvasLint), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/asset", h.using(post(canvasOperation(func(a *application, ctx context.Context, req assetRead) (string, error) {
		return index.ReadAsset(ctx, a.root, req.Origin, req.Target, req.Wiki)
	}), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/upload", h.using(post(canvasOperation(func(a *application, _ context.Context, req assetUpload) (string, error) {
		return index.SaveAsset(a.root, req.Folder, req.Name, req.Data)
	}), requestBody{44 << 20, "附件请求格式错误", true}, http.StatusCreated)))
	mux.HandleFunc("POST /api/note", h.using(post(writeNote((*index.Store).EditNote), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/note/create", h.using(post(writeNote((*index.Store).CreateNote), noteBody, http.StatusCreated)))
	mux.HandleFunc("POST /api/note/archive", h.using(post(archiveNote, noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/query", h.using(post(query, requestBody{64 << 10, "查询请求格式错误", false}, http.StatusOK)))
	mux.HandleFunc("POST /api/context", h.using(post(packContext, requestBody{64 << 10, "上下文请求格式错误", true}, http.StatusOK)))
	mux.HandleFunc("POST /api/reindex", h.using(func(a *application, w http.ResponseWriter, _ *http.Request) {
		a.startIndex()
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("POST /api/vectors", h.using(func(a *application, w http.ResponseWriter, r *http.Request) {
		if err := a.startVectors(r.Context()); err != nil {
			reportError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))

	if p, err := strconv.Atoi(port); err == nil && p > 0 {
		h.agentMu.Lock()
		h.mcpPort = p
		if h.mcpToken == "" {
			h.mcpToken = loadOrCreateMCPToken(h.data)
		}
		tok := h.mcpToken
		h.agentMu.Unlock()
		mux.Handle("/mcp", dynamicMCPHandler(h.activeApp, tok))
		h.workspaceRoutes(mux)
	}
	if h.data != "" && h.ctx != nil {
		h.watchOnce.Do(func() {
			_ = WatchWorkspaceActions(h.ctx, h.data, func() {
				a, err := h.activeApp()
				if err != nil {
					return
				}
				if actions, err := DrainWorkspaceActions(h.data, a.root); err == nil {
					for _, act := range actions {
						a.broadcastSSE("workspace", act)
					}
				}
			})
		})
	}

	okMap := map[string]bool{"ok": true}
	mux.HandleFunc("GET /api/mcp", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, h.mcpInfoFor(h.activeRoot()))
	})
	mux.HandleFunc("POST /api/workspace/state", func(w http.ResponseWriter, r *http.Request) {
		var snap WorkspaceStateSnapshot
		if !agentBody.decode(w, r, &snap) {
			return
		}
		if err := h.syncWorkspace(snap); err != nil {
			apiError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, okMap)
	})
	mux.HandleFunc("GET /api/workspace/actions", func(w http.ResponseWriter, _ *http.Request) {
		actions, err := DrainWorkspaceActions(h.data, h.activeRoot())
		if err != nil {
			apiError(w, http.StatusInternalServerError, err)
			return
		}
		if actions == nil {
			actions = []WorkspaceGroupAction{}
		}
		writeJSON(w, http.StatusOK, actions)
	})
	h.hostRoutes(mux)
	mux.HandleFunc("GET /api/agent/providers", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, h.ensureAgent().Providers()) })
	mux.HandleFunc("GET /api/agent/usage", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, h.ensureAgent().Usage(r.Context()))
	})
	mux.HandleFunc("GET /api/git/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, InspectGitStatus(r.Context(), h.activeRoot()))
	})
	mux.HandleFunc("GET /api/git/diff", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, InspectGitDiff(r.Context(), h.activeRoot()))
	})
	mux.HandleFunc("POST /api/git/pull", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, RunGitPull(r.Context(), h.activeRoot()))
	})
	mux.HandleFunc("POST /api/git/commit", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Message string   `json:"message"`
			Files   []string `json:"files,omitempty"`
		}
		if !agentBody.decode(w, r, &req) {
			return
		}
		writeJSON(w, http.StatusOK, RunGitCommit(r.Context(), h.activeRoot(), req.Message, req.Files))
	})
	mux.HandleFunc("POST /api/git/push", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, RunGitPush(r.Context(), h.activeRoot()))
	})
	mux.HandleFunc("POST /api/reveal", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		if !agentBody.decode(w, r, &req) {
			return
		}
		if err := RevealPath(h.activeRoot(), req.Path); err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, okMap)
	})
	mux.HandleFunc("GET /api/agent/herdr/models", func(w http.ResponseWriter, r *http.Request) {
		provider := r.URL.Query().Get("provider")
		if err := r.Context().Err(); err != nil {
			reportError(w, err)
			return
		}
		models, err := h.ensureAgent().HerdrModels(r.Context(), provider)
		if err != nil {
			switch {
			case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), r.Context().Err() != nil:
				apiError(w, http.StatusRequestTimeout, err)
			case provider != "herdr:agy" && provider != "herdr:codex":
				apiError(w, http.StatusBadRequest, err)
			default:
				apiError(w, http.StatusBadGateway, err)
			}
			return
		}
		writeJSON(w, http.StatusOK, models)
	})
	mux.HandleFunc("GET /api/agent/proxy", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, h.ensureAgent().Proxy()) })
	mux.HandleFunc("GET /api/agent/capabilities", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		ctx := acp.WithHostManager(r.Context(), h.ensureAgent())
		catalog, err := acp.DiscoverCapabilitiesForMachine(ctx, q.Get("kind"), h.activeRoot(), q.Get("machine"))
		if err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, catalog)
	})
	mux.HandleFunc("GET /api/agent/config", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, h.getAgentConfig()) })
	mux.HandleFunc("POST /api/agent/config", agentPost(h, http.StatusOK, func(_ context.Context, _ *acp.Manager, req acp.Config) (any, error) { return h.setAgentConfig(req) }))
	mux.HandleFunc("GET /api/agent/herdr", func(w http.ResponseWriter, r *http.Request) {
		root := cmp.Or(strings.TrimSpace(r.URL.Query().Get("root")), h.activeRoot())
		groupID := strings.TrimSpace(r.URL.Query().Get("group"))
		writeJSON(w, http.StatusOK, h.ensureAgent().Herdr(root, groupID))
	})
	mux.HandleFunc("GET /api/agent/herdr/external", func(w http.ResponseWriter, r *http.Request) {
		root := cmp.Or(strings.TrimSpace(r.URL.Query().Get("root")), h.activeRoot())
		groupID := strings.TrimSpace(r.URL.Query().Get("group"))
		list, err := h.ensureAgent().ExternalHerdr(root, groupID)
		if err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})
	mux.HandleFunc("POST /api/agent/herdr/bind", agentPost(h, http.StatusOK, func(ctx context.Context, m *acp.Manager, req acp.BindHerdrRequest) (any, error) {
		if req.VaultRoot == "" {
			req.VaultRoot = h.activeRoot()
		}
		return m.BindHerdr(ctx, req)
	}))
	mux.HandleFunc("POST /api/agent/herdr/unbind", agentPost(h, http.StatusOK, func(ctx context.Context, m *acp.Manager, req struct {
		Terminal string `json:"terminal"`
	}) (any, error) {
		return okMap, m.UnbindHerdr(ctx, req.Terminal)
	}))
	mux.HandleFunc("POST /api/agent/herdr/watch", agentPost(h, http.StatusOK, func(ctx context.Context, m *acp.Manager, req acp.HerdrWatchRequest) (any, error) {
		return m.WatchHerdr(ctx, req)
	}))
	mux.HandleFunc("POST /api/agent/herdr/spawn", agentPost(h, http.StatusCreated, func(ctx context.Context, m *acp.Manager, req acp.SpawnHerdrRequest) (any, error) {
		if req.VaultRoot == "" {
			req.VaultRoot = h.activeRoot()
		}
		return m.SpawnHerdr(ctx, req)
	}))
	mux.HandleFunc("POST /api/agent/herdr/kill", agentPost(h, http.StatusOK, func(ctx context.Context, m *acp.Manager, req struct {
		Terminal string `json:"terminal"`
	}) (any, error) {
		return okMap, m.KillHerdr(ctx, req.Terminal)
	}))
	mux.HandleFunc("POST /api/agent/herdr/kill-idle", agentPost(h, http.StatusOK, func(ctx context.Context, m *acp.Manager, req acp.KillIdleHerdrRequest) (any, error) {
		return m.KillIdleHerdr(ctx, req)
	}))
	mux.HandleFunc("POST /api/agent/herdr/machine/add", agentPost(h, http.StatusCreated, func(ctx context.Context, m *acp.Manager, req acp.AddMachineRequest) (any, error) {
		return m.AddHerdrMachine(ctx, req)
	}))
	mux.HandleFunc("POST /api/agent/herdr/machine/connect", agentPost(h, http.StatusOK, func(ctx context.Context, m *acp.Manager, req struct {
		Name string `json:"name"`
	}) (any, error) {
		return m.ConnectHerdrMachine(ctx, req.Name)
	}))
	mux.HandleFunc("POST /api/agent/herdr/machine/remove", agentPost(h, http.StatusOK, func(ctx context.Context, m *acp.Manager, req struct {
		Name string `json:"name"`
	}) (any, error) {
		return okMap, m.RemoveHerdrMachine(ctx, req.Name)
	}))
	mux.HandleFunc("POST /api/agent/herdr/focus", agentPost(h, http.StatusOK, func(_ context.Context, m *acp.Manager, req struct{ Terminal, Mode string }) (any, error) {
		return okMap, m.FocusHerdr(req.Terminal, req.Mode)
	}))
	mux.HandleFunc("POST /api/agent/herdr/keys", agentPost(h, http.StatusOK, func(_ context.Context, m *acp.Manager, req struct {
		Terminal string   `json:"terminal"`
		Keys     []string `json:"keys"`
	}) (any, error) {
		return okMap, m.SendHerdrKeys(req.Terminal, req.Keys)
	}))
	mux.HandleFunc("POST /api/agent/start", agentPost(h, http.StatusOK, func(ctx context.Context, m *acp.Manager, req acp.StartRequest) (any, error) { return m.Start(ctx, req) }))
	mux.HandleFunc("POST /api/agent/prompt", agentPost(h, http.StatusAccepted, func(ctx context.Context, m *acp.Manager, req acp.PromptRequest) (any, error) {
		return map[string]bool{"accepted": true}, m.Prompt(ctx, req)
	}))
	mux.HandleFunc("POST /api/agent/cancel", agentPost(h, http.StatusOK, func(_ context.Context, m *acp.Manager, req struct {
		CardID string `json:"card_id"`
		TurnID string `json:"turn_id"`
	}) (any, error) {
		return okMap, m.Cancel(req.CardID, req.TurnID)
	}))
	mux.HandleFunc("POST /api/agent/policy", agentPost(h, http.StatusOK, func(_ context.Context, m *acp.Manager, req struct {
		CardID string `json:"card_id"`
		Policy string `json:"policy"`
	}) (any, error) {
		return okMap, m.SetPolicy(req.CardID, req.Policy)
	}))
	mux.HandleFunc("POST /api/agent/permission", agentPost(h, http.StatusOK, func(_ context.Context, m *acp.Manager, req struct {
		RequestID string `json:"request_id"`
		OptionID  string `json:"option_id"`
	}) (any, error) {
		return okMap, m.RespondPermission(req.RequestID, req.OptionID)
	}))
	mux.HandleFunc("POST /api/agent/close", agentPost(h, http.StatusOK, func(_ context.Context, m *acp.Manager, req struct {
		CardID string `json:"card_id"`
	}) (any, error) {
		return okMap, m.Close(req.CardID)
	}))

	mux.Handle("/api/", http.NotFoundHandler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"service": "wuwei", "status": "/api/status", "events": "/api/events", "graph": "/api/graph", "query": "/api/query"})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, reqPort, err := net.SplitHostPort(r.Host)
		if err != nil || reqPort != port || (host != "127.0.0.1" && !strings.EqualFold(host, "localhost")) {
			http.Error(w, "Local requests only", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			origin := r.Header.Get("Origin")
			w.Header().Add("Vary", "Origin")
			if origin != "" && !strings.EqualFold(origin, "http://"+r.Host) {
				if viewer == "" || origin != viewer {
					apiError(w, http.StatusForbidden, errors.New("未授权的浏览器来源"))
					return
				}
				w.Header().Set("Access-Control-Allow-Origin", viewer)
				if r.Method == http.MethodOptions {
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT")
					w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Wuwei-Request")
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			if (r.Method == http.MethodPost || r.Method == http.MethodPut) && r.Header.Get("X-Wuwei-Request") != "1" {
				apiError(w, http.StatusForbidden, errors.New("写入请求须包含 X-Wuwei-Request: 1"))
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

type requestBody struct {
	limit          int64
	message        string
	reportTooLarge bool
}

func (b requestBody) decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, b.limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		if err = dec.Decode(&struct{}{}); err == io.EOF {
			return true
		}
	}
	if tooLarge, ok := errors.AsType[*http.MaxBytesError](err); ok && b.reportTooLarge {
		apiError(w, http.StatusRequestEntityTooLarge, tooLarge)
	} else {
		apiError(w, http.StatusBadRequest, errors.New(b.message))
	}
	return false
}

func workflowPost[Req, Res any](h *libraryHost, run operation[Req, Res]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req Req
		if !noteBody.decode(w, r, &req) {
			return
		}
		res, err := pinnedWorkflowCall(h, r.Context(), req, run)
		if errors.Is(err, errNoLibrary) {
			apiError(w, http.StatusConflict, err)
		} else if err != nil {
			reportError(w, err)
		} else {
			writeJSON(w, http.StatusOK, res)
		}
	}
}

func post[Req, Res any](run operation[Req, Res], body requestBody, status int) func(*application, http.ResponseWriter, *http.Request) {
	return func(a *application, w http.ResponseWriter, r *http.Request) {
		var req Req
		if !body.decode(w, r, &req) {
			return
		}
		if res, err := run(a, r.Context(), req); err == nil {
			writeJSON(w, status, res)
		} else if code, problem := noteProblem(err); code != 0 {
			writeJSON(w, code, problem)
		} else {
			reportError(w, err)
		}
	}
}

func (a *application) status(ctx context.Context) (any, error) {
	vectors, err := a.vectors.Status(ctx)
	if err != nil {
		return nil, err
	}
	hasWorkflows := index.HasWorkflows(a.root)
	a.mu.RLock()
	defer a.mu.RUnlock()
	return map[string]any{"root": a.root, "name": filepath.Base(a.root), "indexing": a.indexing, "error": a.indexErr,
		"revision": a.revision, "graph_revision": a.graphRevision, "vectors": vectors, "watchError": a.watchErr, "has_workflows": hasWorkflows}, nil
}

func parameter(q url.Values, name string, fallback int, allowEmpty bool) int {
	if !q.Has(name) || allowEmpty && q.Get(name) == "" {
		return fallback
	}
	if n, err := strconv.Atoi(q.Get(name)); err == nil {
		return n
	}
	return -1
}

type badParameter string

func (e badParameter) Error() string { return string(e) }

func (a *application) read(w http.ResponseWriter, r *http.Request) {
	data, err := a.get(r.Context(), r.URL.Path, r.URL.Query())
	if err != nil {
		reportError(w, err)
		return
	}
	if r.URL.Path == "/api/graph" {
		w.Header().Add("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			zip := graphCompressors.Get().(*gzip.Writer)
			zip.Reset(w)
			_ = json.NewEncoder(zip).Encode(data)
			_ = zip.Close()
			zip.Reset(io.Discard)
			graphCompressors.Put(zip)
			return
		}
	}
	writeJSON(w, http.StatusOK, data)
}

func (a *application) note(ctx context.Context, path string) (any, error) {
	if path == "" {
		return nil, badParameter("缺少笔记路径")
	}
	return a.store.Note(ctx, path)
}

func (a *application) get(ctx context.Context, route string, q url.Values) (any, error) {
	path := q.Get("path")
	switch route {
	case "/api/status":
		return a.status(ctx)
	case "/api/diagnose":
		limit := parameter(q, "limit", 100, true)
		if limit < 1 || limit > 1000 {
			return nil, badParameter("limit must be between 1 and 1000")
		}
		return a.store.DiagnoseVault(ctx, a.root, index.DiagnoseRequest{Limit: limit})
	case "/api/note":
		return a.note(ctx, path)
	case "/api/neighbors", "/api/ancestors":
		if path == "" {
			return nil, badParameter("missing note path")
		}
	}
	filter := index.EdgeFilter{IncludeRelations: q["include_relations"], ExcludeRelations: q["exclude_relations"], IncludeHierarchies: q["include_hierarchies"], ExcludeHierarchies: q["exclude_hierarchies"]}
	if q.Has("is_hierarchy") {
		h, err := strconv.ParseBool(q.Get("is_hierarchy"))
		if err != nil {
			return nil, badParameter("is_hierarchy must be a boolean")
		}
		filter.IsHierarchy = &h
	}
	switch route {
	case "/api/graph":
		center, hops, limit := q.Get("center"), parameter(q, "hops", 2, false), parameter(q, "limit", 500, false)
		if (center == "" && (q.Has("center") || q.Has("hops") || q.Has("limit"))) || hops < 0 || hops > 6 || limit < 1 || limit > 5000 {
			return nil, badParameter("invalid graph query parameters")
		}
		return a.store.InspectGraph(ctx, index.GraphRequest{Center: center, Hops: hops, Limit: limit, EdgeFilter: filter})
	case "/api/neighbors":
		offset, limit := parameter(q, "offset", 0, true), parameter(q, "limit", 50, true)
		if offset < 0 || limit < 1 || limit > 200 {
			return nil, badParameter("invalid neighbors pagination")
		}
		return a.store.Neighbors(ctx, path, offset, limit, filter)
	case "/api/ancestors":
		items, err := a.store.Ancestors(ctx, path, q.Get("scope"), filter)
		return map[string]any{"items": items}, err
	case "/api/parent-cycle":
		cycle, err := a.store.ParentCycle(ctx, path, q.Get("scope"), filter)
		return map[string]any{"cycle": cycle}, err
	}
	return nil, sql.ErrNoRows
}

func reportError(w http.ResponseWriter, err error) {
	_, invalid := err.(badParameter)
	switch {
	case invalid, errors.Is(err, index.ErrInvalidQuery), errors.Is(err, index.ErrInvalidEdit):
		apiError(w, http.StatusBadRequest, err)
	case errors.Is(err, sql.ErrNoRows):
		apiError(w, http.StatusNotFound, errors.New("索引中找不到这篇笔记"))
	case errors.Is(err, errIndexing), errors.Is(err, index.ErrNoteExists), errors.Is(err, semantic.ErrUnavailable), errors.Is(err, semantic.ErrNotReady):
		apiError(w, http.StatusConflict, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		apiError(w, http.StatusRequestTimeout, err)
	default:
		if se, ok := errors.AsType[*sqlite.Error](err); ok && (se.Code()&0xff == sqlite3.SQLITE_BUSY || se.Code()&0xff == sqlite3.SQLITE_LOCKED) {
			w.Header().Set("Retry-After", "1")
			apiError(w, http.StatusServiceUnavailable, errors.New("索引暂时繁忙，请稍后重试"))
			return
		}
		log.Printf("api: %v", err)
		apiError(w, http.StatusInternalServerError, errors.New("服务器内部错误"))
	}
}

type lintResult struct {
	Issues []index.LintIssue `json:"issues"`
}

type SaveResult struct {
	WorkflowActions []workflow.WorkflowRecord `json:"workflow_actions,omitempty"`
	ContentHash     string                    `json:"content_hash"`
	Conflict        *index.EditConflict       `json:"conflict,omitempty"`
}

type canvasRequest[T any] struct {
	Root string `json:"root"`
	Note T      `json:"note"`
}

type assetUpload struct{ Folder, Name, Data string }

type assetRead struct {
	Origin, Target string
	Wiki           bool
}

type operation[Req, Res any] func(*application, context.Context, Req) (Res, error)

func noteProblem(err error) (int, any) {
	if full, ok := errors.AsType[*index.EditConflict](err); ok {
		return http.StatusConflict, struct {
			Error string `json:"error"`
			*index.EditConflict
		}{full.Error(), full}
	}
	if hash, ok := errors.AsType[*index.HashConflict](err); ok {
		return http.StatusConflict, struct {
			Error string `json:"error"`
			*index.HashConflict
		}{hash.Error(), hash}
	}
	if lint, ok := errors.AsType[*index.LintError](err); ok {
		return http.StatusUnprocessableEntity, lintResult{lint.Issues}
	}
	return 0, nil
}

type sharedViewSave struct {
	Root string         `json:"root"`
	View index.ViewRule `json:"view"`
}

type sharedViewDelete struct {
	Root string `json:"root"`
	Name string `json:"name"`
}

func saveSharedView(a *application, _ context.Context, req sharedViewSave) ([]index.ViewRule, error) {
	if req.Root != a.root {
		return nil, index.ErrInvalidEdit
	}
	views, err := a.store.SaveSharedView(a.root, req.View)
	if err == nil {
		a.scheduleIndex([]string{index.ViewsFilename})
	}
	return views, err
}

func deleteSharedView(a *application, _ context.Context, req sharedViewDelete) ([]index.ViewRule, error) {
	if req.Root != a.root {
		return nil, index.ErrInvalidEdit
	}
	views, err := a.store.DeleteSharedView(a.root, req.Name)
	if err == nil {
		a.scheduleIndex([]string{index.ViewsFilename})
	}
	return views, err
}

func saveWorkflows(a *application, _ context.Context, req index.WorkflowSave) (index.WorkflowView, error) {
	view, err := a.store.SaveWorkflows(a.root, req)
	if err == nil {
		a.scheduleIndex([]string{index.WorkflowsFilename})
	}
	return view, err
}

func simulateWorkflow(a *application, ctx context.Context, req index.WorkflowSimulation) (workflow.WorkflowPlan, error) {
	if _, err := a.awaitSnapshot(ctx); err != nil {
		return workflow.WorkflowPlan{}, err
	}
	return a.store.SimulateWorkflow(ctx, a.root, req)
}

// Wait for the first baseline before accepting a create in a workflow vault.
// Otherwise the first import and a newly written note can be indistinguishable.
func (a *application) beforeWrite(ctx context.Context) (int64, error) {
	if a.store.GraphRevision() == 0 && index.HasWorkflows(a.root) {
		if _, err := a.awaitSnapshot(ctx); err != nil {
			return 0, err
		}
	}
	return a.store.GraphRevision(), nil
}

// Preserve asynchronous writes for vaults without rules. When rules are
// present wait for the same indexing job as canvas saves and collect its hints.
func (a *application) indexWrites(ctx context.Context, before int64, paths []string, wait bool, results ...*index.EditResult) {
	if !wait && !index.HasWorkflows(a.root) {
		a.scheduleIndex(paths)
		return
	}
	a.indexCanvas(ctx, paths)
	for _, r := range results {
		r.WorkflowActions = a.store.WorkflowResults(before, r.Path, r.ContentHash)
	}
}

func writeNote[Req any](write func(*index.Store, context.Context, string, Req) (index.EditResult, error)) operation[Req, index.EditResult] {
	return func(a *application, ctx context.Context, req Req) (index.EditResult, error) {
		before, err := a.beforeWrite(ctx)
		if err != nil {
			return index.EditResult{}, err
		}
		res, err := write(a.store, ctx, a.root, req)
		if err == nil && res.Updated {
			a.indexWrites(ctx, before, []string{res.Path}, false, &res)
		}
		return res, err
	}
}

func batchEdit(a *application, ctx context.Context, req index.BatchEditRequest) (index.BatchEditResult, error) {
	before, err := a.beforeWrite(ctx)
	if err != nil {
		return index.BatchEditResult{}, err
	}
	res, err := a.store.BatchEdit(ctx, a.root, req)
	if err == nil {
		var updated []string
		var results []*index.EditResult
		for i, r := range res.Results {
			if r.Updated {
				updated = append(updated, r.Path)
				results = append(results, &res.Results[i])
			}
		}
		if len(updated) > 0 {
			a.indexWrites(ctx, before, updated, false, results...)
		}
	}
	return res, err
}

func archiveNote(a *application, ctx context.Context, req index.ArchiveRequest) (index.ArchiveResult, error) {
	res, err := a.store.ArchiveNote(ctx, a.root, req)
	if res.Path != "" {
		a.scheduleIndex([]string{res.SourcePath, res.Path})
	}
	return res, err
}

func moveNote(a *application, ctx context.Context, req index.ArchiveRequest) (index.ArchiveResult, error) {
	res, err := a.store.MoveNote(ctx, a.root, req)
	if err == nil && res.Path != "" {
		a.scheduleIndex(nil)
	}
	return res, err
}

func query(a *application, ctx context.Context, req index.QueryRequest) (index.QueryResult, error) {
	return a.store.Query(ctx, a.root, req, a.vectors)
}

func packContext(a *application, ctx context.Context, req index.ContextRequest) (index.PackedContext, error) {
	return a.store.PackContext(ctx, a.root, req, a.vectors)
}

func canvasOperation[Req, Res any](run operation[Req, Res]) operation[canvasRequest[Req], Res] {
	return func(a *application, ctx context.Context, req canvasRequest[Req]) (Res, error) {
		if req.Root != a.root {
			var zero Res
			return zero, index.ErrInvalidEdit
		}
		return run(a, ctx, req.Note)
	}
}

func canvasEdit(a *application, ctx context.Context, req index.EditRequest) (SaveResult, error) {
	before, err := a.beforeWrite(ctx)
	if err != nil {
		return SaveResult{}, err
	}
	res, err := a.store.EditNote(ctx, a.root, req)
	if conflict, ok := errors.AsType[*index.EditConflict](err); ok {
		return SaveResult{Conflict: conflict}, nil
	}
	if err == nil && res.Updated {
		a.indexWrites(ctx, before, []string{res.Path}, true, &res)
	}
	return SaveResult{ContentHash: res.ContentHash, WorkflowActions: res.WorkflowActions}, err
}

func canvasCreate(a *application, ctx context.Context, req index.CreateRequest) (index.EditResult, error) {
	before, err := a.beforeWrite(ctx)
	if err != nil {
		return index.EditResult{}, err
	}
	res, err := a.store.CreateNote(ctx, a.root, req)
	if err == nil {
		a.indexWrites(ctx, before, []string{res.Path}, true, &res)
	}
	return res, err
}

func createCanvasNote(a *application, ctx context.Context, req index.CanvasNoteRequest) (index.EditResult, error) {
	before, err := a.beforeWrite(ctx)
	if err != nil {
		return index.EditResult{}, err
	}
	res, err := a.store.CreateCanvasNote(ctx, a.root, req)
	if err == nil {
		paths := []string{res.Path}
		if req.Source != "" && !req.Reverse {
			paths = append(paths, req.Source)
		}
		a.indexWrites(ctx, before, paths, true, &res)
	}
	return res, err
}

func canvasLint(a *application, ctx context.Context, req index.LintRequest) ([]index.LintIssue, error) {
	issues, err := a.store.LintVault(ctx, a.root, req)
	if issues == nil {
		issues = []index.LintIssue{}
	}
	return issues, err
}

type Library struct {
	host   libraryHost
	cancel context.CancelFunc
}

func NewLibrary(ctx context.Context, data, model string) *Library {
	ctx, cancel := context.WithCancel(ctx)
	return &Library{host: libraryHost{ctx: ctx, data: data, modelDir: model}, cancel: cancel}
}

func OpenFolder(l *Library, root string) (string, error) { return l.host.open(root) }

// CloseFolder releases the active vault while keeping the library available for another OpenFolder.
func CloseFolder(l *Library)  { l.host.close() }
func CloseLibrary(l *Library) { l.cancel(); l.host.close() }

// SetAgentConfigSource lets the desktop supply its live preferences without
// exposing a configuration callback on the Library RPC bridge.
func SetAgentConfigSource(l *Library, source func() acp.Config) {
	l.host.agentMu.Lock()
	defer l.host.agentMu.Unlock()
	l.host.agentConfigSource = source
}

func ConfigureModel(l *Library, dir string) {
	h := &l.host
	h.switchMu.Lock()
	defer h.switchMu.Unlock()
	h.agentMu.Lock()
	h.modelDir = dir
	h.agentMu.Unlock()
	if h.current == nil {
		return
	}
	reader, writer := h.current.store.Databases()
	next := semantic.New(reader, writer, dir)
	h.mu.Lock()
	old := h.current.vectors
	h.current.vectors = next
	h.mu.Unlock()
	old.Close()
}

func libraryCall[T any](l *Library, ctx context.Context, run func(*application, context.Context) (T, error)) (T, error) {
	h := &l.host
	h.mu.RLock()
	defer h.mu.RUnlock()
	var zero T
	if err := cmp.Or(ctx.Err(), h.ctx.Err()); err != nil {
		return zero, err
	}
	if h.current == nil {
		return zero, errNoLibrary
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	return run(h.current, ctx)
}

func workspaceCall[T any](l *Library, ctx context.Context, root string, run func(*application, context.Context) (T, error)) (T, error) {
	return libraryCall(l, ctx, func(a *application, ctx context.Context) (T, error) {
		if a.root != root {
			var zero T
			return zero, errLibraryChanged
		}
		return run(a, ctx)
	})
}

func desktopWrite[Req, Res any](l *Library, ctx context.Context, root string, req Req, run func(*index.Store, context.Context, string, Req) (Res, error), paths ...string) (Res, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (Res, error) {
		res, err := run(a.store, ctx, a.root, req)
		if err == nil {
			a.indexCanvas(ctx, paths)
		}
		return res, err
	})
}

func (a *application) indexCanvas(ctx context.Context, paths []string) {
	a.scheduleIndex(paths)
	a.mu.RLock()
	done := a.indexDone
	a.mu.RUnlock()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (l *Library) Status(ctx context.Context) (any, error) {
	if s, err := libraryCall(l, ctx, (*application).status); err != errNoLibrary {
		return s, err
	}
	return emptyStatus(), nil
}
func (l *Library) Graph(ctx context.Context) (any, error) {
	if g, err := libraryCall(l, ctx, func(a *application, ctx context.Context) (index.Graph, error) { return a.store.Graph(ctx) }); err != errNoLibrary {
		return g, err
	}
	return emptyGraph(), nil
}
func (l *Library) Note(ctx context.Context, path string) (any, error) {
	return libraryCall(l, ctx, func(a *application, ctx context.Context) (any, error) { return a.note(ctx, path) })
}
func (l *Library) Query(ctx context.Context, req index.QueryRequest) (index.QueryResult, error) {
	return libraryCall(l, ctx, func(a *application, ctx context.Context) (index.QueryResult, error) { return query(a, ctx, req) })
}
func (l *Library) Reindex(ctx context.Context) error {
	_, err := libraryCall(l, ctx, func(a *application, _ context.Context) (struct{}, error) { a.startIndex(); return struct{}{}, nil })
	return err
}
func (l *Library) Vectors(ctx context.Context) error {
	_, err := libraryCall(l, ctx, func(a *application, ctx context.Context) (struct{}, error) { return struct{}{}, a.startVectors(ctx) })
	return err
}
func (l *Library) CreateCanvasNote(ctx context.Context, root string, req index.CanvasNoteRequest) (index.EditResult, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.EditResult, error) {
		return createCanvasNote(a, ctx, req)
	})
}
func (l *Library) EditNote(ctx context.Context, root string, req index.EditRequest) (SaveResult, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (SaveResult, error) { return canvasEdit(a, ctx, req) })
}
func (l *Library) CreateNote(ctx context.Context, root string, req index.CreateRequest) (index.EditResult, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.EditResult, error) { return canvasCreate(a, ctx, req) })
}
func (l *Library) ArchiveNote(ctx context.Context, root string, req index.ArchiveRequest) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, req, (*index.Store).ArchiveNote, req.Path, req.Destination)
}
func (l *Library) MoveNote(ctx context.Context, root string, req index.ArchiveRequest) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, req, (*index.Store).MoveNote)
}
func (l *Library) RenameNote(ctx context.Context, root string, req index.ArchiveRequest) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, req, (*index.Store).RenameNote)
}
func (l *Library) RenameFolder(ctx context.Context, root, from, to string) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, from, func(s *index.Store, ctx context.Context, root, from string) (index.ArchiveResult, error) {
		return s.RenameFolder(ctx, root, from, to)
	})
}
func (l *Library) TrashNote(ctx context.Context, root, path, hash string) (index.ArchiveResult, error) {
	return desktopWrite(l, ctx, root, path, func(s *index.Store, ctx context.Context, root, p string) (index.ArchiveResult, error) {
		return s.TrashNote(ctx, root, p, hash)
	}, path)
}
func (l *Library) CreateFolder(ctx context.Context, root, path string) error {
	_, err := workspaceCall(l, ctx, root, func(a *application, _ context.Context) (struct{}, error) {
		return struct{}{}, index.CreateFolder(a.root, path)
	})
	return err
}
func (l *Library) LintVault(ctx context.Context, root string, req index.LintRequest) ([]index.LintIssue, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) ([]index.LintIssue, error) { return canvasLint(a, ctx, req) })
}
func (l *Library) Workspace(ctx context.Context, root string) (index.Workspace, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.Workspace, error) {
		return a.store.Workspace(ctx, a.root)
	})
}
func (l *Library) ViewPaths(ctx context.Context, root string, view index.ViewRequest) ([]string, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) ([]string, error) {
		return a.store.ViewPaths(ctx, a.root, view)
	})
}
func (l *Library) SaveSharedView(ctx context.Context, root string, view index.ViewRule) ([]index.ViewRule, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) ([]index.ViewRule, error) {
		return saveSharedView(a, ctx, sharedViewSave{Root: root, View: view})
	})
}
func (l *Library) DeleteSharedView(ctx context.Context, root, name string) ([]index.ViewRule, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) ([]index.ViewRule, error) {
		return deleteSharedView(a, ctx, sharedViewDelete{Root: root, Name: name})
	})
}
func (l *Library) Workflows(ctx context.Context, root string) (index.WorkflowView, error) {
	return workspaceCall(l, ctx, root, func(a *application, _ context.Context) (index.WorkflowView, error) { return a.store.Workflows(a.root) })
}

func (l *Library) SaveWorkflows(ctx context.Context, req index.WorkflowSave) (index.WorkflowView, error) {
	return workspaceCall(l, ctx, req.Root, func(a *application, ctx context.Context) (index.WorkflowView, error) {
		return saveWorkflows(a, ctx, req)
	})
}

func (l *Library) SimulateWorkflow(ctx context.Context, req index.WorkflowSimulation) (workflow.WorkflowPlan, error) {
	return workspaceCall(l, ctx, req.Root, func(a *application, ctx context.Context) (workflow.WorkflowPlan, error) {
		return simulateWorkflow(a, ctx, req)
	})
}

func (l *Library) RunWorkflow(ctx context.Context, req WorkflowRunRequest) (workflow.WorkflowPlan, error) {
	return pinnedWorkflowCall(&l.host, ctx, req, func(a *application, ctx context.Context, req WorkflowRunRequest) (workflow.WorkflowPlan, error) {
		if a.root != req.Root {
			return workflow.WorkflowPlan{}, errLibraryChanged
		}
		return runScheduledWorkflow(a, ctx, req)
	})
}

func workflowFollowUp(a *application, _ context.Context, req index.WorkflowFollowUpRequest) (index.WorkflowFollowUpState, error) {
	if req.Root != a.root {
		return index.WorkflowFollowUpState{}, index.ErrInvalidEdit
	}
	return a.store.WorkflowFollowUp(req)
}

func (l *Library) WorkflowFollowUp(ctx context.Context, req index.WorkflowFollowUpRequest) (index.WorkflowFollowUpState, error) {
	return workspaceCall(l, ctx, req.Root, func(a *application, ctx context.Context) (index.WorkflowFollowUpState, error) {
		return workflowFollowUp(a, ctx, req)
	})
}

func (l *Library) SetWorkflowAcknowledged(ctx context.Context, req WorkflowReviewRequest) (index.WorkflowView, error) {
	return workspaceCall(l, ctx, req.Root, func(a *application, ctx context.Context) (index.WorkflowView, error) {
		return setWorkflowAcknowledged(a, ctx, req)
	})
}

func (l *Library) SetWorkflowPaused(ctx context.Context, req WorkflowPauseRequest) (index.WorkflowView, error) {
	return pinnedWorkflowCall(&l.host, ctx, req, setWorkflowPaused)
}

func (l *Library) InspectSchema(ctx context.Context, root string) (index.SchemaOverview, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.SchemaOverview, error) {
		return a.store.InspectSchema(ctx, a.root)
	})
}
func (l *Library) ExplainNote(ctx context.Context, root, path string) (index.NoteSchemaExplanation, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.NoteSchemaExplanation, error) {
		return a.store.ExplainNote(ctx, a.root, path)
	})
}
func (l *Library) SaveAsset(ctx context.Context, root, folder, name, data string) (string, error) {
	return workspaceCall(l, ctx, root, func(a *application, _ context.Context) (string, error) {
		return index.SaveAsset(a.root, folder, name, data)
	})
}
func (l *Library) ReadAsset(ctx context.Context, root, origin, target string, wiki bool) (string, error) {
	return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (string, error) {
		return index.ReadAsset(ctx, a.root, origin, target, wiki)
	})
}
func (l *Library) Replace(ctx context.Context, root, find, replacement, token string) (index.ReplaceResult, error) {
	run := func(s *index.Store, ctx context.Context, root, tok string) (index.ReplaceResult, error) {
		return s.Replace(ctx, root, find, replacement, tok)
	}
	if token == "" {
		return workspaceCall(l, ctx, root, func(a *application, ctx context.Context) (index.ReplaceResult, error) {
			return run(a.store, ctx, a.root, "")
		})
	}
	return desktopWrite(l, ctx, root, token, run)
}
