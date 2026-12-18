package semantic

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/gomlx/go-huggingface/tokenizers/api"
	"github.com/knights-analytics/hugot"
	"github.com/knights-analytics/hugot/pipelines"
	"wuwei.local/app/internal/dbsql"
	"wuwei.local/app/internal/index"
)

const (
	modelName  = "BAAI/bge-small-zh-v1.5"
	inputRunes = 4096
)

var (
	ErrUnavailable = index.ErrVectorsUnavailable
	ErrNotReady    = index.ErrVectorsNotReady
)

type Status struct {
	Enabled bool   `json:"enabled"`
	Indexed int    `json:"indexed"`
	Total   int    `json:"total"`
	Busy    bool   `json:"busy"`
	Error   string `json:"error,omitempty"`
}

type Hit = index.Hit

type localModel struct {
	dir, graph, key string
	gate            chan struct{}
	session         *hugot.Session
	pipeline        *pipelines.FeatureExtractionPipeline
}

func prefix(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	n := 0
	for i := range s {
		if n == limit {
			return s[:i]
		}
		n++
	}
	return s
}

func findModel(dir string) (*localModel, error) {
	m := &localModel{gate: make(chan struct{}, 1)}
	dir = cmp.Or(dir, os.Getenv("WUWEI_MODEL_DIR"))
	if dir == "" {
		if cache, err := os.UserCacheDir(); err == nil {
			dir = filepath.Join(cache, "Wuwei", "models", filepath.FromSlash(modelName))
		}
	}
	if dir == "" {
		return m, nil
	}
	reg := func(p string) bool { f, err := os.Stat(p); return err == nil && f.Mode().IsRegular() }
	if !reg(filepath.Join(dir, "tokenizer.json")) {
		dir = filepath.Join(dir, "onnx")
	}
	graph := "model.onnx"
	if !reg(filepath.Join(dir, graph)) {
		graph = filepath.Join("onnx", "model.onnx")
	}
	if !reg(filepath.Join(dir, "tokenizer.json")) || !reg(filepath.Join(dir, graph)) {
		return m, nil
	}
	sig := sha256.New()
	_, _ = io.WriteString(sig, "bge-cls-normalized-512-v1")
	for _, rel := range []string{"tokenizer.json", graph, "config.json"} {
		raw, err := os.ReadFile(filepath.Join(dir, rel))
		if os.IsNotExist(err) && rel == "config.json" {
			continue
		}
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(raw)
		_, _ = sig.Write(sum[:])
	}
	m.dir, m.graph, m.key = dir, graph, hex.EncodeToString(sig.Sum(nil))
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
		sess, err := hugot.NewGoSession(lifetime)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		p, err := sess.NewPipeline(hugot.FeatureExtractionConfig{Name: "wuwei-local", ModelPath: m.dir, OnnxFilename: m.graph})
		if err != nil {
			_ = sess.Destroy()
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		tk := p.Model.Tokenizer.GoTokenizer
		tk.AttentionMask = true
		limit := p.Model.MaxPositionEmbeddings
		if limit <= 0 || limit > 512 {
			limit = 512
		}
		if err := tk.Tokenizer.With(api.EncodeOptions{AddSpecialTokens: true, MaxLen: limit}); err != nil {
			_ = sess.Destroy()
			return nil, err
		}
		m.session, m.pipeline = sess, p
	}
	out, err := m.pipeline.RunRaw(ctx, texts)
	if err != nil {
		return nil, err
	}
	if len(out.HiddenStates) != len(texts) {
		return nil, errors.New("本地 BGE 模型未返回 last_hidden_state")
	}
	vectors := make([][]float32, len(texts))
	for i, tokens := range out.HiddenStates {
		if len(tokens) == 0 {
			return nil, errors.New("模型未返回 CLS 向量")
		}
		v := slices.Clone(tokens[0])
		var sum float64
		for _, x := range v {
			sum += float64(x) * float64(x)
		}
		if len(v) == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
			return nil, errors.New("本地模型返回无效向量")
		}
		if sum > 0 {
			inv := float32(1 / math.Sqrt(sum))
			for j := range v {
				v[j] *= inv
			}
		}
		vectors[i] = v
	}
	return vectors, nil
}

func (m *localModel) close() error {
	if m.session == nil {
		return nil
	}
	s := m.session
	m.pipeline, m.session = nil, nil
	return s.Destroy()
}

type cachedChunk struct {
	path              string
	ordinal, off, dim int
}

type vecCache struct {
	modelKey string
	stamp    [3]uint64
	chunks   []cachedChunk
	flat     []float32
}

type vecRing struct {
	mu      sync.Mutex
	entries [64]struct {
		k string
		v []float32
	}
	next int
}

func (c *vecRing) Get(k string) []float32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	for off := range c.entries {
		if e := c.entries[(c.next+len(c.entries)-1-off)%len(c.entries)]; e.k == k {
			return e.v
		}
	}
	return nil
}

