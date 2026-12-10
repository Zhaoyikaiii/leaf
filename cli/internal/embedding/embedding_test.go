package embedding

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"theforest/cli/internal/config"
)

func TestCachePrecedence(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("LEAF_MODEL_DIR", "")
	cfg := config.Default().Embedding
	check := func(want string) {
		t.Helper()
		if got := ModelDir(root, cfg); got != want {
			t.Fatalf("ModelDir = %q, want %q", got, want)
		}
	}
	check(filepath.Join(home, ".cache", "leaf", "models", cfg.Model))
	t.Setenv("XDG_CACHE_HOME", root)
	check(filepath.Join(root, "leaf", "models", cfg.Model))
	t.Setenv("LEAF_MODEL_DIR", filepath.Join(root, "direct"))
	check(filepath.Join(root, "direct"))
	cfg.ModelDir = "vault-model"
	check(filepath.Join(root, "vault-model"))
}

func TestModelAvailabilityAndLayouts(t *testing.T) {
	for _, tc := range []struct{ tokenizer, graph, wantDir, wantGraph string }{
		{"", "", "", ""}, {"tokenizer.json", "", "", ""}, {"", "model.onnx", "", ""},
		{"tokenizer.json", "model.onnx", ".", "model.onnx"},
		{"tokenizer.json", "onnx/model.onnx", ".", "onnx/model.onnx"},
		{"onnx/tokenizer.json", "onnx/model.onnx", "onnx", "model.onnx"},
		{"tokenizer.json", "onnx/encoder.onnx", ".", "onnx/encoder.onnx"},
	} {
		t.Run(tc.tokenizer+"+"+tc.graph, func(t *testing.T) {
			cfg := config.Default().Embedding
			cfg.ModelDir = t.TempDir()
			for _, name := range []string{tc.tokenizer, tc.graph} {
				if name != "" {
					file := filepath.Join(cfg.ModelDir, name)
					if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(file, nil, 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			e := NewHugotEmbedder("", cfg)
			t.Cleanup(func() { e.Close() })
			dir, graph, err := e.files()
			if tc.wantDir == "" {
				if e.Available() || !errors.Is(err, ErrModelUnavailable) {
					t.Fatalf("available, err=%v", err)
				}
				if _, err := e.Embed(t.Context(), []string{"x"}); !errors.Is(err, ErrModelUnavailable) {
					t.Fatal(err)
				}
				return
			}
			if !e.Available() || err != nil || dir != filepath.Join(cfg.ModelDir, tc.wantDir) || graph != filepath.FromSlash(tc.wantGraph) {
				t.Fatalf("files = %q, %q, %v", dir, graph, err)
			}
			cfg.Enabled = false
			disabled := NewHugotEmbedder("", cfg)
			if _, err := disabled.Embed(t.Context(), []string{"x"}); !errors.Is(err, ErrModelUnavailable) || disabled.Available() {
				t.Fatal(err)
			}
		})
	}
}

type countingSession struct{ destroyed *atomic.Int32 }

func (s countingSession) Destroy() error { s.destroyed.Add(1); return nil }
func (s countingSession) run(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{3, 4}
	}
	return out, nil
}

func TestQueuedRequestCanCancelWhileModelLoads(t *testing.T) {
	cfg := config.Default().Embedding
	cfg.ModelDir = t.TempDir()
	for _, name := range []string{"model.onnx", "tokenizer.json"} {
		if err := os.WriteFile(filepath.Join(cfg.ModelDir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := NewHugotEmbedder("", cfg)
	loading, resume := make(chan struct{}), make(chan struct{})
	var destroyed atomic.Int32
	e.load = func(context.Context, string, string, string) (session, error) {
		close(loading)
		<-resume
		return countingSession{&destroyed}, nil
	}
	first := make(chan error, 1)
	go func() {
		_, err := e.Embed(t.Context(), []string{"first"})
		first <- err
	}()
	<-loading
	queueDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	go func() {
		// The store probes availability before attempting inference.
		if !e.Available() {
			queueDone <- ErrModelUnavailable
			return
		}
		_, err := e.Embed(ctx, []string{"queued"})
		queueDone <- err
	}()
	select {
	case err := <-queueDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("queued request: %v", err)
		}
	case <-time.After(time.Second):
		t.Error("canceled request still waiting for model load")
	}
	close(resume)
	if err := <-first; err != nil {
		t.Errorf("first request: %v", err)
	}
	if err := e.Close(); err != nil || destroyed.Load() != 1 {
		t.Errorf("close: %v, destroyed %d sessions", err, destroyed.Load())
	}
}

func TestLazyLoadIdleResetReloadAndClose(t *testing.T) {
	cfg := config.Default().Embedding
	cfg.ModelDir = t.TempDir()
	for _, name := range []string{"model.onnx", "tokenizer.json"} {
		if err := os.WriteFile(filepath.Join(cfg.ModelDir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		e := NewHugotEmbedder("", cfg)
		e.idle = 10 * time.Second
		var loaded int
		var destroyed atomic.Int32
		e.load = func(context.Context, string, string, string) (session, error) {
			loaded++
			return countingSession{&destroyed}, nil
		}
		if e.active != nil || e.timer != nil {
			t.Fatal("allocated at construction")
		}
		ctx := t.Context()
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				got, err := e.Embed(ctx, []string{"one"})
				if err != nil || len(got) != 1 || !slices.Equal(got[0], []float32{0.6, 0.8}) {
					t.Errorf("Embed = %v, %v", got, err)
				}
			})
		}
		wg.Wait()
		time.Sleep(8 * time.Second)
		if _, err := e.Embed(ctx, []string{"again"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(8 * time.Second)
		synctest.Wait()
		if loaded != 1 || destroyed.Load() != 0 {
			t.Fatalf("premature release: %d loads, %d destroys", loaded, destroyed.Load())
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if e.active != nil || e.timer != nil || destroyed.Load() != 1 {
			t.Fatalf("idle session: %v, %d destroys", e.active, destroyed.Load())
		}
		if _, err := e.Embed(ctx, []string{"reload"}); err != nil {
			t.Fatal(err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if loaded != 2 || destroyed.Load() != 2 || e.timer != nil {
			t.Fatalf("close: %d loads, %d destroys", loaded, destroyed.Load())
		}
		if _, err := e.Embed(ctx, []string{"closed"}); !errors.Is(err, ErrModelUnavailable) {
			t.Fatal(err)
		}
	})
}

func TestNormalize(t *testing.T) {
	for _, v := range [][]float32{{0, 0}, {math.SmallestNonzeroFloat32, 0}, {math.MaxFloat32, math.MaxFloat32}} {
		if err := Normalize(v); err != nil || math.IsNaN(float64(v[0])) {
			t.Fatalf("%v: %v", v, err)
		}
		norm := math.Hypot(float64(v[0]), float64(v[1]))
		if norm != 0 && math.Abs(norm-1) > 1e-6 {
			t.Errorf("norm %v", norm)
		}
	}
	for _, v := range [][]float32{nil, {float32(math.NaN())}, {float32(math.Inf(1))}} {
		if Normalize(v) == nil {
			t.Errorf("accepted %v", v)
		}
	}
}
