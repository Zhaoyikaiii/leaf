// Package embedding runs feature extraction against an optional local model.
package embedding

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"theforest/cli/internal/model"
)

var ErrModelUnavailable = errors.New("embedding model unavailable")

type Embedder interface {
	ModelID() string
	// An empty batch probes availability without inferring any vectors.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Close() error
}

// ModelDir resolves explicit relative paths against the vault. LEAF_MODEL_DIR
// names the model directory itself; XDG_CACHE_HOME names the cache root.
func ModelDir(root string, cfg model.EmbeddingConfig) string {
	dir := cfg.ModelDir
	if dir == "" {
		dir = os.Getenv("LEAF_MODEL_DIR")
	}
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return filepath.Join(root, dir)
		}
		return filepath.Clean(dir)
	}
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		cache = filepath.Join(home, ".cache")
	}
	return filepath.Join(cache, "leaf", "models", filepath.FromSlash(cfg.Model))
}

// Normalize scales v in place. A zero vector has zero similarity to every vector.
func Normalize(v []float32) error {
	if len(v) == 0 {
		return errors.New("empty embedding vector")
	}
	var squared float64
	for _, x := range v {
		squared += float64(x) * float64(x)
	}
	if math.IsNaN(squared) || math.IsInf(squared, 0) {
		return errors.New("non-finite embedding vector")
	}
	if squared > 0 {
		scale := 1 / math.Sqrt(squared)
		for i, x := range v {
			v[i] = float32(float64(x) * scale)
		}
	}
	return nil
}

type session interface {
	run(context.Context, []string) ([][]float32, error)
	Destroy() error
}

type HugotEmbedder struct {
	cfg  model.EmbeddingConfig
	dir  string
	idle time.Duration
	load func(context.Context, string, string, string) (session, error)

	sem    chan struct{}
	active session
	timer  *time.Timer
	closed atomic.Bool
}

func NewHugotEmbedder(root string, cfg model.EmbeddingConfig) *HugotEmbedder {
	return &HugotEmbedder{
		cfg: cfg, dir: ModelDir(root, cfg),
		idle: time.Duration(cfg.IdleTimeoutSeconds) * time.Second,
		load: loadGoSession, sem: make(chan struct{}, 1),
	}
}

func (e *HugotEmbedder) ModelID() string { return e.cfg.Model }

func regular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Resolve the graph relative to its tokenizer. Prefer the unquantized default
// if the export contains multiple optimized graphs.
func (e *HugotEmbedder) files() (dir, graph string, err error) {
	if !e.cfg.Enabled || e.cfg.Model == "" || e.dir == "" {
		return "", "", ErrModelUnavailable
	}
	dir = e.dir
	if !regular(filepath.Join(dir, "tokenizer.json")) {
		dir = filepath.Join(dir, "onnx")
		if !regular(filepath.Join(dir, "tokenizer.json")) {
			return "", "", ErrModelUnavailable
		}
	}
	for _, rel := range []string{"model.onnx", filepath.Join("onnx", "model.onnx")} {
		if regular(filepath.Join(dir, rel)) {
			return dir, rel, nil
		}
	}
	var graphs []string
	for _, sub := range []string{"", "onnx"} {
		entries, _ := os.ReadDir(filepath.Join(dir, sub))
		for _, entry := range entries {
			rel := filepath.Join(sub, entry.Name())
			if strings.HasSuffix(entry.Name(), ".onnx") && regular(filepath.Join(dir, rel)) {
				graphs = append(graphs, rel)
			}
		}
	}
	if len(graphs) == 1 {
		return dir, graphs[0], nil
	}
	return "", "", ErrModelUnavailable
}

// Available checks local resources without allocating a session or keeping it alive.
func (e *HugotEmbedder) Available() bool {
	if e.closed.Load() {
		return false
	}
	_, _, err := e.files()
	return err == nil && !e.closed.Load()
}

func (e *HugotEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if !e.cfg.Enabled {
		return nil, cmp.Or(ctx.Err(), ErrModelUnavailable)
	}
	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e.closed.Load() {
		return nil, ErrModelUnavailable
	}
	if len(texts) == 0 {
		_, _, err := e.files()
		return nil, err
	}
	if e.active == nil {
		dir, graph, err := e.files()
		if err != nil {
			return nil, err
		}
		e.active, err = e.load(ctx, dir, graph, e.cfg.Model)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("%w: %w", ErrModelUnavailable, err)
		}
	}
	vectors, err := e.active.run(ctx, texts)
	if err == nil && len(vectors) != len(texts) {
		err = fmt.Errorf("expected %d embeddings, got %d", len(texts), len(vectors))
	}
	for i := 0; err == nil && i < len(vectors); i++ {
		vectors[i] = slices.Clone(vectors[i])
		err = Normalize(vectors[i])
	}
	if err != nil {
		return nil, errors.Join(err, e.release())
	}
	if e.idle > 0 {
		if e.timer != nil {
			e.timer.Stop()
		}
		var timer *time.Timer
		timer = time.AfterFunc(e.idle, func() {
			e.sem <- struct{}{}
			defer func() { <-e.sem }()
			// A stopped timer may already be waiting for the active inference.
			if e.timer == timer {
				e.release()
			}
		})
		e.timer = timer
	}
	return vectors, nil
}

func (e *HugotEmbedder) release() error {
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	if e.active == nil {
		return nil
	}
	s := e.active
	e.active = nil
	return s.Destroy()
}

func (e *HugotEmbedder) Close() error {
	e.closed.Store(true)
	if !e.cfg.Enabled {
		return nil
	}
	e.sem <- struct{}{}
	defer func() { <-e.sem }()
	return e.release()
}
