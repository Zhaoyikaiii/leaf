package semantic

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"

	"leaf.local/app/internal/dbsql"
)

type rankedChunk struct {
	path    string
	ordinal int
	score   float64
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
	q = strings.TrimSpace(q)
	if q == "" {
		return []Hit{}, nil
	}
	if limit <= 0 {
		limit = 12
	}
	limit = min(limit, 400)
	if allowedPaths != nil && len(allowedPaths) == 0 {
		return []Hit{}, nil
	}
	// Do not initialize the model for a request that cannot return results.
	ready, err := dbsql.New(s.reader).HasLiveVectors(ctx, s.model.key)
	if err != nil {
		return nil, err
	}
	if ready == 0 {
		return nil, ErrNotReady
	}
	v, err := s.queryVector(ctx, prefix(q, inputRunes))
	if err != nil {
		return nil, err
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	best, err := s.rank(ctx, tx, v, limit, allowedPaths)
	if err != nil {
		return nil, err
	}
	if len(best) == 0 && allowedPaths == nil {
		return nil, ErrNotReady
	}
	return previews(ctx, tx, best)
}

// A query vector depends only on the loaded model and input. Reuse it across
// scopes and revisions, but always rank against the live chunks.
func (s *Service) queryVector(ctx context.Context, q string) ([]float32, error) {
	if v := s.embeddings.Get(q); v != nil {
		return v, nil
	}
	vectors, err := s.model.embed(ctx, s.life, []string{q})
	if err != nil {
		return nil, err
	}
	s.embeddings.Put(strings.Clone(q), vectors[0])
	return vectors[0], nil
}

func previews(ctx context.Context, tx *sql.Tx, best []rankedChunk) ([]Hit, error) {
	keys := make([][2]any, len(best))
	for i, b := range best {
		keys[i] = [2]any{b.path, b.ordinal}
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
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

// Walk chunks in note order and keep one best section per note, then cap the
// ordered result slice. Memory for ranking is proportional to limit, not to
// the corpus size, and large note bodies are read only for returned snippets.
func (s *Service) rank(ctx context.Context, tx *sql.Tx, query []float32, limit int, allowedPaths map[string]bool) ([]rankedChunk, error) {
	rankSQL, args := dbsql.RankVectors, []any{s.model.key}
	if allowedPaths != nil {
		paths, err := dbsql.PathList(allowedPaths)
		if err != nil {
			return nil, err
		}
		rankSQL, args = dbsql.RankScopedVectors, []any{s.model.key, paths}
	}
	rows, err := tx.QueryContext(ctx, rankSQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	best := make([]rankedChunk, 0, limit)
	var current rankedChunk
	keep := func() {
		if current.path == "" {
			return
		}
		// Equal scores remain ordered by path, the database's input order.
		i := sort.Search(len(best), func(i int) bool { return best[i].score < current.score })
		if i == limit {
			return
		}
		best = slices.Insert(best[:min(len(best), limit-1)], i, current)
	}
	for rows.Next() {
		var path string
		var ordinal int
		var blob sql.RawBytes
		if err := rows.Scan(&path, &ordinal, &blob); err != nil {
			return nil, err
		}
		if len(blob) != len(query)*4 {
			return nil, errors.New("向量维度与当前模型不一致")
		}
		var score float64
		for i, q := range query {
			x := math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:]))
			score += float64(q) * float64(x)
		}
		score = max(-1, min(1, score))
		if current.path != path {
			keep()
			current = rankedChunk{path, ordinal, score}
		} else if score > current.score {
			current.ordinal, current.score = ordinal, score
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	keep()
	return best, nil
}
