package embedding_test

import (
	"context"
	"slices"
	"testing"

	"theforest/cli/internal/config"
	"theforest/cli/internal/embedding"
	"theforest/cli/internal/testutil"
)

func TestPureGoPipelineOffline(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteTinyModel(t, dir)
	for _, modelID := range []string{"BAAI/bge-small-zh-v1.5", "mean-pooling"} {
		t.Run(modelID, func(t *testing.T) {
			cfg := config.Default().Embedding
			cfg.Model, cfg.ModelDir = modelID, dir
			e := embedding.NewHugotEmbedder("", cfg)
			t.Cleanup(func() {
				if err := e.Close(); err != nil {
					t.Error(err)
				}
			})
			ctx, cancel := context.WithCancel(t.Context())
			got, err := e.Embed(ctx, []string{"spring", "snow", "absent"})
			cancel()
			if err != nil || len(got) != 3 || !slices.Equal(got[0], []float32{0.6, 0.8}) || !slices.Equal(got[1], []float32{-0.6, -0.8}) || !slices.Equal(got[2], []float32{0, 0}) {
				t.Fatalf("first request: %v, %v", got, err)
			}
			got, err = e.Embed(t.Context(), []string{"bloom snow"})
			want := []float32{0, 0}
			if modelID == "BAAI/bge-small-zh-v1.5" {
				want = []float32{0.6, 0.8}
			}
			if err != nil || len(got) != 1 || !slices.Equal(got[0], want) {
				t.Fatalf("second request: %v, %v; want %v", got, err, want)
			}
		})
	}
}
