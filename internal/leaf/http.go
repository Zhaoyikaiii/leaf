package leaf

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"leaf.local/app/internal/index"
	"leaf.local/app/internal/semantic"
)

type application struct {
	ctx         context.Context
	cancel      context.CancelFunc
	root        string
	store       *index.Store
	vectors     *semantic.Service
	autoVectors bool

	mu            sync.RWMutex
	indexing      bool
	pending       map[string]struct{} // nil: idle, empty: full scan, populated: changed paths
	indexErr      string
	lintRejected  bool
	watchErr      string
	watchDone     <-chan struct{}
	indexDone     chan struct{}
	revision      uint64
	graphRevision int64
	subscribers   map[chan string]struct{}
	desktopEvents chan IndexEvent
	jobs          sync.WaitGroup
}

func (a *application) startIndex() {
	a.scheduleIndex(nil)
}

var errIndexing = errors.New("请等 Markdown 索引建立完成后再生成向量")

func (a *application) startVectors(ctx context.Context) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.indexing {
		return errIndexing
	}
	return a.vectors.Start(ctx)
}

// A nil batch requests a full reconciliation. Events that arrive during a
// transaction stay queued for the next one, including a manual reindex.
func (a *application) scheduleIndex(paths []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return
	}
	// 共享视图变化只需通知客户端重新读取工作区，不触发索引或覆盖已有的校验错误。
	if len(paths) > 0 && !slices.ContainsFunc(paths, func(p string) bool { return p != index.ViewsFilename }) {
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
		for _, path := range paths {
			a.pending[path] = struct{}{}
		}
	}
	if !a.indexing {
		a.indexing = true
		a.indexErr, a.lintRejected = "", false
		a.indexDone = make(chan struct{})
		a.jobs.Go(a.runIndex)
	}
}

func (a *application) runIndex() {
	a.mu.Lock()
	defer func() {
		a.indexing = false
		close(a.indexDone)
		a.mu.Unlock()
	}()
	retry := true
	for a.ctx.Err() == nil && a.pending != nil {
		pending := a.pending
		a.pending = nil
		initial := a.revision == 0
		a.mu.Unlock()
		// A full scan clears pending, so collecting its keys yields nil.
		paths := slices.Collect(maps.Keys(pending))
		result, err := a.store.Reconcile(a.ctx, a.root, paths)
		if err == nil && a.autoVectors && (result.ChunksChanged || result.ExternalChanges || initial) {
			if err := a.vectors.Start(a.ctx); err != nil && !errors.Is(err, semantic.ErrUnavailable) && a.ctx.Err() == nil {
				log.Printf("auto-vectors: %v", err)
			}
		}
		a.mu.Lock()
		if err != nil {
			if a.ctx.Err() != nil {
				return
			}
			log.Printf("index: %v", err)
			a.indexErr = err.Error()
			_, a.lintRejected = errors.AsType[*index.LintError](err)
			// The entire transaction rolled back. Reconcile all files once,
			// including the failed batch; retry on the next event if it persists.
			arrived := a.pending != nil
			a.pending = map[string]struct{}{}
			if !retry && !arrived {
				a.publishIndex("index_error", index.SyncResult{}, false)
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
			a.indexErr, a.lintRejected = "", false
			a.revision++
			a.graphRevision = result.GraphRevision
			a.publishIndex("index", result, a.pending != nil)
			retry = true
		}
	}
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
	host := u.Hostname()
	if host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return "", errors.New("viewer-origin must use a loopback address or localhost")
	}
	return u.Scheme + "://" + u.Host, nil
}

