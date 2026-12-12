-- name: BindVault :exec
INSERT INTO vaults(id, root) VALUES (1, ?) ON CONFLICT(id) DO NOTHING;

-- name: BoundVault :one
SELECT root, schema_hash, folder_hierarchies, supersession_relation, graph_revision FROM vaults WHERE id = 1;

-- name: SetSchemaHash :exec
UPDATE vaults SET schema_hash = ?, folder_hierarchies = ?, supersession_relation = ?, property_schema = ? WHERE id = 1;

-- name: GraphRevision :one
SELECT CAST(COALESCE((SELECT graph_revision FROM vaults WHERE id = 1), 0) AS INTEGER);

-- name: AdvanceGraphRevision :exec
UPDATE vaults SET graph_revision = graph_revision + 1 WHERE id = 1;

-- name: NoteHashes :many
SELECT path, content_hash FROM notes;

-- name: NoteHash :one
SELECT content_hash FROM notes WHERE path = ?;

-- name: UpsertNote :exec
INSERT INTO notes(path,title,content,content_hash,headings,entity,tags,properties)
VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(path) DO UPDATE SET title=excluded.title, content=excluded.content,
 content_hash=excluded.content_hash, headings=excluded.headings,
 entity=excluded.entity, tags=excluded.tags, properties=excluded.properties;

-- name: DeleteNote :execrows
DELETE FROM notes WHERE path = ?;

-- name: ReclassifyNote :exec
UPDATE notes SET entity=?, tags=?, properties=? WHERE path=?;

-- name: SameDestination :one
SELECT CAST(title=sqlc.arg(title) AND headings=sqlc.arg(headings) AS INTEGER) AS same
FROM notes WHERE path=sqlc.arg(path);

-- name: DeleteNoteLinks :exec
DELETE FROM links WHERE origin = ?;

-- name: DeleteNoteChunks :exec
DELETE FROM chunks WHERE path = ?;

-- name: InsertLink :exec
INSERT INTO links(origin,source,ordinal,kind,label,raw,raw_source,fragment,relation,hierarchy,tree_scope,is_hierarchy,snippet)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?);

-- name: InsertChunk :exec
INSERT INTO chunks(path,ordinal,heading,content,content_hash) VALUES(?,?,?,?,?);

-- name: LinkDestinations :many
SELECT path,title,headings FROM notes;

-- name: LinksToResolve :many
SELECT * FROM links WHERE id > sqlc.arg(after_id) ORDER BY id LIMIT 512;

-- name: NewLinksToResolve :many
SELECT * FROM links WHERE status = '' AND id > sqlc.arg(after_id) ORDER BY id LIMIT 512;

-- name: ResolveLink :exec
UPDATE links SET source=?,target=?,status=?,fragment_status=?,target_line=? WHERE id=?;

-- name: OwnedSources :many
SELECT DISTINCT source FROM links WHERE origin=? AND source<>'' AND source<>origin;
