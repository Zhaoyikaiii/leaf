package testutil

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gomlx/compute-onnx/support/protos"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
)

// StubEmbedder returns deterministic vectors and records exactly which texts
// were inferred. Tests can switch availability without changing the model ID.
type StubEmbedder struct {
	ID     string
	Vector func(string) []float32
	Texts  []string
	Err    error
	Closed bool
}

func (e *StubEmbedder) ModelID() string { return e.ID }
func (e *StubEmbedder) Close() error    { e.Closed = true; return nil }
func (e *StubEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	if e.Err != nil {
		return nil, e.Err
	}
	e.Texts = append(e.Texts, texts...)
	out := make([][]float32, len(texts))
	for i, text := range texts {
		out[i] = e.Vector(text)
	}
	return out, nil
}

// WriteTinyModel builds a local feature-extraction export with a four-token
// vocabulary. Gather maps spring and bloom to [3,4] and snow to [-3,-4].
func WriteTinyModel(t testing.TB, dir string) {
	t.Helper()
	const graph = `ir_version: 8 opset_import: {version: 13}
	graph: { name: "local_embedding"
	  input: {name: "input_ids" type: {tensor_type: {elem_type: 7 shape: {dim: {dim_param: "batch"} dim: {dim_param: "seq"}}}}}
	  output: {name: "last_hidden_state" type: {tensor_type: {elem_type: 1 shape: {dim: {dim_param: "batch"} dim: {dim_param: "seq"} dim: {dim_value: 2}}}}}
	  initializer: {name: "weights" dims: [4,2] data_type: 1 float_data: [0,0,3,4,3,4,-3,-4]}
	  node: {input: ["weights","input_ids"] output: "last_hidden_state" op_type: "Gather"}
	}`
	const tokenizer = `{"version":"1.0","truncation":null,"padding":null,"added_tokens":[],
	"normalizer":{"type":"BertNormalizer","clean_text":true,"handle_chinese_chars":true,"strip_accents":null,"lowercase":true},
	"pre_tokenizer":{"type":"BertPreTokenizer"},"post_processor":null,"decoder":null,
	"model":{"type":"WordPiece","unk_token":"[UNK]","continuing_subword_prefix":"##","max_input_chars_per_word":100,"vocab":{"[UNK]":0,"spring":1,"bloom":2,"snow":3}}}`
	var m protos.ModelProto
	if err := prototext.Unmarshal([]byte(graph), &m); err != nil {
		t.Fatal(err)
	}
	data, err := proto.Marshal(&m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "onnx"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string][]byte{"onnx/model.onnx": data, "tokenizer.json": []byte(tokenizer), "config.json": []byte(`{"max_position_embeddings":64}`)} {
		if err := os.WriteFile(filepath.Join(dir, name), contents, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
