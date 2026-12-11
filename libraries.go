package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"leaf.local/app/internal/index"
	"leaf.local/app/internal/semantic"
)

// Each directory owns a separate database and a cancellable indexer. Readers
// finish against their original database before it is released on a switch.
type libraryHost struct {
	ctx         context.Context
	data        string
	modelDir    string
	autoVectors bool
	switchMu    sync.Mutex
	mu          sync.RWMutex
	current     *application
	retiring    sync.WaitGroup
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
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("请选择文件夹")
	}
	h.mu.RLock()
	old := h.current
	h.mu.RUnlock()
	if old != nil && (old.root == dir || runtime.GOOS == "windows" && strings.EqualFold(old.root, dir)) {
		old.startIndex()
		return old.root, nil
	}
	dbPath, err := indexLocation(dir, h.data)
	if err != nil {
		return "", err
	}
	// A rapid A -> B -> A switch must finish the old writer before loading
	// the same cache into a new in-memory graph.
	h.retiring.Wait()
	store, err := index.Open(dbPath)
	if err != nil {
		return "", fmt.Errorf("打开 SQLite 索引: %w", err)
	}
	reader, writer := store.Databases()
	vectors := semantic.New(reader, writer, h.modelDir)
	ctx, cancel := context.WithCancel(h.ctx)
	next := &application{
		ctx: ctx, cancel: cancel, root: dir, store: store, vectors: vectors,
		autoVectors: h.autoVectors, graphRevision: store.GraphRevision(),
	}
	next.watchDone, err = index.Watch(ctx, dir, next.scheduleIndex, next.watchStatus)
	if err != nil {
		next.watchStatus(err)
	}
	h.mu.Lock()
	h.current = next
	next.startIndex()
	h.mu.Unlock()
	if old != nil {
		old.cancel()
		h.retiring.Add(1)
		go func() {
			defer h.retiring.Done()
			old.close()
		}()
	}
	return dir, nil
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

func (h *libraryHost) close() {
	h.switchMu.Lock()
	defer h.switchMu.Unlock()
	h.mu.Lock()
	old := h.current
	h.current = nil
	h.mu.Unlock()
	if old != nil {
		old.close()
	}
	h.retiring.Wait()
}

func (h *libraryHost) choose(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Root string `json:"root"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		apiError(w, http.StatusBadRequest, errors.New("请输入 Markdown 文件夹路径"))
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
			writeJSON(w, http.StatusOK, map[string]any{"root": "", "name": "", "indexing": false, "revision": 0, "graph_revision": 0, "vectors": semantic.Status{}})
		case "/api/graph":
			writeJSON(w, http.StatusOK, map[string]any{"nodes": []string{}, "edges": []string{}})
		default:
			apiError(w, http.StatusConflict, errors.New("请先打开一个 Markdown 文件夹"))
		}
	}
}
