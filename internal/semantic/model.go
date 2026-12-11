package semantic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/gomlx/go-huggingface/tokenizers/api"
	"github.com/knights-analytics/hugot"
	"github.com/knights-analytics/hugot/pipelines"
)

const modelName = "BAAI/bge-small-zh-v1.5"

// SQLite also bounds the raw input before handing it to Go. The tokenizer
// applies the model's actual sequence limit after normalization and splitting.
const inputRunes = 4096

func prefix(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	count := 0
	for i := range s {
		if count == limit {
			return s[:i]
		}
		count++
	}
	return s
}

type localModel struct {
	dir, graph, key string
	gate            chan struct{}
	session         *hugot.Session
	pipeline        *pipelines.FeatureExtractionPipeline
}

// Model files are never fetched. Fingerprint the local weights and tokenizer
// so vectors from another export cannot be mixed with this query encoder.
func findModel(dir string) (*localModel, error) {
	m := &localModel{gate: make(chan struct{}, 1)}
	if dir == "" {
		dir = os.Getenv("LEAF_MODEL_DIR")
	}
	if dir == "" {
		if cache, err := os.UserCacheDir(); err == nil {
			dir = filepath.Join(cache, "Leaf", "models", filepath.FromSlash(modelName))
		}
	}
	if dir == "" {
		return m, nil
	}
	regular := func(path string) bool { f, err := os.Stat(path); return err == nil && f.Mode().IsRegular() }
	if !regular(filepath.Join(dir, "tokenizer.json")) {
		dir = filepath.Join(dir, "onnx")
	}
	if !regular(filepath.Join(dir, "tokenizer.json")) {
		return m, nil
	}
	graph := "model.onnx"
	if !regular(filepath.Join(dir, graph)) {
		graph = filepath.Join("onnx", "model.onnx")
	}
	if !regular(filepath.Join(dir, graph)) {
		return m, nil
	}
	signature := sha256.New()
	_, _ = io.WriteString(signature, "bge-cls-normalized-512-v1")
	for _, rel := range []string{"tokenizer.json", graph, "config.json"} {
		f, err := os.Open(filepath.Join(dir, rel))
		if os.IsNotExist(err) && rel == "config.json" {
			continue
		}
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		if err := errors.Join(copyErr, f.Close()); err != nil {
			return nil, err
		}
		_, _ = signature.Write(h.Sum(nil))
	}
	m.dir, m.graph, m.key = dir, graph, hex.EncodeToString(signature.Sum(nil))
	return m, nil
}

func (m *localModel) embed(ctx, lifetime context.Context, texts []string) ([][]float32, error) {
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.key == "" {
		return nil, ErrUnavailable
	}
	if m.session == nil {
		session, err := hugot.NewGoSession(lifetime)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		p, err := session.NewPipeline(hugot.FeatureExtractionConfig{Name: "leaf-local", ModelPath: m.dir, OnnxFilename: m.graph})
		if err != nil {
			_ = session.Destroy()
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		tk := p.Model.Tokenizer.GoTokenizer
		tk.AttentionMask = true
		limit := p.Model.MaxPositionEmbeddings
		if limit <= 0 || limit > 512 {
			limit = 512
		}
		if err := tk.Tokenizer.With(api.EncodeOptions{AddSpecialTokens: true, MaxLen: limit}); err != nil {
			_ = session.Destroy()
			return nil, err
		}
		m.session, m.pipeline = session, p
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := m.pipeline.RunRaw(ctx, texts)
	if err != nil {
		return nil, err
	}
	vectors := make([][]float32, len(texts))
	if len(out.HiddenStates) != len(texts) {
		return nil, errors.New("本地 BGE 模型未返回 last_hidden_state")
	}
	for i, tokens := range out.HiddenStates {
		if len(tokens) == 0 {
			return nil, errors.New("模型未返回 CLS 向量")
		}
		vectors[i] = slices.Clone(tokens[0])
	}
	for _, v := range vectors {
		var sum float64
		for _, x := range v {
			sum += float64(x) * float64(x)
		}
		if len(v) == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
			return nil, errors.New("本地模型返回无效向量")
		}
		if sum > 0 {
			inverse := float32(1 / math.Sqrt(sum))
			for i := range v {
				v[i] *= inverse
			}
		}
	}
	return vectors, nil
}

func (m *localModel) close() error {
	if m.session == nil {
		return nil
	}
	session := m.session
	m.pipeline, m.session = nil, nil
	return session.Destroy()
}