func (c *vecRing) Put(k string, v []float32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[c.next].k, c.entries[c.next].v = k, v
	c.next = (c.next + 1) % len(c.entries)
}

type rankedChunk struct {
	path    string
	ordinal int
	score   float64
}

type Service struct {
	reader, writer            *sql.DB
	model                     *localModel
	embeddings                vecRing
	life                      context.Context
	stop                      context.CancelFunc
	mu                        sync.Mutex
	busy, closed, buildQueued bool
	problem                   string
	work                      sync.WaitGroup
	once                      sync.Once
	closeErr                  error
	cacheMu                   sync.RWMutex
	shm                       *dbsql.SHM
	shmInit                   bool
	cache                     *vecCache
}

func New(reader, writer *sql.DB, modelDir string) *Service {
	model, err := findModel(modelDir)
	var problem string
	if err != nil {
		model, problem = &localModel{}, err.Error()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{reader: reader, writer: writer, model: model, life: ctx, stop: cancel, problem: problem}
}

func (s *Service) operation(ctx context.Context) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, sql.ErrConnDone
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s.work.Add(1)
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.life, cancel)
	return ctx, func() { stop(); cancel(); s.work.Done() }, nil
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	ctx, done, err := s.operation(ctx)
	if err != nil {
		return Status{}, err
	}
	defer done()
	s.mu.Lock()
	st := Status{Enabled: s.model.key != "", Busy: s.busy, Error: s.problem}
	s.mu.Unlock()
	err = s.reader.QueryRowContext(ctx, `SELECT count(*), count(v.content_hash) FROM chunks c LEFT JOIN semantic_vectors v ON v.model_key = ? AND v.content_hash = c.content_hash`, s.model.key).Scan(&st.Total, &st.Indexed)
	return st, err
}

func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return sql.ErrConnDone
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.model.key == "" {
		return ErrUnavailable
	}
	if s.busy {
		s.buildQueued = true
		return nil
	}
	s.busy, s.problem = true, ""
	s.work.Add(1)
	go func() {
		defer s.work.Done()
		for {
			err := s.build(s.life)
			s.mu.Lock()
			if s.buildQueued && s.life.Err() == nil {
				s.buildQueued = false
				s.mu.Unlock()
				continue
			}
			s.busy = false
			if err != nil && !errors.Is(err, context.Canceled) {
				s.problem = err.Error()
			}
			s.mu.Unlock()
			return
		}
	}()
	return nil
}

func (s *Service) build(ctx context.Context) error {
	for after := ""; ; {
		rows, err := s.reader.QueryContext(ctx, `SELECT c.content_hash, substr(c.content, 1, ?) FROM chunks c LEFT JOIN semantic_vectors v ON v.model_key = ? AND v.content_hash = c.content_hash WHERE c.content_hash > ? AND v.id IS NULL GROUP BY c.content_hash ORDER BY c.content_hash LIMIT 64`, inputRunes, s.model.key, after)
		if err != nil {
			return err
		}
		var batch []dbsql.MissingVectorsRow
		for rows.Next() {
			var r dbsql.MissingVectorsRow
			if err := rows.Scan(&r.ContentHash, &r.Body); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			if after != "" {
				after = ""
				continue
			}
			_, err := s.writer.ExecContext(ctx, `DELETE FROM semantic_vectors WHERE model_key = ? AND NOT EXISTS (SELECT 1 FROM chunks WHERE content_hash = semantic_vectors.content_hash)`, s.model.key)
			return err
		}
		vectors := make([][]float32, 0, len(batch))
		for start := 0; start < len(batch); start += 16 {
			sub := batch[start:min(len(batch), start+16)]
			texts := make([]string, len(sub))
			for i, c := range sub {
				texts[i] = c.Body
			}
			part, err := s.model.embed(ctx, s.life, texts)
			if err != nil {
				return err
			}
			vectors = append(vectors, part...)
		}
		if err := s.write(ctx, batch, vectors); err != nil {
			return err
		}
		after = batch[len(batch)-1].ContentHash
	}
}

func (s *Service) write(ctx context.Context, batch []dbsql.MissingVectorsRow, vectors [][]float32) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	for i, c := range batch {
		vec := make([]byte, 4*len(vectors[i]))
		for j, x := range vectors[i] {
			binary.LittleEndian.PutUint32(vec[j*4:], math.Float32bits(x))
		}
		if err := q.Exec(ctx, `INSERT INTO semantic_vectors(model_key, content_hash, vector) SELECT ?1, ?2, ?3 WHERE EXISTS (SELECT 1 FROM chunks c WHERE c.content_hash = ?2) ON CONFLICT(model_key, content_hash) DO NOTHING`, s.model.key, c.ContentHash, vec); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.cacheMu.Lock()
	s.cache = nil
	if s.shm != nil {
		s.shm.Bump()
	}
	s.cacheMu.Unlock()
	return nil
}

