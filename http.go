package main

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"leaf.local/app/internal/index"
	"leaf.local/app/internal/semantic"
)

type application struct {
	ctx     context.Context
	cancel  context.CancelFunc
	root    string
	store   *index.Store
	vectors *semantic.Service

	mu       sync.RWMutex
	indexing bool
	indexErr string
	revision uint64
	jobs     sync.WaitGroup
}

func (a *application) startIndex() {
	a.mu.Lock()
	if a.indexing || a.ctx.Err() != nil {
		a.mu.Unlock()
		return
	}
	a.indexing = true
	a.indexErr = ""
	a.jobs.Add(1)
	a.mu.Unlock()
	go func() {
		defer a.jobs.Done()
		start := time.Now()
		err := a.store.Sync(a.ctx, a.root)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.indexing = false
		if err != nil {
			log.Printf("index: %v", err)
			a.indexErr = err.Error()
			return
		}
		a.revision++
		log.Printf("indexed %s in %s", a.root, time.Since(start).Round(time.Millisecond))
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
	mux.HandleFunc("GET /api/search", host.using((*application).search))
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
		writeJSON(w, http.StatusOK, map[string]string{"service": "leaf", "status": "/api/status", "graph": "/api/graph", "search": "/api/search"})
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
	indexing, message, revision := a.indexing, a.indexErr, a.revision
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"root": a.root, "name": filepath.Base(a.root), "indexing": indexing,
		"error": message, "revision": revision, "vectors": vectors,
	})
}

func (a *application) graph(w http.ResponseWriter, r *http.Request) {
	data, err := a.store.Graph(r.Context())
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

func (a *application) search(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := strings.TrimSpace(query.Get("q"))
	if q == "" || utf8.RuneCountInString(q) > 1000 {
		apiError(w, http.StatusBadRequest, errors.New("请输入 1 至 1000 个字符"))
		return
	}
	limit := 25
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			apiError(w, http.StatusBadRequest, errors.New("limit 必须为 1 到 100 的整数"))
			return
		}
		limit = n
	}
	mode := query.Get("mode")
	var hits any
	var err error
	switch mode {
	case "", "text":
		mode = "text"
		hits, err = a.store.Search(r.Context(), q, limit)
	case "semantic":
		hits, err = a.vectors.Search(r.Context(), q, limit)
	default:
		apiError(w, http.StatusBadRequest, errors.New("mode 可选 text 或 semantic"))
		return
	}
	if err != nil {
		reportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": mode, "items": hits})
}

func reportError(w http.ResponseWriter, err error) {
	switch {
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
