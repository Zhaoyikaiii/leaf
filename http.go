package main

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"leaf.local/app/internal/index"
	"leaf.local/app/internal/semantic"
)

type application struct {
	ctx     context.Context
	cancel  context.CancelFunc
	root    string
	store   *index.Store
	vectors *semantic.Service

	mu        sync.RWMutex
	indexing  bool
	fullScan  bool
	pending   map[string]struct{}
	indexErr  string
	watchErr  string
	watchDone <-chan struct{}
	revision  uint64
	jobs      sync.WaitGroup
}

func (a *application) startIndex() {
	a.scheduleIndex(nil)
}

// A nil batch requests a full reconciliation. Events that arrive during a
// transaction stay queued for the next one, including a manual reindex.
func (a *application) scheduleIndex(paths []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return
	}
	if paths == nil {
		a.fullScan, a.pending = true, nil
	} else if !a.fullScan {
		if a.pending == nil {
			a.pending = make(map[string]struct{})
		}
		for _, path := range paths {
			a.pending[path] = struct{}{}
		}
	}
	if !a.indexing {
		a.indexing = true
		a.indexErr = ""
		a.jobs.Add(1)
		go a.runIndex()
	}
}

func (a *application) runIndex() {
	defer a.jobs.Done()
	a.mu.Lock()
	defer a.mu.Unlock()
	retry := true
	for a.ctx.Err() == nil && (a.fullScan || len(a.pending) > 0) {
		full, pending := a.fullScan, a.pending
		a.fullScan, a.pending = false, nil
		a.mu.Unlock()
		var err error
		if full {
			err = a.store.Sync(a.ctx, a.root)
		} else {
			paths := make([]string, 0, len(pending))
			for p := range pending {
				paths = append(paths, p)
			}
			err = a.store.SyncPaths(a.ctx, a.root, paths)
		}
		a.mu.Lock()
		if err != nil {
			log.Printf("index: %v", err)
			a.indexErr = err.Error()
			// The entire transaction rolled back. Reconcile all files once,
			// including the failed batch; retry on the next event if it persists.
			arrived := a.fullScan || len(a.pending) != 0
			a.fullScan, a.pending = true, nil
			if !retry && !arrived {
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
			a.indexErr = ""
			a.revision++
			retry = true
		}
	}
	a.indexing = false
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
	mux.HandleFunc("GET /api/status", host.using((*application).status))
	mux.HandleFunc("GET /api/graph", host.using((*application).graph))
	mux.HandleFunc("GET /api/note", host.using((*application).note))
	mux.HandleFunc("GET /api/neighbors", host.using((*application).neighbors))
	mux.HandleFunc("GET /api/ancestors", host.using((*application).ancestors))
	mux.HandleFunc("GET /api/parent-cycle", host.using((*application).parentCycle))
	mux.HandleFunc("POST /api/query", host.using((*application).query))
	mux.HandleFunc("POST /api/reindex", host.using(func(a *application, w http.ResponseWriter, r *http.Request) {
		a.startIndex()
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("POST /api/vectors", host.using(func(a *application, w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		building := a.indexing
		a.mu.RUnlock()
		if building {
			apiError(w, http.StatusConflict, errors.New("请等 Markdown 索引建立完成后再生成向量"))
			return
		}
		if err := a.vectors.Start(r.Context()); err != nil {
			reportError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))
	mux.Handle("/api/", http.NotFoundHandler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"service": "leaf", "status": "/api/status", "graph": "/api/graph", "query": "/api/query"})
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
			if r.Method == http.MethodPost {
				if r.Header.Get("X-Leaf-Request") != "1" {
					apiError(w, http.StatusForbidden, errors.New("写入请求须包含 X-Leaf-Request: 1"))
					return
				}
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func (a *application) status(w http.ResponseWriter, r *http.Request) {
	vectors, err := a.vectors.Status(r.Context())
	if err != nil {
		reportError(w, err)
		return
	}
	a.mu.RLock()
	indexing, message, revision, watchError := a.indexing, a.indexErr, a.revision, a.watchErr
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"root": a.root, "name": filepath.Base(a.root), "indexing": indexing,
		"error": message, "revision": revision, "vectors": vectors, "watchError": watchError,
	})
}

func (a *application) graph(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var data index.Graph
	var err error
	if center := q.Get("center"); center != "" {
		hops, limit := 2, 500
		if q.Has("hops") {
			hops, err = strconv.Atoi(q.Get("hops"))
			if err != nil || hops < 0 || hops > 6 {
				apiError(w, http.StatusBadRequest, errors.New("hops must be between 0 and 6"))
				return
			}
		}
		if q.Has("limit") {
			limit, err = strconv.Atoi(q.Get("limit"))
			if err != nil || limit < 1 || limit > 5000 {
				apiError(w, http.StatusBadRequest, errors.New("limit must be between 1 and 5000"))
				return
			}
		}
		data, err = a.store.Subgraph(r.Context(), center, hops, limit)
	} else {
		if q.Has("center") || q.Has("hops") || q.Has("limit") {
			apiError(w, http.StatusBadRequest, errors.New("subgraph queries require a center path"))
			return
		}
		data, err = a.store.Graph(r.Context())
	}
	if err != nil {
		reportError(w, err)
		return
	}
	w.Header().Add("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		zip, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		defer zip.Close()
		_ = json.NewEncoder(zip).Encode(data)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (a *application) ancestors(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("path") == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing note path"))
		return
	}
	items, err := a.store.Ancestors(r.Context(), q.Get("path"), q.Get("scope"))
	if err != nil {
		reportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *application) parentCycle(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cycle, err := a.store.ParentCycle(r.Context(), q.Get("path"), q.Get("scope"))
	if err != nil {
		reportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cycle": cycle})
}

func (a *application) note(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		apiError(w, http.StatusBadRequest, errors.New("缺少笔记路径"))
		return
	}
	note, err := a.store.Note(r.Context(), path)
	if err != nil {
		reportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

func (a *application) neighbors(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	path := query.Get("path")
	if path == "" {
		apiError(w, http.StatusBadRequest, errors.New("缺少笔记路径"))
		return
	}
	offset, limit := 0, 50
	var err error
	if raw := query.Get("offset"); raw != "" {
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 {
			apiError(w, http.StatusBadRequest, errors.New("offset 必须为非负整数"))
			return
		}
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 200 {
			apiError(w, http.StatusBadRequest, errors.New("limit 必须为 1 到 200 之间的整数"))
			return
		}
	}
	page, err := a.store.Neighbors(r.Context(), path, offset, limit)
	if err != nil {
		reportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *application) query(w http.ResponseWriter, r *http.Request) {
	var req index.QueryRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(&struct{}{}) != io.EOF {
		apiError(w, http.StatusBadRequest, errors.New("查询请求格式错误"))
		return
	}
	result, err := a.store.Query(r.Context(), a.root, req, a.vectors)
	if err != nil {
		reportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func reportError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, index.ErrInvalidQuery):
		apiError(w, http.StatusBadRequest, err)
	case errors.Is(err, sql.ErrNoRows):
		apiError(w, http.StatusNotFound, errors.New("索引中找不到这篇笔记"))
	case errors.Is(err, semantic.ErrUnavailable), errors.Is(err, semantic.ErrNotReady):
		apiError(w, http.StatusConflict, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		apiError(w, http.StatusRequestTimeout, err)
	default:
		log.Printf("api: %v", err)
		apiError(w, http.StatusInternalServerError, err)
	}
}
