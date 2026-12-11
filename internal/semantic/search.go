package semantic

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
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
	vectors, err := s.model.embed(ctx, s.life, []string{prefix(q, inputRunes)})
	if err != nil {
		return nil, err
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	best, err := s.rank(ctx, tx, vectors[0], limit, allowedPaths)
	if err != nil {
		return nil, err
	}
	if len(best) == 0 && allowedPaths == nil {
		return nil, ErrNotReady
	}
	results := make([]Hit, 0, len(best))
	for _, b := range best {
		preview, err := dbsql.New(tx).ChunkPreview(ctx, dbsql.ChunkPreviewParams{Path: b.path, Ordinal: int64(b.ordinal)})
		if err != nil {
			return nil, err
		}
		snippet := strings.Join(strings.Fields(preview.Snippet), " ")
		results = append(results, Hit{Path: b.path, Score: b.score, Title: preview.Title, Snippet: snippet})
	}
	return results, nil
}

// Walk chunks in note order and keep one best section per note, then cap the
// ordered result slice. Memory for ranking is proportional to limit, not to
// the corpus size, and large note bodies are read only for returned snippets.
func (s *Service) rank(ctx context.Context, tx *sql.Tx, query []float32, limit int, allowedPaths map[string]bool) ([]rankedChunk, error) {
	const maxSQLPaths = 256
	rankSQL, args := dbsql.RankVectors, []any{s.model.key}
	if allowedPaths != nil && len(allowedPaths) <= maxSQLPaths {
		paths := make([]string, 0, len(allowedPaths))
		for path, allowed := range allowedPaths {
			if allowed {
				paths = append(paths, path)
			}
		}
		raw, err := json.Marshal(paths)
		if err != nil {
			return nil, err
		}
		rankSQL, args = dbsql.RankScopedVectors, []any{s.model.key, string(raw)}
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
		if len(best) < limit {
			best = append(best, rankedChunk{})
		}
		copy(best[i+1:], best[i:])
		best[i] = current
	}
	for rows.Next() {
		var path string
		var ordinal int
		var blob sql.RawBytes
		if err := rows.Scan(&path, &ordinal, &blob); err != nil {
			return nil, err
		}
		if allowedPaths != nil && !allowedPaths[path] {
			continue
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
