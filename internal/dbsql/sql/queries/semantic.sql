-- name: VectorCoverage :one
SELECT count(*) AS total, count(v.content_hash) AS indexed_count
FROM chunks c LEFT JOIN semantic_vectors v
  ON v.model_key = ? AND v.content_hash = c.content_hash;

-- name: MissingVectors :many
SELECT c.content_hash, CAST(substr(c.content, 1, sqlc.arg(max_runes)) AS TEXT) AS body
FROM chunks c LEFT JOIN semantic_vectors v
  ON v.model_key = sqlc.arg(model_key) AND v.content_hash = c.content_hash
WHERE c.content_hash > sqlc.arg(after_hash) AND v.id IS NULL
GROUP BY c.content_hash ORDER BY c.content_hash LIMIT 4;

-- name: PruneVectors :exec
DELETE FROM semantic_vectors WHERE model_key = ?
  AND NOT EXISTS (SELECT 1 FROM chunks WHERE content_hash = semantic_vectors.content_hash);

-- name: SaveLiveVector :exec
INSERT INTO semantic_vectors(model_key, content_hash, vector)
SELECT sqlc.arg(model_key), sqlc.arg(content_hash), sqlc.arg(vector)
WHERE EXISTS (SELECT 1 FROM chunks c WHERE c.content_hash = sqlc.arg(content_hash))
ON CONFLICT(model_key, content_hash) DO NOTHING;

-- name: HasLiveVectors :one
SELECT EXISTS (
  SELECT 1 FROM semantic_vectors v JOIN chunks c ON c.content_hash = v.content_hash
  WHERE v.model_key = ?
);

-- name: ChunkPreview :one
SELECT n.title, CAST(substr(c.content, 1, 176) AS TEXT) AS snippet
FROM chunks c JOIN notes n ON n.path = c.path WHERE c.path = ? AND c.ordinal = ?;

-- name: RankVectors :many
SELECT c.path, c.ordinal, v.vector FROM chunks c
CROSS JOIN semantic_vectors v
WHERE v.model_key = ? AND v.content_hash = c.content_hash
ORDER BY c.path, c.ordinal;

-- name: RankScopedVectors :many
WITH allowed(paths) AS (SELECT CAST(sqlc.arg(paths) AS TEXT))
SELECT c.path, c.ordinal, v.vector FROM chunks c
CROSS JOIN semantic_vectors v
WHERE v.model_key = sqlc.arg(model_key) AND v.content_hash = c.content_hash
  AND c.path IN (SELECT value FROM json_each((SELECT paths FROM allowed)))
ORDER BY c.path, c.ordinal;