func (s *Service) loadVecCache(ctx context.Context, q dbsql.DBTX) (*vecCache, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if !s.shmInit {
		var file string
		_ = q.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file)
		if file != "" {
			s.shm = dbsql.OpenSHM(file)
		}
		s.shmInit = true
	}
	var stamp [3]uint64
	var stampOK bool
	if s.shm != nil && !s.shm.IsMemory() {
		if stamp, stampOK = s.shm.Stamp(); stampOK && s.cache != nil && s.cache.modelKey == s.model.key && s.cache.stamp == stamp {
			return s.cache, nil
		}
	}
	rows, err := q.QueryContext(ctx, dbsql.LiveVectors, s.model.key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	vc := &vecCache{modelKey: s.model.key, stamp: stamp}
	for rows.Next() {
		var path string
		var ord int
		var blob sql.RawBytes
		if err := rows.Scan(&path, &ord, &blob); err != nil {
			return nil, err
		}
		if len(blob) == 0 || len(blob)%4 != 0 {
			vc.chunks = append(vc.chunks, cachedChunk{path: path, ordinal: ord, dim: -1})
			continue
		}
		off, dim := len(vc.flat), len(blob)/4
		for i := range dim {
			vc.flat = append(vc.flat, math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:])))
		}
		vc.chunks = append(vc.chunks, cachedChunk{path: path, ordinal: ord, off: off, dim: dim})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if stampOK {
		s.cache = vc
	}
	return vc, nil
}

func (s *Service) Search(ctx context.Context, q string, limit int, allowedPaths map[string]bool) ([]Hit, error) {
	ctx, done, err := s.operation(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if s.model.key == "" {
		return nil, ErrUnavailable
	}
	if q = strings.TrimSpace(q); q == "" || (allowedPaths != nil && len(allowedPaths) == 0) {
		return []Hit{}, nil
	}
	if limit <= 0 {
		limit = 12
	}
	limit = min(limit, 400)
	if pre, err := s.loadVecCache(ctx, s.reader); err != nil || len(pre.chunks) == 0 {
		return nil, cmp.Or(err, ErrNotReady)
	}
	trimmed := prefix(q, inputRunes)
	qv := s.embeddings.Get(trimmed)
	if qv == nil {
		vecs, err := s.model.embed(ctx, s.life, []string{trimmed})
		if err != nil {
			return nil, err
		}
		qv = vecs[0]
		s.embeddings.Put(strings.Clone(trimmed), qv)
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	best, err := s.rank(ctx, tx, qv, limit, allowedPaths)
	if err != nil {
		return nil, err
	}
	if len(best) == 0 {
		if allowedPaths == nil {
			return nil, ErrNotReady
		}
		return []Hit{}, nil
	}
	keys := make([][2]any, len(best))
	for i, b := range best {
		keys[i] = [2]any{b.path, b.ordinal}
	}
	raw, _ := json.Marshal(keys)
	rows, err := tx.QueryContext(ctx, dbsql.ChunkPreviews, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := make([]Hit, 0, len(best))
	for rows.Next() {
		b := best[len(results)]
		h := Hit{Path: b.path, Score: b.score}
		if err := rows.Scan(&h.Title, &h.Snippet); err != nil {
			return nil, err
		}
		h.Snippet = strings.Join(strings.Fields(h.Snippet), " ")
		results = append(results, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(results) != len(best) {
		return nil, sql.ErrNoRows
	}
	return results, nil
}

func (s *Service) rank(ctx context.Context, tx *sql.Tx, qv []float32, limit int, allowedPaths map[string]bool) ([]rankedChunk, error) {
	vc, err := s.loadVecCache(ctx, tx)
	if err != nil {
		return nil, err
	}
	best := make([]rankedChunk, 0, limit)
	var cur rankedChunk
	keep := func() {
		if cur.path != "" {
			if i := sort.Search(len(best), func(i int) bool { return best[i].score < cur.score }); i < limit {
				best = slices.Insert(best[:min(len(best), limit-1)], i, cur)
			}
		}
	}
	for _, c := range vc.chunks {
		if allowedPaths != nil && !allowedPaths[c.path] {
			continue
		}
		if c.dim != len(qv) {
			return nil, errors.New("向量维度与当前模型不一致")
		}
		vec := vc.flat[c.off : c.off+c.dim]
		var score float64
		for i, x := range qv {
			score += float64(x) * float64(vec[i])
		}
		score = max(-1, min(1, score))
		if cur.path != c.path {
			keep()
			cur = rankedChunk{c.path, c.ordinal, score}
		} else if score > cur.score {
			cur.ordinal, cur.score = c.ordinal, score
		}
	}
	keep()
	return best, nil
}

func (s *Service) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.stop()
		s.mu.Unlock()
		s.work.Wait()
		s.cacheMu.Lock()
		if s.shm != nil {
			s.shm.Close()
		}
		s.cache = nil
		s.cacheMu.Unlock()
		s.closeErr = s.model.close()
	})
	return s.closeErr
}
