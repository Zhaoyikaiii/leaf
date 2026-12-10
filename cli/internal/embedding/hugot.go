package embedding

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/knights-analytics/hugot"
	"github.com/knights-analytics/hugot/pipelines"
)

type goSession struct {
	*hugot.Session
	pipeline *pipelines.FeatureExtractionPipeline
	cancel   context.CancelFunc
	cls      bool
}

func loadGoSession(ctx context.Context, dir, graph, modelID string) (session, error) {
	// The session outlives individual MCP requests. Only model initialization
	// and inference should inherit the cancellation of the current request.
	lifetime, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, cancel)
	s, err := hugot.NewGoSession(lifetime)
	if err != nil {
		stop()
		cancel()
		return nil, err
	}
	p, err := s.NewPipeline(hugot.FeatureExtractionConfig{Name: "leaf", ModelPath: dir, OnnxFilename: graph})
	if !stop() || err != nil {
		cancel()
		return nil, errors.Join(err, ctx.Err(), s.Destroy())
	}
	// Hugot derives the sequence length from the tokenization mask. Keep it
	// even for single-input exports; graph inputs still follow ONNX metadata.
	p.Model.Tokenizer.GoTokenizer.AttentionMask = true
	return &goSession{Session: s, pipeline: p, cls: strings.HasPrefix(path.Base(modelID), "bge-") && len(p.Output.Dimensions) == 3, cancel: cancel}, nil
}

func (s *goSession) run(ctx context.Context, texts []string) ([][]float32, error) {
	if s.cls {
		// BGE sentence embeddings use token zero of the last hidden state.
		output, err := s.pipeline.RunRaw(ctx, texts)
		if err != nil {
			return nil, err
		}
		vectors := make([][]float32, len(output.HiddenStates))
		for i, tokens := range output.HiddenStates {
			if len(tokens) == 0 {
				return nil, errors.New("BGE returned an empty token sequence")
			}
			vectors[i] = tokens[0]
		}
		return vectors, nil
	}
	output, err := s.pipeline.RunPipeline(ctx, texts)
	if err != nil {
		return nil, err
	}
	return output.Embeddings, nil
}

func (s *goSession) Destroy() error {
	defer s.cancel()
	return s.Session.Destroy()
}
