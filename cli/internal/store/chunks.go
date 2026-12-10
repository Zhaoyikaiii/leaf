package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"theforest/cli/internal/embedding"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
)

const chunkSchema = `CREATE TABLE IF NOT EXISTS note_chunks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	note_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
	record_key TEXT NOT NULL,
	chunk_index INTEGER NOT NULL,
	heading TEXT NOT NULL DEFAULT '',
	chunk_hash TEXT NOT NULL,
	model_id TEXT NOT NULL,
	dim INTEGER NOT NULL,
	vector BLOB NOT NULL,
	UNIQUE(record_key, chunk_index)
);
CREATE INDEX IF NOT EXISTS idx_note_chunks_note_id ON note_chunks(note_id);
CREATE INDEX IF NOT EXISTS idx_note_chunks_model_id ON note_chunks(model_id);`

// A local backend can check its files without allocating a session. Other
// embedders report ErrModelUnavailable from Embed.
func available(e embedding.Embedder) bool {
	if e == nil {
		return false
	}
	if local, ok := e.(interface{ Available() bool }); ok {
		return local.Available()
	}
	return true
}

func encodeVector(v []float32) ([]byte, error) {
	v = slices.Clone(v)
	if err := embedding.Normalize(v); err != nil {
		return nil, err
	}
	buf := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(x))
	}
	return buf, nil
}

func decodeVector(buf []byte, dim int) []float32 {
	if dim <= 0 || len(buf)%4 != 0 || len(buf)/4 != dim {
		return nil
	}
	v := make([]float32, dim)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[4*i:]))
		if math.IsNaN(float64(v[i])) || math.IsInf(float64(v[i]), 0) {
			return nil
		}
	}
	return v
}

// Inputs are unit vectors (or zero). Incompatible embeddings never match.
func cosine(a, b []float32) float32 {
	if len(a) != len(b) {
		return 0
	}
	var dot float64
	for i, x := range a {
		dot += float64(x) * float64(b[i])
	}
	return float32(max(-1, min(1, dot)))
}

type chunkFingerprint struct{ hash, model string }
type pendingChunk struct {
	parser.HeadingChunk
	id  int
	key string
}

type chunkPlan struct {
	modelID  string
	existing map[int]map[int]chunkFingerprint
	pending  []pendingChunk
}

func newChunkPlan(ctx context.Context, tx dialect.Tx, e embedding.Embedder) (*chunkPlan, error) {
	plan := &chunkPlan{existing: make(map[int]map[int]chunkFingerprint)}
	if e != nil {
		plan.modelID = e.ModelID()
	}
	var rows entsql.Rows
	err := tx.Query(ctx, "SELECT note_id, chunk_index, chunk_hash, model_id FROM note_chunks", []any{}, &rows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, index int
		var prev chunkFingerprint
		if err := rows.Scan(&id, &index, &prev.hash, &prev.model); err != nil {
			return nil, err
		}
		if plan.existing[id] == nil {
			plan.existing[id] = make(map[int]chunkFingerprint)
		}
		plan.existing[id][index] = prev
	}
	return plan, rows.Err()
}

// Invalidate obsolete chunks in the Markdown transaction. Readers can never
// match a previous version of a section, even if inference fails or is disabled.
func (p *chunkPlan) compare(ctx context.Context, tx dialect.Tx, id int, key string, n model.ParsedNote) error {
	old := p.existing[id]
	if len(old) == 0 && p.modelID == "" {
		return nil
	}
	for _, c := range parser.SplitHeadingChunks(n) {
		prev := old[c.ChunkIndex]
		if prev.hash == c.ChunkHash {
			delete(old, c.ChunkIndex)
			if prev.model == p.modelID {
				continue
			}
		}
		if p.modelID != "" {
			p.pending = append(p.pending, pendingChunk{c, id, key})
		}
	}
	for index := range old {
		if err := tx.Exec(ctx, "DELETE FROM note_chunks WHERE note_id = ? AND chunk_index = ?", []any{id, index}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (p *chunkPlan) embed(ctx context.Context, db *sql.DB, e embedding.Embedder) (int, error) {
	embedded := 0
	for batch := range slices.Chunk(p.pending, 16) {
		texts := make([]string, len(batch))
		for i, c := range batch {
			texts[i] = c.Text
		}
		vectors, err := e.Embed(ctx, texts)
		if errors.Is(err, embedding.ErrModelUnavailable) {
			return embedded, nil
		}
		if err != nil {
			return embedded, err
		}
		if len(vectors) != len(batch) {
			return embedded, fmt.Errorf("expected %d chunk vectors, got %d", len(batch), len(vectors))
		}
		if err := writeChunkBatch(ctx, db, p.modelID, batch, vectors); err != nil {
			return embedded, err
		}
		embedded += len(batch)
	}
	return embedded, nil
}

func writeChunkBatch(ctx context.Context, db *sql.DB, modelID string, chunks []pendingChunk, vectors [][]float32) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const upsert = `INSERT INTO note_chunks(note_id, record_key, chunk_index, heading, chunk_hash, model_id, dim, vector)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(record_key, chunk_index) DO UPDATE SET
		note_id=excluded.note_id, heading=excluded.heading, chunk_hash=excluded.chunk_hash,
		model_id=excluded.model_id, dim=excluded.dim, vector=excluded.vector`
	for i, c := range chunks {
		v := vectors[i]
		if len(v) != len(vectors[0]) {
			return errors.New("inconsistent embedding dimensions")
		}
		buf, err := encodeVector(v)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, upsert, c.id, c.key, c.ChunkIndex, c.Heading, c.ChunkHash, modelID, len(v), buf); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) hasVectors(ctx context.Context, modelID string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM note_chunks WHERE model_id=?)", modelID).Scan(&exists)
	return exists, err
}
