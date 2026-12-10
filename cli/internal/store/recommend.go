package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	entsql "entgo.io/ent/dialect/sql"

	"theforest/cli/ent/note"
	"theforest/cli/ent/relationedge"
	"theforest/cli/internal/embedding"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
)

// Cached-vector operations need to honor a disappeared model even when no
// inference is necessary. Local models can probe availability with just stat.
func (s *Store) cachedModel(ctx context.Context) (embedding.Embedder, string, error) {
	s.embedMu.RLock()
	e, enabled, key := s.embedder, s.embeddingEnabled, s.resultKey
	s.embedMu.RUnlock()
	if !enabled || !available(e) {
		return nil, key, nil
	}
	has, err := s.hasVectors(ctx, e.ModelID())
	if err != nil || !has {
		return nil, key, err
	}
	if _, local := e.(interface{ Available() bool }); !local {
		if _, err := e.Embed(ctx, nil); err != nil {
			if errors.Is(err, embedding.ErrModelUnavailable) {
				return nil, key, nil
			}
			return nil, key, err
		}
	}
	return e, key, nil
}

// Unit-normalizing the sum of unit section vectors gives the direction of
// their centroid without giving longer sections extra weight.
type centroid []float32

func (c *centroid) add(v []float32) {
	if len(*c) == 0 {
		*c = slices.Clone(v)
	} else if len(v) == len(*c) {
		for i, x := range v {
			(*c)[i] += x
		}
	}
}

func (c centroid) unit() []float32 {
	if err := embedding.Normalize(c); err != nil {
		return nil
	}
	return c
}

func (s *Store) taskVector(ctx context.Context, e embedding.Embedder, task model.NoteSummary) ([]float32, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT dim, vector FROM note_chunks WHERE record_key=? AND model_id=? ORDER BY chunk_index", task.RecordKey, e.ModelID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var center centroid
	for rows.Next() {
		var dim int
		var blob []byte
		if err := rows.Scan(&dim, &blob); err != nil {
			return nil, err
		}
		center.add(decodeVector(blob, dim))
	}
	if err := rows.Err(); err != nil || len(center) != 0 {
		return center.unit(), err
	}
	n, err := s.GetNote(ctx, task.RecordKey)
	if err != nil || n == nil {
		return nil, err
	}
	chunks := parser.SplitHeadingChunks(model.ParsedNote{Title: n.Title, Content: n.Content})
	for batch := range slices.Chunk(chunks, 16) {
		texts := make([]string, len(batch))
		for i, c := range batch {
			texts[i] = c.Text
		}
		vectors, err := e.Embed(ctx, texts)
		if err != nil {
			return nil, err
		}
		if len(vectors) != len(texts) {
			return nil, errors.New("incomplete task embeddings")
		}
		for _, v := range vectors {
			v = slices.Clone(v)
			if err := embedding.Normalize(v); err != nil {
				return nil, err
			}
			center.add(v)
		}
	}
	return center.unit(), nil
}