func (host *libraryHost) handler(port, viewer string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/library", host.choose)
	mux.HandleFunc("GET /api/events", host.events)
	for _, route := range []string{"status", "note", "diagnose", "graph", "neighbors", "ancestors", "parent-cycle"} {
		mux.HandleFunc("GET /api/"+route, host.using((*application).read))
	}
	mux.HandleFunc("POST /api/canvas/edit", host.using(post(canvasOperation(canvasEdit), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/create", host.using(post(canvasOperation(canvasCreate), noteBody, http.StatusCreated)))
	mux.HandleFunc("POST /api/canvas/new", host.using(post(canvasOperation(createCanvasNote), noteBody, http.StatusCreated)))
	mux.HandleFunc("POST /api/canvas/workspace", host.using(post(canvasOperation(canvasWorkspace), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/view-paths", host.using(post(canvasOperation(canvasViewPaths), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/schema", host.using(post(canvasOperation(canvasInspectSchema), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/explain", host.using(post(canvasOperation(canvasExplainNote), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/lint", host.using(post(canvasOperation(canvasLint), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/asset", host.using(post(canvasOperation(canvasAsset), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/canvas/upload", host.using(post(canvasOperation(canvasUpload), requestBody{44 << 20, "附件请求格式错误", true}, http.StatusCreated)))
	mux.HandleFunc("POST /api/note", host.using(post(writeNote((*index.Store).EditNote), noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/note/create", host.using(post(writeNote((*index.Store).CreateNote), noteBody, http.StatusCreated)))
	mux.HandleFunc("POST /api/note/archive", host.using(post(archiveNote, noteBody, http.StatusOK)))
	mux.HandleFunc("POST /api/query", host.using(post(query, requestBody{64 << 10, "查询请求格式错误", false}, http.StatusOK)))
	mux.HandleFunc("POST /api/context", host.using(post(packContext, requestBody{64 << 10, "上下文请求格式错误", true}, http.StatusOK)))
	mux.HandleFunc("POST /api/reindex", host.using(func(a *application, w http.ResponseWriter, r *http.Request) {
		a.startIndex()
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("POST /api/vectors", host.using(func(a *application, w http.ResponseWriter, r *http.Request) {
		if err := a.startVectors(r.Context()); err != nil {
			reportError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))
	mux.Handle("/api/", http.NotFoundHandler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"service": "leaf", "status": "/api/status", "events": "/api/events", "graph": "/api/graph", "query": "/api/query"})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, requestPort, err := net.SplitHostPort(r.Host)
		if err != nil || requestPort != port || (host != "127.0.0.1" && !strings.EqualFold(host, "localhost")) {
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
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
					w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Leaf-Request")
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			if r.Method == http.MethodPost && r.Header.Get("X-Leaf-Request") != "1" {
				apiError(w, http.StatusForbidden, errors.New("写入请求须包含 X-Leaf-Request: 1"))
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

type requestBody struct {
	limit          int64
	message        string
	reportTooLarge bool // The original query and library endpoints return 400 for all malformed bodies.
}

var noteBody = requestBody{16 << 20, "笔记写入请求格式错误", true}

func (b requestBody) decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, b.limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		err = dec.Decode(&struct{}{})
		if err == io.EOF {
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

func post[Req, Res any](run operation[Req, Res], body requestBody, status int) func(*application, http.ResponseWriter, *http.Request) {
	return func(a *application, w http.ResponseWriter, r *http.Request) {
		var req Req
		if !body.decode(w, r, &req) {
			return
		}
		result, err := run(a, r.Context(), req)
		if err == nil {
			writeJSON(w, status, result)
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
	a.mu.RLock()
	defer a.mu.RUnlock()
	return map[string]any{
		"root": a.root, "name": filepath.Base(a.root), "indexing": a.indexing, "error": a.indexErr,
		"revision": a.revision, "graph_revision": a.graphRevision, "vectors": vectors, "watchError": a.watchErr,
	}, nil
}

// All numeric URL parameters are nonnegative. An invalid integer must fail
// the caller's range check, including an explicitly empty graph bound.
func parameter(q url.Values, name string, fallback int, allowEmpty bool) int {
	if !q.Has(name) || allowEmpty && q.Get(name) == "" {
		return fallback
	}
	n, err := strconv.Atoi(q.Get(name))
	if err != nil {
		return -1
	}
	return n
}

type badParameter string

func (e badParameter) Error() string { return string(e) }

var graphCompressors = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return w
}}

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
			zip.Reset(io.Discard) // Release the response and its request before pooling.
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
	case "/api/neighbors":
		if path == "" {
			return nil, badParameter("缺少笔记路径")
		}
	case "/api/ancestors":
		if path == "" {
			return nil, badParameter("missing note path")
		}
	}

	filter := index.EdgeFilter{
		IncludeRelations: q["include_relations"], ExcludeRelations: q["exclude_relations"],
		IncludeHierarchies: q["include_hierarchies"], ExcludeHierarchies: q["exclude_hierarchies"],
	}
	if q.Has("is_hierarchy") {
		hierarchy, err := strconv.ParseBool(q.Get("is_hierarchy"))
		if err != nil {
			return nil, badParameter("is_hierarchy must be a boolean")
		}
		filter.IsHierarchy = &hierarchy
	}
	switch route {
	case "/api/graph":
		center := q.Get("center")
		hops, limit := parameter(q, "hops", 2, false), parameter(q, "limit", 500, false)
		switch {
		case center == "" && (q.Has("center") || q.Has("hops") || q.Has("limit")):
			return nil, badParameter("subgraph queries require a center path")
		case hops < 0 || hops > 6:
			return nil, badParameter("hops must be between 0 and 6")
		case limit < 1 || limit > 5000:
			return nil, badParameter("limit must be between 1 and 5000")
		}
		return a.store.InspectGraph(ctx, index.GraphRequest{Center: center, Hops: hops, Limit: limit, EdgeFilter: filter})
	case "/api/neighbors":
		offset, limit := parameter(q, "offset", 0, true), parameter(q, "limit", 50, true)
		if offset < 0 {
			return nil, badParameter("offset 必须为非负整数")
		}
		if limit < 1 || limit > 200 {
			return nil, badParameter("limit 必须为 1 到 200 之间的整数")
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
	case isSQLiteLockError(err):
		w.Header().Set("Retry-After", "1")
		apiError(w, http.StatusServiceUnavailable, errors.New("索引暂时繁忙，请稍后重试"))
	default:
		log.Printf("api: %v", err)
		apiError(w, http.StatusInternalServerError, errors.New("服务器内部错误"))
	}
}

func isSQLiteLockError(err error) bool {
	sqliteErr, ok := errors.AsType[*sqlite.Error](err)
	if !ok {
		return false
	}
	// The low byte holds the primary code even for extended result codes.
	code := sqliteErr.Code() & 0xff
	return code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED
}
