package store

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	entsql "entgo.io/ent/dialect/sql"

	"theforest/cli/internal/model"
)

func searchLimit(limit int) int {
	if limit <= 0 {
		return 20
	}
	return limit
}

func keywordMatch(term string) (string, []any) {
	if utf8.RuneCountInString(term) >= 3 {
		phrase := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
		return "note_fts MATCH ?", []any{phrase}
	}
	// Trigram FTS cannot match fewer than three Unicode code points.
	var parts []string
	var args []any
	for _, column := range []string{"note_id", "title", "summary", "content", "tags"} {
		parts = append(parts, "instr(lower(note_fts."+column+"), lower(?)) > 0")
		args = append(args, term)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

type searchHit struct {
	note     model.NoteSummary
	semantic float32
	score    float64
}

func (s *Store) hybridSearch(ctx context.Context, filter model.SearchFilter, cfg model.VaultConfig, modelID string, query []float32) ([]model.NoteSummary, error) {
	tx, raw, err := s.indexTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	meta := filter
	meta.Query, meta.Limit = "", math.MaxInt
	eligible, err := s.listFiltered(ctx, meta, cfg, tx)
	if err != nil || len(eligible) == 0 {
		return eligible, err
	}
	hits := make(map[string]*searchHit, len(eligible))
	for _, n := range eligible {
		hits[n.RecordKey] = &searchHit{note: n}
	}
	const rrfK = 60
	where, args := keywordMatch(filter.Query)
	order := "n.rel_path"
	if utf8.RuneCountInString(filter.Query) >= 3 {
		order = "bm25(note_fts), " + order
	}
	var words entsql.Rows
	err = raw.Query(ctx, "SELECT n.record_key FROM note_fts JOIN notes n ON n.id=note_fts.rowid WHERE "+where+" ORDER BY "+order, args, &words)
	if err != nil {
		return nil, err
	}
	defer words.Close()
	rank := 0
	for words.Next() {
		var key string
		if err := words.Scan(&key); err != nil {
			return nil, err
		}
		if h := hits[key]; h != nil {
			rank++
			h.score = 1 / float64(rrfK+rank)
		}
	}
	if err := words.Err(); err != nil {
		return nil, err
	}
	var rows entsql.Rows
	err = raw.Query(ctx, "SELECT record_key, dim, vector FROM note_chunks WHERE model_id=?", []any{modelID}, &rows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var dim int
		var buf []byte
		if err := rows.Scan(&key, &dim, &buf); err != nil {
			return nil, err
		}
		if h := hits[key]; h != nil && dim == len(query) {
			h.semantic = max(h.semantic, cosine(query, decodeVector(buf, dim)))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var semantic, merged []*searchHit
	for _, h := range hits {
		if h.semantic > 0 {
			semantic = append(semantic, h)
		}
		if h.semantic > 0 || h.score > 0 {
			merged = append(merged, h)
		}
	}
	slices.SortFunc(semantic, func(a, b *searchHit) int {
		return cmp.Or(cmp.Compare(b.semantic, a.semantic), strings.Compare(a.note.RelPath, b.note.RelPath))
	})
	for i, h := range semantic {
		h.score += 1 / float64(rrfK+i+1)
	}
	slices.SortFunc(merged, func(a, b *searchHit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), strings.Compare(a.note.RelPath, b.note.RelPath))
	})
	out := make([]model.NoteSummary, min(len(merged), searchLimit(filter.Limit)))
	for i := range out {
		out[i] = merged[i].note
	}
	return out, nil
}
