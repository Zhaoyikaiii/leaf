package dbsql

import "context"

// The input is a JSON array of [path, ordinal] pairs, already in rank order.
const ChunkPreviews = `
SELECT n.title, substr(c.content, 1, 176)
FROM json_each(?) r CROSS JOIN chunks c CROSS JOIN notes n
WHERE c.path=json_extract(r.value,'$[0]') AND c.ordinal=json_extract(r.value,'$[1]')
  AND n.path=c.path ORDER BY r.key`

func (q *Queries) HasLiveVectors(ctx context.Context, modelKey string) (int64, error) {
	return scalar[int64](q.db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM semantic_vectors v JOIN chunks c ON c.content_hash = v.content_hash
    WHERE v.model_key = ?
)`, modelKey))
}

type MissingVectorsParams struct {
	MaxRunes            int64
	ModelKey, AfterHash string
}

type MissingVectorsRow struct{ ContentHash, Body string }

func (q *Queries) MissingVectors(ctx context.Context, p MissingVectorsParams) ([]MissingVectorsRow, error) {
	return many(ctx, q, `
SELECT c.content_hash, substr(c.content, 1, ?)
FROM chunks c LEFT JOIN semantic_vectors v ON v.model_key = ? AND v.content_hash = c.content_hash
WHERE c.content_hash > ? AND v.id IS NULL
GROUP BY c.content_hash ORDER BY c.content_hash LIMIT 4`, func(v *MissingVectorsRow) []any {
		return []any{&v.ContentHash, &v.Body}
	}, p.MaxRunes, p.ModelKey, p.AfterHash)
}

func (q *Queries) PruneVectors(ctx context.Context, modelKey string) error {
	return q.exec(ctx, `
DELETE FROM semantic_vectors WHERE model_key = ?
  AND NOT EXISTS (SELECT 1 FROM chunks WHERE content_hash = semantic_vectors.content_hash)`, modelKey)
}

const vectors = `
SELECT c.path, c.ordinal, v.vector FROM chunks c CROSS JOIN semantic_vectors v
WHERE v.model_key = ? AND v.content_hash = c.content_hash`

const RankVectors = vectors + " ORDER BY c.path, c.ordinal"
const RankScopedVectors = vectors + " AND c.path IN (SELECT value FROM json_each(?)) ORDER BY c.path, c.ordinal"

type SaveLiveVectorParams struct {
	ModelKey, ContentHash string
	Vector                []byte
}

func (q *Queries) SaveLiveVector(ctx context.Context, v SaveLiveVectorParams) error {
	return q.exec(ctx, `
INSERT INTO semantic_vectors(model_key, content_hash, vector)
SELECT ?1, ?2, ?3 WHERE EXISTS (SELECT 1 FROM chunks c WHERE c.content_hash = ?2)
ON CONFLICT(model_key, content_hash) DO NOTHING`, v.ModelKey, v.ContentHash, v.Vector)
}

type VectorCoverageRow struct{ Total, IndexedCount int64 }

func (q *Queries) VectorCoverage(ctx context.Context, modelKey string) (VectorCoverageRow, error) {
	var row VectorCoverageRow
	err := q.db.QueryRowContext(ctx, `
SELECT count(*), count(v.content_hash)
FROM chunks c LEFT JOIN semantic_vectors v ON v.model_key = ? AND v.content_hash = c.content_hash`,
		modelKey).Scan(&row.Total, &row.IndexedCount)
	return row, err
}