// RecommendNotes compares the task centroid to each candidate's best section.
func (s *Store) RecommendNotes(ctx context.Context, task model.NoteSummary, listed map[string]bool) ([]model.SemanticRecommendation, error) {
	e, resultKey, err := s.cachedModel(ctx)
	if err != nil || e == nil {
		return nil, err
	}
	query, err := s.taskVector(ctx, e, task)
	if errors.Is(err, embedding.ErrModelUnavailable) {
		return nil, nil
	}
	if err != nil || len(query) == 0 {
		return nil, err
	}
	tx, raw, err := s.indexTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	failures, err := tx.Note.Query().Where(note.KindEQ(model.NodeKindEvidence)).Select(note.FieldRecordKey, note.FieldContent).All(ctx)
	if err != nil {
		return nil, err
	}
	failed := make(map[string]bool)
	for _, n := range failures {
		result, _ := parser.EvidenceResult(n.Content, resultKey)
		failed[n.RecordKey] = result == "failed" || result == "fail" || result == "error"
	}

	const candidates = `SELECT n.record_key, n.rel_path, n.kind, c.heading, c.dim, c.vector
		FROM note_chunks c JOIN notes n ON n.id=c.note_id
		WHERE c.model_id=? AND n.kind IN ('note','evidence') ORDER BY n.rel_path, c.chunk_index`
	var rows entsql.Rows
	if err := raw.Query(ctx, candidates, []any{e.ModelID()}, &rows); err != nil {
		return nil, err
	}
	defer rows.Close()
	type match struct {
		key, path, heading string
		score              float32
	}
	var best []match
	for rows.Next() {
		var m match
		var kind model.NodeKind
		var dim int
		var blob []byte
		if err := rows.Scan(&m.key, &m.path, &kind, &m.heading, &dim, &blob); err != nil {
			return nil, err
		}
		if listed[m.key] || kind == model.NodeKindEvidence && !failed[m.key] || dim != len(query) {
			continue
		}
		m.score = cosine(query, decodeVector(blob, dim))
		if m.score < 0.35 {
			continue
		}
		if len(best) > 0 && best[len(best)-1].key == m.key {
			if m.score > best[len(best)-1].score {
				best[len(best)-1] = m
			}
		} else {
			best = append(best, m)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(best, func(a, b match) int {
		return cmp.Or(cmp.Compare(b.score, a.score), strings.Compare(a.path, b.path))
	})
	var result []model.SemanticRecommendation
	for _, m := range best[:min(3, len(best))] {
		n, err := tx.Note.Query().Where(note.RecordKeyEQ(m.key)).Select(summaryFields...).Only(ctx)
		if err != nil {
			return nil, err
		}
		result = append(result, model.SemanticRecommendation{Note: noteSummary(n), Score: m.score, MatchedHeading: m.heading})
	}
	return result, nil
}

type semanticNote struct {
	id                  int
	noteID, path, title string
	center              centroid
}

// SuggestLinks compares document centroids in path order and retains only the
// ten highest scoring unordered pairs. Existing links in either direction win.
func (s *Store) SuggestLinks(ctx context.Context) ([]model.LinkSuggestion, error) {
	e, _, err := s.cachedModel(ctx)
	if err != nil || e == nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	const query = `SELECT n.id, n.note_id, n.rel_path, n.title, c.dim, c.vector
		FROM notes n JOIN note_chunks c ON c.note_id=n.id
		WHERE n.kind='note' AND c.model_id=? ORDER BY n.rel_path, c.chunk_index`
	rows, err := tx.QueryContext(ctx, query, e.ModelID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var docs []semanticNote
	for rows.Next() {
		var doc semanticNote
		var dim int
		var blob []byte
		if err := rows.Scan(&doc.id, &doc.noteID, &doc.path, &doc.title, &dim, &blob); err != nil {
			return nil, err
		}
		if len(docs) == 0 || docs[len(docs)-1].id != doc.id {
			docs = append(docs, doc)
		}
		docs[len(docs)-1].center.add(decodeVector(blob, dim))
	}
	if err := rows.Err(); err != nil || len(docs) < 2 {
		return nil, err
	}
	edges, err := tx.QueryContext(ctx, "SELECT "+relationedge.FromNoteColumn+", "+relationedge.ToNoteColumn+" FROM relation_edges WHERE relation=?", model.RelationLinksTo)
	if err != nil {
		return nil, err
	}
	defer edges.Close()
	linked := make(map[[2]int]bool)
	for edges.Next() {
		var a, b int
		if err := edges.Scan(&a, &b); err != nil {
			return nil, err
		}
		linked[[2]int{min(a, b), max(a, b)}] = true
	}
	if err := edges.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for i := range docs {
		docs[i].center = docs[i].center.unit()
	}
	var best []model.LinkSuggestion
	compare := func(a, b model.LinkSuggestion) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), strings.Compare(a.FromRelPath, b.FromRelPath), strings.Compare(a.ToRelPath, b.ToRelPath))
	}
	for i, from := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, to := range docs[i+1:] {
			if linked[[2]int{min(from.id, to.id), max(from.id, to.id)}] {
				continue
			}
			score := cosine(from.center, to.center)
			if score < 0.78 || len(best) == 10 && score <= best[9].Score {
				continue
			}
			v := model.LinkSuggestion{FromNoteID: from.noteID, FromRelPath: from.path, ToNoteID: to.noteID, ToRelPath: to.path, ToTitle: to.title, Score: score}
			pos, _ := slices.BinarySearchFunc(best, v, compare)
			best = slices.Insert(best, pos, v)
			best = best[:min(10, len(best))]
		}
	}
	return best, nil
}
