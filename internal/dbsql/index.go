package dbsql

import "context"

type BoundVaultRow struct {
	Root, SchemaHash, FolderHierarchies  string
	SupersessionRelation, PropertySchema string
	GraphRevision                        int64
}

func (q *Queries) BoundVault(ctx context.Context) (BoundVaultRow, error) {
	var v BoundVaultRow
	err := q.db.QueryRowContext(ctx, `
SELECT root, schema_hash, folder_hierarchies, supersession_relation, property_schema, graph_revision
FROM vaults WHERE id = 1`).Scan(&v.Root, &v.SchemaHash, &v.FolderHierarchies,
		&v.SupersessionRelation, &v.PropertySchema, &v.GraphRevision)
	return v, err
}

func (q *Queries) BindVault(ctx context.Context, root string) error {
	return q.exec(ctx, "INSERT INTO vaults(id, root) VALUES (1, ?) ON CONFLICT(id) DO NOTHING", root)
}

type SetSchemaHashParams struct {
	SchemaHash, FolderHierarchies, SupersessionRelation, PropertySchema string
}

func (q *Queries) SetSchemaHash(ctx context.Context, v SetSchemaHashParams) error {
	return q.exec(ctx, `
UPDATE vaults SET schema_hash = ?, folder_hierarchies = ?, supersession_relation = ?, property_schema = ?
WHERE id = 1`, v.SchemaHash, v.FolderHierarchies, v.SupersessionRelation, v.PropertySchema)
}

func (q *Queries) GraphRevision(ctx context.Context) (int64, error) {
	return scalar[int64](q.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT graph_revision FROM vaults WHERE id = 1), 0)"))
}

func (q *Queries) AdvanceGraphRevision(ctx context.Context) error {
	return q.exec(ctx, "UPDATE vaults SET graph_revision = graph_revision + 1 WHERE id = 1")
}

type NoteHashesRow struct{ Path, ContentHash string }

// An empty string selects the whole catalog. A JSON empty array selects no notes.
func pathFilter(paths string) (string, []any) {
	if paths == "" {
		return "", nil
	}
	return " WHERE path IN (SELECT value FROM json_each(?))", []any{paths}
}

func (q *Queries) NoteHashes(ctx context.Context, paths string) ([]NoteHashesRow, error) {
	filter, args := pathFilter(paths)
	return many(ctx, q, "SELECT path, content_hash FROM notes"+filter, func(n *NoteHashesRow) []any {
		return []any{&n.Path, &n.ContentHash}
	}, args...)
}

type Note struct {
	Path, Title, Content, ContentHash           string
	Headings, Entity, Aliases, Tags, Properties string
}

type UpsertNoteParams = Note

func (q *Queries) UpsertNote(ctx context.Context, n Note) error {
	return q.exec(ctx, `
INSERT INTO notes(path, title, content, content_hash, headings, entity, aliases, tags, properties)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(path) DO UPDATE SET title = excluded.title, content = excluded.content,
    content_hash = excluded.content_hash, headings = excluded.headings,
    entity = excluded.entity, aliases = excluded.aliases, tags = excluded.tags, properties = excluded.properties`,
		n.Path, n.Title, n.Content, n.ContentHash, n.Headings, n.Entity, n.Aliases, n.Tags, n.Properties)
}

// OptimizeFTS merges the segments left by the initial bulk import.
func (q *Queries) OptimizeFTS(ctx context.Context) error {
	return q.exec(ctx, "INSERT INTO note_search(note_search) VALUES ('optimize')")
}

func (q *Queries) DeleteNote(ctx context.Context, path string) error {
	return q.exec(ctx, "DELETE FROM notes WHERE path = ?", path)
}

type ReclassifyNoteParams struct{ Entity, Aliases, Tags, Properties, Path string }

func (q *Queries) ReclassifyNote(ctx context.Context, n ReclassifyNoteParams) error {
	return q.exec(ctx, "UPDATE notes SET entity = ?, aliases = ?, tags = ?, properties = ? WHERE path = ?",
		n.Entity, n.Aliases, n.Tags, n.Properties, n.Path)
}

