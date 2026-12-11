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
	ctx      context.Context
	data     string
	modelDir string
	switchMu sync.Mutex
	mu       sync.RWMutex
	current  *application
	retiring sync.WaitGroup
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
	store, err := index.Open(dbPath)
	if err != nil {
		return "", fmt.Errorf("打开 SQLite 索引: %w", err)
	}
	vectors, err := semantic.New(dbPath, h.modelDir)
	if err != nil {
		store.Close()
		return "", err
	}
	ctx, cancel := context.WithCancel(h.ctx)
	next := &application{ctx: ctx, cancel: cancel, root: dir, store: store, vectors: vectors}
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
	a.vectors.Close()
	a.jobs.Wait()
	a.store.Close()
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
			writeJSON(w, http.StatusOK, map[string]any{"root": "", "name": "", "indexing": false, "revision": 0, "vectors": semantic.Status{}})
		case "/api/graph":
			writeJSON(w, http.StatusOK, map[string]any{"nodes": []string{}, "edges": []string{}})
		default:
			apiError(w, http.StatusConflict, errors.New("请先打开一个 Markdown 文件夹"))
		}
	}
}
