package semantic

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"sort"
	"strings"
)

type rankedChunk struct {
	path    string
	ordinal int
	score   float64
}

func (s *Service) Search(ctx context.Context, q string, limit int) ([]Hit, error) {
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
	limit = min(limit, 100)
	// Do not initialize the model for a request that cannot return results.
	var ready bool
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM semantic_vectors v JOIN chunks c ON c.content_hash=v.content_hash WHERE v.model_key=?)`, s.model.key).Scan(&ready)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, ErrNotReady
	}
	vectors, err := s.model.embed(ctx, s.life, []string{prefix(q, inputRunes)})
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	best, err := s.rank(ctx, tx, vectors[0], limit)
	if err != nil {
		return nil, err
	}
	if len(best) == 0 {
		return nil, ErrNotReady
	}
	results := make([]Hit, 0, len(best))
	for _, b := range best {
		h := Hit{Path: b.path, Score: b.score}
		err := tx.QueryRowContext(ctx, `SELECT n.title, substr(c.content,1,176)
			FROM chunks c JOIN notes n ON n.path=c.path WHERE c.path=? AND c.ordinal=?`, b.path, b.ordinal).Scan(&h.Title, &h.Snippet)
		if err != nil {
			return nil, err
		}
		results = append(results, h)
	}
	return results, nil
}

// Walk chunks in note order and keep one best section per note, then cap the
// ordered result slice. Memory for ranking is proportional to limit, not to
// the corpus size, and large note bodies are read only for returned snippets.
func (s *Service) rank(ctx context.Context, tx *sql.Tx, query []float32, limit int) ([]rankedChunk, error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.path,c.ordinal,v.vector FROM chunks c
		CROSS JOIN semantic_vectors v WHERE v.model_key=? AND v.content_hash=c.content_hash
		ORDER BY c.path,c.ordinal`, s.model.key)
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