type SameDestinationParams struct{ Title, Headings, Aliases, Path string }

func (q *Queries) SameDestination(ctx context.Context, n SameDestinationParams) (int64, error) {
	return scalar[int64](q.db.QueryRowContext(ctx, "SELECT title = ? AND headings = ? AND aliases = ? FROM notes WHERE path = ?",
		n.Title, n.Headings, n.Aliases, n.Path))
}

func (q *Queries) LinkDestinations(ctx context.Context) ([]SameDestinationParams, error) {
	return many(ctx, q, "SELECT path, title, headings, aliases FROM notes", func(n *SameDestinationParams) []any {
		return []any{&n.Path, &n.Title, &n.Headings, &n.Aliases}
	})
}

func (q *Queries) DeleteNoteChunks(ctx context.Context, path string) error {
	return q.exec(ctx, "DELETE FROM chunks WHERE path = ?", path)
}

type InsertChunkParams struct {
	Path, Heading, Content, ContentHash string
	Ordinal                             int64
}

func (q *Queries) InsertChunk(ctx context.Context, c InsertChunkParams) error {
	return q.exec(ctx, "INSERT INTO chunks(path, ordinal, heading, content, content_hash) VALUES (?, ?, ?, ?, ?)",
		c.Path, c.Ordinal, c.Heading, c.Content, c.ContentHash)
}

func (q *Queries) DeleteNoteLinks(ctx context.Context, path string) error {
	return q.exec(ctx, "DELETE FROM links WHERE origin = ?", path)
}

type InsertLinkParams struct {
	Origin, Source, Kind, Label, Raw, RawSource       string
	Fragment, Relation, Hierarchy, TreeScope, Snippet string
	Ordinal                                           int64
	IsHierarchy                                       bool
}

func (q *Queries) InsertLink(ctx context.Context, l InsertLinkParams) error {
	return q.exec(ctx, `
INSERT INTO links(origin, source, ordinal, kind, label, raw, raw_source, fragment,
                  relation, hierarchy, tree_scope, is_hierarchy, snippet)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.Origin, l.Source, l.Ordinal, l.Kind, l.Label, l.Raw, l.RawSource, l.Fragment,
		l.Relation, l.Hierarchy, l.TreeScope, l.IsHierarchy, l.Snippet)
}

type ResolveLinkParams struct {
	ID, TargetLine                         int64
	Source, Target, Status, FragmentStatus string
}

type Link struct {
	ResolveLinkParams
	Origin, Kind, Raw, RawSource, Fragment string
}

func (q *Queries) LinksToResolve(ctx context.Context, afterID int64) ([]Link, error) {
	return q.links(ctx, "", afterID)
}

func (q *Queries) NewLinksToResolve(ctx context.Context, afterID int64) ([]Link, error) {
	return q.links(ctx, "status = '' AND ", afterID)
}

// Only read the fields needed for resolution. The partial index on unresolved
// links requires a literal status predicate in the incremental query.
func (q *Queries) links(ctx context.Context, filter string, afterID int64) ([]Link, error) {
	return many(ctx, q, `
SELECT id, origin, source, kind, raw, raw_source, fragment, target, status, fragment_status, target_line
FROM links WHERE `+filter+"id > ? ORDER BY id LIMIT 512", func(l *Link) []any {
		return []any{&l.ID, &l.Origin, &l.Source, &l.Kind, &l.Raw, &l.RawSource, &l.Fragment,
			&l.Target, &l.Status, &l.FragmentStatus, &l.TargetLine}
	}, afterID)
}

func (q *Queries) ResolveLink(ctx context.Context, l ResolveLinkParams) error {
	return q.exec(ctx, `
UPDATE links SET source = ?, target = ?, status = ?, fragment_status = ?, target_line = ? WHERE id = ?`,
		l.Source, l.Target, l.Status, l.FragmentStatus, l.TargetLine, l.ID)
}

func (q *Queries) OwnedSources(ctx context.Context, origin string) ([]string, error) {
	return many(ctx, q, "SELECT DISTINCT source FROM links WHERE origin = ? AND source <> '' AND source <> origin",
		func(s *string) []any { return []any{s} }, origin)
}
