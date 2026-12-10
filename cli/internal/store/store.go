// Package store maintains the vault's rebuildable SQLite search and graph index.
package store

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"theforest/cli/ent"
	"theforest/cli/ent/note"
	"theforest/cli/ent/predicate"
	"theforest/cli/ent/relationedge"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
)

type Store struct {
	db     *sql.DB
	client *ent.Client
	dbPath string
}

// Ent's generated Tx exposes the entity builders but not raw SQL. Capture the
// same transaction at Begin time for FTS5, which has no Ent entity.
type syncTxKey struct{}
type indexDriver struct{ *entsql.Driver }

func (d indexDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := d.Driver.Tx(ctx)
	if dest, ok := ctx.Value(syncTxKey{}).(*dialect.Tx); ok && err == nil {
		*dest = tx
	}
	return tx, err
}

var memorySequence atomic.Uint64

func OpenDisk(ctx context.Context, dbPath string) (*Store, error) {
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, err
	}
	name := filepath.ToSlash(abs)
	// In a file URI the drive letter belongs to the path, e.g. file:///C:/vault.
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	file := url.URL{Scheme: "file", Path: name}
	return open(ctx, file.String(), abs)
}

func OpenMemory(ctx context.Context) (*Store, error) {
	dsn := fmt.Sprintf("file:forest_mem_%d?mode=memory&cache=shared", memorySequence.Add(1))
	return open(ctx, dsn, "")
}

func open(ctx context.Context, dsn, dbPath string) (*Store, error) {
	// DSN pragmas apply to every physical connection opened by the pool.
	separator := "?"
	if dbPath == "" {
		separator = "&"
	}
	db, err := sql.Open("sqlite", dsn+separator+"_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)")
	if err != nil {
		return nil, err
	}
	if dbPath == "" {
		db.SetMaxOpenConns(1)
	} else if _, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable WAL: %w", err)
	}
	client := ent.NewClient(ent.Driver(indexDriver{entsql.OpenDB(dialect.SQLite, db)}))
	if err := client.Schema.Create(ctx); err != nil {
		client.Close()
		return nil, fmt.Errorf("migrate index: %w", err)
	}
	const ftsSchema = `CREATE VIRTUAL TABLE IF NOT EXISTS note_fts USING fts5(
		record_key UNINDEXED, note_id, title, summary, content, tags, tokenize = 'trigram'
	)`
	if _, err := db.ExecContext(ctx, ftsSchema); err != nil {
		client.Close()
		return nil, fmt.Errorf("create note_fts: %w", err)
	}
	return &Store{db: db, client: client, dbPath: dbPath}, nil
}

// Close releases the Ent driver, which owns the shared *sql.DB.
func (s *Store) Close() error     { return s.client.Close() }
func (s *Store) Ent() *ent.Client { return s.client }

func (s *Store) SyncVault(ctx context.Context, vaultRoot string, cfg model.VaultConfig, fullRebuild bool) (model.SyncReport, error) {
	start := time.Now()
	files, err := parser.DiscoverMarkdownFiles(vaultRoot, cfg.Index.IgnoreDirs)
	if err != nil {
		return model.SyncReport{}, err
	}
	var sqlTx dialect.Tx
	tx, err := s.client.Tx(context.WithValue(ctx, syncTxKey{}, &sqlTx))
	if err != nil {
		return model.SyncReport{}, err
	}
	defer tx.Rollback()
	report, err := syncFiles(ctx, tx, sqlTx, files, cfg.Schema.Frontmatter, fullRebuild)
	if err != nil {
		return model.SyncReport{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.SyncReport{}, err
	}
	report.DurationMS = time.Since(start).Milliseconds()
	return report, nil
}

func syncFiles(ctx context.Context, tx *ent.Tx, sqlTx dialect.Tx, files []parser.DiscoveredFile, keys model.FrontmatterKeys, full bool) (model.SyncReport, error) {
	report := model.SyncReport{FullRebuild: full, TotalNotes: len(files)}
	if full {
		if _, err := tx.RelationEdge.Delete().Exec(ctx); err != nil {
			return report, err
		}
		if _, err := tx.Note.Delete().Exec(ctx); err != nil {
			return report, err
		}
		if err := sqlTx.Exec(ctx, "DELETE FROM note_fts", []any{}, nil); err != nil {
			return report, err
		}
	}
	notes, err := tx.Note.Query().Select(note.FieldID, note.FieldRecordKey, note.FieldContentHash).All(ctx)
	if err != nil {
		return report, err
	}
	missing := make(map[string]*ent.Note, len(notes))
	for _, n := range notes {
		missing[n.RecordKey] = n
	}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		raw, err := os.ReadFile(file.AbsPath)
		if err != nil {
			return report, err
		}
		key := parser.RecordKey(file.RelPath)
		old := missing[key]
		delete(missing, key)
		hash := parser.SHA256Hex(raw)
		if old != nil && old.ContentHash == hash {
			report.Unchanged++
			continue
		}
		n, err := parser.ParseMarkdown(file.RelPath, string(raw), keys)
		if err != nil {
			return report, err
		}
		id, err := saveNote(ctx, tx, key, old, n)
		if err != nil {
			return report, fmt.Errorf("index %s: %w", file.RelPath, err)
		}
		// Use the Ent primary key as FTS rowid. Replacing or deleting a
		// single document then needs no scan of the unindexed record_key.
		const putFTS = `INSERT OR REPLACE INTO note_fts
			(rowid, record_key, note_id, title, summary, content, tags) VALUES (?, ?, ?, ?, ?, ?, ?)`
		if err := sqlTx.Exec(ctx, putFTS, []any{id, key, n.NoteID, n.Title, n.Summary, n.Content, strings.Join(n.Tags, " ")}, nil); err != nil {
			return report, fmt.Errorf("index %s in FTS: %w", file.RelPath, err)
		}
		if old == nil {
			report.Added++
		} else {
			report.Updated++
		}
	}
	if !full {
		if report.Added == 0 && report.Updated == 0 && len(missing) == 0 {
			return report, nil
		}
		// Edges have required foreign keys. Clear before deleting their endpoints.
		if _, err := tx.RelationEdge.Delete().Exec(ctx); err != nil {
			return report, err
		}
	}
	for _, n := range missing {
		if err := tx.Note.DeleteOneID(n.ID).Exec(ctx); err != nil {
			return report, err
		}
		if err := sqlTx.Exec(ctx, "DELETE FROM note_fts WHERE rowid = ?", []any{n.ID}, nil); err != nil {
			return report, err
		}
		report.Deleted++
	}
	if err := rebuildEdges(ctx, tx, &report); err != nil {
		return report, err
	}
	return report, nil
}

func saveNote(ctx context.Context, tx *ent.Tx, key string, old *ent.Note, n model.ParsedNote) (int, error) {
	frontmatter, err := json.Marshal(n.Frontmatter)
	if err != nil {
		return 0, err
	}
	headings := make([]model.HeadingSummary, len(n.Headings))
	for i, h := range n.Headings {
		headings[i] = model.HeadingSummary{Level: h.Level, Text: h.Text, Line: h.Line}
	}
	var m *ent.NoteMutation
	var save func(context.Context) (*ent.Note, error)
	if old == nil {
		create := tx.Note.Create().SetRecordKey(key)
		m, save = create.Mutation(), create.Save
	} else {
		update := tx.Note.UpdateOneID(old.ID).Select(note.FieldID)
		m, save = update.Mutation(), update.Save
	}
	m.SetRelPath(n.RelPath)
	m.SetNoteID(n.NoteID)
	m.SetTitle(n.Title)
	m.SetKind(n.Kind)
	m.SetTags(n.Tags)
	m.SetRuleRefs(n.RuleRefs)
	m.SetEvidenceRefs(n.EvidenceRefs)
	m.SetDependsOn(n.DependsOn)
	m.SetRelated(n.Related)
	m.SetNextFiles(n.NextFiles)
	m.SetLinks(n.Links)
	m.SetHeadings(headings)
	m.SetSummary(n.Summary)
	m.SetContent(n.Content)
	m.SetContentHash(n.ContentHash)
	m.SetFrontmatterJSON(string(frontmatter))
	m.SetIndexedAt(time.Now().UTC())
	setOptional(n.Status, m.SetStatus, m.ClearStatus)
	setOptional(n.Project, m.SetProject, m.ClearProject)
	setOptional(n.Kanban, m.SetKanban, m.ClearKanban)
	setOptional(n.Sprint, m.SetSprint, m.ClearSprint)
	setOptional(n.Task, m.SetTask, m.ClearTask)
	setOptional(n.RuleScope, m.SetRuleScope, m.ClearRuleScope)
	setOptional(n.Owner, m.SetOwner, m.ClearOwner)
	setOptional(n.Assignee, m.SetAssignee, m.ClearAssignee)
	setOptional(n.Decision, m.SetDecision, m.ClearDecision)
	setOptional(n.FromAgent, m.SetFromAgent, m.ClearFromAgent)
	setOptional(n.ToAgent, m.SetToAgent, m.ClearToAgent)
	row, err := save(ctx)
	if err != nil {
		return 0, err
	}
	return row.ID, nil
}

func setOptional[T ~string](value *T, set func(T), clear func()) {
	if value == nil || *value == "" {
		clear()
		return
	}
	set(*value)
}

// Stats counts notes and edges in a single SQLite snapshot.
func (s *Store) Stats(ctx context.Context) (model.IndexStats, error) {
	const counts = `SELECT kind, NULL AS relation, COUNT(*) FROM notes GROUP BY kind
		UNION ALL SELECT NULL, relation, COUNT(*) FROM relation_edges GROUP BY relation`
	rows, err := s.db.QueryContext(ctx, counts)
	if err != nil {
		return model.IndexStats{}, err
	}
	defer rows.Close()
	stats := model.IndexStats{ByKind: make(map[model.NodeKind]int), ByEdge: make(map[model.RelationKind]int)}
	for rows.Next() {
		var kind sql.Null[model.NodeKind]
		var relation sql.Null[model.RelationKind]
		var count int
		if err := rows.Scan(&kind, &relation, &count); err != nil {
			return model.IndexStats{}, err
		}
		if kind.Valid {
			stats.ByKind[kind.V] = count
			stats.TotalNotes += count
		} else {
			stats.ByEdge[relation.V] = count
			stats.TotalEdges += count
		}
	}
	return stats, rows.Err()
}

var summaryFields = []string{
	note.FieldID, note.FieldRecordKey, note.FieldRelPath, note.FieldNoteID, note.FieldKind, note.FieldTitle,
	note.FieldStatus, note.FieldProject, note.FieldKanban, note.FieldSprint, note.FieldTask, note.FieldRuleScope,
	note.FieldAssignee, note.FieldDecision, note.FieldFromAgent, note.FieldToAgent, note.FieldTags,
	note.FieldHeadings, note.FieldSummary, note.FieldContentHash,
}

func noteSummary(n *ent.Note) model.NoteSummary {
	return model.NoteSummary{
		RecordKey: n.RecordKey, RelPath: n.RelPath, NoteID: n.NoteID, Kind: n.Kind, Title: n.Title,
		Status: n.Status, Project: n.Project, Kanban: n.Kanban, Sprint: n.Sprint, Task: n.Task,
		RuleScope: n.RuleScope, Assignee: n.Assignee,
		Decision: n.Decision, FromAgent: n.FromAgent, ToAgent: n.ToAgent, Tags: n.Tags,
		Headings: n.Headings, Summary: n.Summary, ContentHash: n.ContentHash,
	}
}

func lookupNote(ctx context.Context, client *ent.Client, identifier string) (*ent.Note, error) {
	id := strings.TrimSpace(identifier)
	if id == "" {
		return nil, nil
	}
	rel := parser.NormalizeRelPath(id)
	query := client.Note.Query().Where(note.Or(
		note.RelPathEQ(rel), note.RecordKeyEQ(id), note.NoteIDEQ(id), note.NoteIDEqualFold(id),
		note.RelPathIn(rel+".md", rel+".MD", rel+".Md", rel+".mD"),
	))
	// Prefer the exact path even when another note uses that spelling as its ID.
	// The final path ordering also makes duplicate user-supplied IDs deterministic.
	row, err := query.Order(func(sel *entsql.Selector) {
		sel.OrderExpr(entsql.Expr(`CASE WHEN rel_path = ? THEN 0 WHEN record_key = ? THEN 1
			WHEN note_id = ? THEN 2 WHEN note_id = ? COLLATE NOCASE THEN 3 ELSE 4 END`, rel, id, id, id))
	}, note.ByRelPath()).First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	return row, err
}

func (s *Store) GetNote(ctx context.Context, identifier string) (*model.NoteDetail, error) {
	n, err := lookupNote(ctx, s.client, identifier)
	if err != nil || n == nil {
		return nil, err
	}
	detail := &model.NoteDetail{
		NoteSummary: noteSummary(n), Owner: n.Owner, RuleRefs: n.RuleRefs, EvidenceRefs: n.EvidenceRefs,
		DependsOn: n.DependsOn, Related: n.Related, NextFiles: n.NextFiles, Content: n.Content,
	}
	if err := json.Unmarshal([]byte(n.FrontmatterJSON), &detail.Frontmatter); err != nil {
		return nil, fmt.Errorf("decode frontmatter of %s: %w", n.RelPath, err)
	}
	return detail, nil
}

func (s *Store) ListNotes(ctx context.Context, filter model.SearchFilter) ([]model.NoteSummary, error) {
	q := s.client.Note.Query()
	if filter.Kind != "" {
		q.Where(note.KindEQ(filter.Kind))
	}
	for _, f := range []struct {
		value string
		equal func(string) predicate.Note
	}{
		{filter.Project, note.ProjectEQ}, {filter.Kanban, note.KanbanEQ}, {filter.Sprint, note.SprintEQ},
		{filter.Task, note.TaskEQ}, {filter.Status, note.StatusEQ},
	} {
		if f.value != "" {
			q.Where(f.equal(f.value))
		}
	}
	if filter.Tag != "" {
		q.Where(func(sel *entsql.Selector) {
			sel.Where(sqljson.ValueContains(sel.C(note.FieldTags), filter.Tag))
		})
	}
	if term := filter.Query; term != "" {
		q.Where(func(sel *entsql.Selector) {
			// Trigrams cannot match fewer than three Unicode code points.
			var matches *entsql.Predicate
			if utf8.RuneCountInString(term) >= 3 {
				phrase := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
				matches = entsql.ExprP("note_fts MATCH ?", phrase)
			} else {
				var parts []*entsql.Predicate
				for _, column := range []string{"note_id", "title", "summary", "content", "tags"} {
					parts = append(parts, entsql.ExprP("instr(lower("+column+"), lower(?)) > 0", term))
				}
				matches = entsql.Or(parts...)
			}
			hits := entsql.Select("rowid").From(entsql.Table("note_fts")).Where(matches)
			sel.Where(entsql.In(sel.C(note.FieldID), hits))
		})
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	rows, err := q.Order(note.ByRelPath()).Limit(limit).Select(summaryFields...).All(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]model.NoteSummary, len(rows))
	for i, n := range rows {
		result[i] = noteSummary(n)
	}
	return result, nil
}

type referenceMap map[string]*ent.Note

func (refs referenceMap) add(key string, n *ent.Note) {
	if _, exists := refs[key]; exists {
		refs[key] = nil // An ambiguous reference must never select an arbitrary note.
	} else {
		refs[key] = n
	}
}

type referenceIndex struct {
	paths, ids, foldedIDs, extensionless, stems, titles referenceMap
}

func withoutMarkdownExtension(name string) string {
	if ext := path.Ext(name); strings.EqualFold(ext, ".md") {
		return strings.TrimSuffix(name, ext)
	}
	return name
}

func newReferenceIndex(notes []*ent.Note) referenceIndex {
	idx := referenceIndex{
		paths: referenceMap{}, ids: referenceMap{}, foldedIDs: referenceMap{},
		extensionless: referenceMap{}, stems: referenceMap{}, titles: referenceMap{},
	}
	for _, n := range notes {
		base := withoutMarkdownExtension(n.RelPath)
		idx.paths.add(n.RelPath, n)
		idx.ids.add(n.NoteID, n)
		idx.foldedIDs.add(strings.ToLower(n.NoteID), n)
		idx.extensionless.add(base, n)
		idx.stems.add(strings.ToLower(path.Base(base)), n)
		idx.titles.add(strings.ToLower(n.Title), n)
	}
	return idx
}

func (idx referenceIndex) lookup(sourcePath, raw string) *ent.Note {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "[[") && strings.HasSuffix(raw, "]]") {
		raw = raw[2 : len(raw)-2]
		if i := strings.IndexAny(raw, "|#"); i >= 0 {
			raw = raw[:i]
		}
		raw = strings.TrimSpace(raw)
	}
	if raw == "" {
		return nil
	}
	p := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
		p = path.Join(path.Dir(sourcePath), p)
	}
	p = path.Clean(strings.TrimLeft(p, "/"))
	if p == ".." || strings.HasPrefix(p, "../") {
		return nil
	}
	if n, ok := idx.paths[p]; ok {
		return n
	}
	if n, ok := idx.ids[raw]; ok {
		return n
	}
	folded := strings.ToLower(raw)
	if n, ok := idx.foldedIDs[folded]; ok {
		return n
	}
	base := withoutMarkdownExtension(p)
	if n, ok := idx.extensionless[base]; ok {
		return n
	}
	if n, ok := idx.stems[strings.ToLower(base)]; ok {
		return n
	}
	return idx.titles[folded]
}

func (idx referenceIndex) resolve(source *ent.Note, raw string, kind model.NodeKind) *ent.Note {
	target := idx.lookup(source.RelPath, raw)
	if target != nil && kind != "" && target.Kind != kind {
		return nil
	}
	return target
}

func addScopedRuleEdges(notes []*ent.Note, idx referenceIndex, govern func(subject, rule *ent.Note)) {
	ownerOf := func(n *ent.Note, ref *string, kind model.NodeKind) *ent.Note {
		if ref == nil {
			return nil
		}
		return idx.resolve(n, *ref, kind)
	}
	var global []*ent.Note
	byOwner := make(map[*ent.Note][]*ent.Note)
	// A project name can group documents even before the project note exists.
	byProjectName := make(map[string][]*ent.Note)
	for _, rule := range notes {
		if rule.Kind != model.NodeKindRule || rule.RuleScope == nil {
			continue
		}
		var owner *ent.Note
		switch *rule.RuleScope {
		case model.RuleScopeGlobal:
			global = append(global, rule)
		case model.RuleScopeProject:
			owner = ownerOf(rule, rule.Project, model.NodeKindProject)
			if owner == nil && rule.Project != nil {
				byProjectName[*rule.Project] = append(byProjectName[*rule.Project], rule)
			}
		case model.RuleScopeSprint:
			owner = ownerOf(rule, rule.Sprint, model.NodeKindSprint)
		case model.RuleScopeTask:
			owner = ownerOf(rule, rule.Task, model.NodeKindTask)
		}
		if owner != nil {
			byOwner[owner] = append(byOwner[owner], rule)
		}
	}
	for _, n := range notes {
		switch n.Kind {
		case model.NodeKindProject, model.NodeKindKanban, model.NodeKindSprint, model.NodeKindTask, model.NodeKindApproval:
		default:
			continue
		}
		apply := func(rules []*ent.Note) {
			for _, rule := range rules {
				govern(n, rule)
			}
		}
		apply(global)
		apply(byOwner[n])
		if n.Project != nil {
			if project := ownerOf(n, n.Project, model.NodeKindProject); project != nil {
				apply(byOwner[project])
			} else {
				apply(byProjectName[*n.Project])
			}
		}
		if n.Kind == model.NodeKindTask || n.Kind == model.NodeKindApproval {
			apply(byOwner[ownerOf(n, n.Sprint, model.NodeKindSprint)])
		}
		if n.Kind == model.NodeKindApproval {
			if task := ownerOf(n, n.Task, model.NodeKindTask); task != nil {
				apply(byOwner[task])
				apply(byOwner[ownerOf(task, task.Sprint, model.NodeKindSprint)])
			}
		}
	}
}

// rebuildEdges runs after the caller clears the old edges in the same transaction.
func rebuildEdges(ctx context.Context, tx *ent.Tx, report *model.SyncReport) error {
	notes, err := tx.Note.Query().Order(note.ByRelPath()).Select(
		note.FieldID, note.FieldRelPath, note.FieldNoteID, note.FieldTitle, note.FieldKind,
		note.FieldProject, note.FieldKanban, note.FieldSprint, note.FieldTask, note.FieldRelated,
		note.FieldRuleScope, note.FieldRuleRefs,
		note.FieldDependsOn, note.FieldEvidenceRefs, note.FieldLinks,
	).All(ctx)
	if err != nil {
		return err
	}
	idx := newReferenceIndex(notes)
	type edgeKey struct {
		relation model.RelationKind
		from, to int
		label    string
		linkKind model.LinkKind
	}
	seen := make(map[edgeKey]bool)
	var writes []*ent.RelationEdgeCreate
	add := func(relation model.RelationKind, from, to *ent.Note, label string, linkKind model.LinkKind) {
		if from == nil || to == nil {
			return
		}
		k := edgeKey{relation: relation, from: from.ID, to: to.ID, label: label, linkKind: linkKind}
		if seen[k] {
			return
		}
		seen[k] = true
		edge := tx.RelationEdge.Create().SetRelation(relation).SetFromNoteID(from.ID).SetToNoteID(to.ID)
		if linkKind != "" {
			edge.SetLabel(label).SetLinkKind(linkKind)
		}
		writes = append(writes, edge)
	}

	unresolved := 0
	for _, n := range notes {
		resolve := func(raw string, expectedKind model.NodeKind) *ent.Note {
			target := idx.resolve(n, raw, expectedKind)
			if target == nil {
				unresolved++
			}
			return target
		}
		for _, link := range n.Links {
			add(model.RelationLinksTo, n, resolve(link.Target, ""), link.Display, link.Kind)
		}
		for _, ref := range n.Related {
			add(model.RelationLinksTo, n, resolve(ref, ""), ref, model.LinkKindRelated)
		}
		for _, ref := range n.RuleRefs {
			add(model.RelationGovernedBy, n, resolve(ref, model.NodeKindRule), "", "")
		}
		belongsTo := func(ref *string, kind model.NodeKind) *ent.Note {
			if ref == nil {
				return nil
			}
			parent := resolve(*ref, kind)
			add(model.RelationBelongsTo, n, parent, "", "")
			return parent
		}
		switch n.Kind {
		case model.NodeKindTask:
			belongsTo(n.Sprint, model.NodeKindSprint)
			for _, ref := range n.DependsOn {
				add(model.RelationDependsOn, n, resolve(ref, model.NodeKindTask), "", "")
			}
			fallthrough
		case model.NodeKindSprint:
			belongsTo(n.Kanban, model.NodeKindKanban)
			fallthrough
		case model.NodeKindKanban:
			belongsTo(n.Project, model.NodeKindProject)
		case model.NodeKindEvidence:
			add(model.RelationEvidencedBy, belongsTo(n.Task, model.NodeKindTask), n, "", "")
		case model.NodeKindHandoff:
			add(model.RelationHandedOffBy, belongsTo(n.Task, model.NodeKindTask), n, "", "")
		case model.NodeKindApproval:
			add(model.RelationReviewedBy, belongsTo(n.Task, model.NodeKindTask), n, "", "")
		}
		if n.Kind == model.NodeKindTask || n.Kind == model.NodeKindApproval {
			for _, ref := range n.EvidenceRefs {
				add(model.RelationEvidencedBy, n, resolve(ref, model.NodeKindEvidence), "", "")
			}
		}
	}
	addScopedRuleEdges(notes, idx, func(subject, rule *ent.Note) {
		add(model.RelationGovernedBy, subject, rule, "", "")
	})
	// Each edge binds up to five values. Keep bulk inserts below SQLite's variable limit.
	for batch := range slices.Chunk(writes, 150) {
		if err := tx.RelationEdge.CreateBulk(batch...).Exec(ctx); err != nil {
			return err
		}
	}
	report.EdgesWritten = len(writes)
	report.UnresolvedLinks = unresolved
	return nil
}

// scanAdjacent limits both the frontier parameters and the eager-loaded endpoints per query.
func scanAdjacent(ctx context.Context, tx *ent.Tx, frontier []int, visit func(*ent.RelationEdge) error) error {
	summaries := func(q *ent.NoteQuery) { q.Select(summaryFields...) }
	const pageSize = 400
	for ids := range slices.Chunk(frontier, pageSize) {
		adjacent := relationedge.Or(
			relationedge.HasFromNoteWith(note.IDIn(ids...)),
			relationedge.HasToNoteWith(note.IDIn(ids...)),
		)
		after := 0
		for {
			rows, err := tx.RelationEdge.Query().Where(adjacent, relationedge.IDGT(after)).
				Order(relationedge.ByID()).Limit(pageSize).
				WithFromNote(summaries).WithToNote(summaries).All(ctx)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if err := visit(row); err != nil {
					return err
				}
			}
			if len(rows) < pageSize {
				break
			}
			after = rows[len(rows)-1].ID
		}
	}
	return nil
}

// GraphNeighbors returns all edges encountered up to depth hops in either direction.
func (s *Store) GraphNeighbors(ctx context.Context, identifier string, depth int) (model.GraphResult, error) {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return model.GraphResult{}, err
	}
	defer tx.Rollback()
	root, err := lookupNote(ctx, tx.Client(), identifier)
	if err != nil {
		return model.GraphResult{}, err
	}
	if root == nil {
		return model.GraphResult{}, fmt.Errorf("note %q not found", identifier)
	}
	summary := noteSummary(root)
	graph := model.GraphResult{
		Root: summary, Depth: min(3, max(1, depth)),
		Nodes: []model.NoteSummary{summary}, Edges: []model.GraphEdgeView{},
	}
	distance := map[int]int{root.ID: 0}
	seenEdges := make(map[int]bool)
	frontier := []int{root.ID}
	for level := 0; level < graph.Depth && len(frontier) > 0; level++ {
		var next []int
		err := scanAdjacent(ctx, tx, frontier, func(edge *ent.RelationEdge) error {
			if seenEdges[edge.ID] {
				return nil
			}
			seenEdges[edge.ID] = true
			from, to := edge.Edges.FromNote, edge.Edges.ToNote
			if from == nil || to == nil {
				return fmt.Errorf("graph edge %d is missing an endpoint", edge.ID)
			}
			direction := "in"
			if d, known := distance[from.ID]; known && d == level {
				direction = "out"
			}
			graph.Edges = append(graph.Edges, model.GraphEdgeView{
				Relation: edge.Relation, Direction: direction, FromID: from.NoteID, ToID: to.NoteID,
				FromKey: from.RecordKey, ToKey: to.RecordKey, Label: edge.Label,
			})
			for _, n := range []*ent.Note{from, to} {
				if _, known := distance[n.ID]; !known {
					distance[n.ID] = level + 1
					next = append(next, n.ID)
					graph.Nodes = append(graph.Nodes, noteSummary(n))
				}
			}
			return nil
		})
		if err != nil {
			return model.GraphResult{}, err
		}
		frontier = next
	}
	if err := tx.Commit(); err != nil {
		return model.GraphResult{}, err
	}
	slices.SortFunc(graph.Nodes, func(a, b model.NoteSummary) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	slices.SortFunc(graph.Edges, func(a, b model.GraphEdgeView) int {
		if order := cmp.Or(cmp.Compare(a.Relation, b.Relation),
			strings.Compare(a.FromKey, b.FromKey), strings.Compare(a.ToKey, b.ToKey)); order != 0 {
			return order
		}
		if a.Label == nil && b.Label == nil {
			return 0
		}
		if a.Label == nil {
			return -1
		}
		if b.Label == nil {
			return 1
		}
		return strings.Compare(*a.Label, *b.Label)
	})
	return graph, nil
}

// Match quoted SQLite tokens and comments before punctuation. The driver
// accepts scripts, so a semicolon outside those tokens ends the only statement.
var readSQLTokens = regexp.MustCompile(`(?s)--[^\n]*|/\*.*?(?:\*/|\z)|'(?:[^']|'')*'|"(?:[^"]|"")*"|\x60(?:[^\x60]|\x60\x60)*\x60|\[[^\]]*\]|[a-zA-Z0-9_$\x{80}-\x{10ffff}]+|[^ \t\r\n\f]`)

func validateReadStatement(query string) (pragmaArgument bool, err error) {
	if strings.IndexByte(query, 0) >= 0 {
		return false, errors.New("SQL contains a NUL byte")
	}
	var tokens []string
	ended := false
	for _, token := range readSQLTokens.FindAllString(strings.TrimPrefix(query, "\uFEFF"), -1) {
		if strings.HasPrefix(token, "--") || strings.HasPrefix(token, "/*") {
			continue
		}
		if ended {
			return false, errors.New("expected a single read-only SQL statement")
		}
		if token == ";" {
			ended = true
			continue
		}
		tokens = append(tokens, token)
	}
	if len(tokens) > 0 && strings.EqualFold(tokens[0], "EXPLAIN") {
		tokens = tokens[1:]
		if len(tokens) >= 2 && strings.EqualFold(tokens[0], "QUERY") && strings.EqualFold(tokens[1], "PLAN") {
			tokens = tokens[2:]
		}
	}
	if len(tokens) == 0 {
		return false, errors.New("expected a read-only SQL statement")
	}
	switch strings.ToUpper(tokens[0]) {
	case "SELECT", "WITH":
	case "PRAGMA":
		// The authorizer represents both an empty string argument and a
		// missing argument as "". Preserve that distinction for setters.
		for _, token := range tokens[1:] {
			if token == "=" {
				return false, errors.New("PRAGMA assignments are not read-only")
			}
			if token == "(" {
				pragmaArgument = true
			}
		}
	default:
		return false, errors.New("expected SELECT, WITH, EXPLAIN or a read-only PRAGMA")
	}
	return pragmaArgument, nil
}

func readAuthorizer(ctx context.Context, conn *sql.Conn, pragmaArgument bool) (sqlite.AuthorizerFn, error) {
	// The authorizer sees only a function name, so every overload must be safe.
	const functions = `SELECT lower(name) FROM pragma_function_list
		GROUP BY lower(name) HAVING min(flags & ?) != 0`
	rows, err := conn.QueryContext(ctx, functions, sqlite3.SQLITE_INNOCUOUS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// SQLite's FTS and R-tree query helpers lack the innocuous flag even though
	// they only inspect the index. Other extensions must supply their own flag.
	allowed := map[string]bool{
		"bm25": true, "fts5_get_locale": true, "highlight": true, "match": true, "snippet": true,
		"rtreecheck": true, "rtreedepth": true, "rtreenode": true,
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		allowed[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return func(action sqlite.AuthorizerActionCode, name, arg, database, origin string) sqlite.AuthorizerReturnCode {
		switch action {
		case sqlite.AuthSelect, sqlite.AuthRead, sqlite.AuthRecursive:
			return sqlite.AuthorizerOK
		case sqlite.AuthPragma:
			if allowReadPragma(strings.ToLower(name), arg != "" || pragmaArgument) {
				return sqlite.AuthorizerOK
			}
		case sqlite.AuthFunction:
			if allowed[strings.ToLower(arg)] {
				return sqlite.AuthorizerOK
			}
		}
		return sqlite.AuthorizerDeny
	}, nil
}

func allowReadPragma(name string, hasArgument bool) bool {
	switch name {
	case "table_info", "table_xinfo", "table_list", "index_info", "index_xinfo", "index_list",
		"foreign_key_list", "foreign_key_check", "integrity_check", "quick_check":
		return true
	case "analysis_limit", "application_id", "auto_vacuum", "automatic_index", "busy_timeout",
		"cache_size", "cache_spill", "cell_size_check", "checkpoint_fullfsync", "collation_list",
		"compile_options", "count_changes", "data_store_directory", "data_version", "database_list",
		"default_cache_size", "defer_foreign_keys", "empty_result_callbacks", "encoding", "foreign_keys",
		"freelist_count", "full_column_names", "fullfsync", "function_list", "hard_heap_limit",
		"ignore_check_constraints", "journal_mode", "journal_size_limit", "legacy_alter_table",
		"locking_mode", "max_page_count", "mmap_size", "module_list", "page_count", "page_size",
		"pragma_list", "query_only", "read_uncommitted", "recursive_triggers", "reverse_unordered_selects",
		"schema_version", "secure_delete", "short_column_names", "soft_heap_limit", "synchronous",
		"temp_store", "temp_store_directory", "threads", "trusted_schema", "user_version",
		"wal_autocheckpoint", "writable_schema":
		return !hasArgument
	}
	return false
}

func setQueryAuthorizer(conn *sql.Conn, policy sqlite.AuthorizerFn) error {
	return conn.Raw(func(raw any) error {
		registerer, ok := raw.(sqlite.AuthorizerRegisterer)
		if !ok {
			return errors.New("SQLite driver does not support query authorization")
		}
		return registerer.RegisterAuthorizer(policy)
	})
}

// QueryReadOnly executes one read-only statement on a guarded physical connection.
func (s *Store) QueryReadOnly(ctx context.Context, query string) (result []map[string]any, err error) {
	pragmaArgument, err := validateReadStatement(query)
	if err != nil {
		return nil, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var previous int
	if err := conn.QueryRowContext(ctx, "PRAGMA query_only").Scan(&previous); err != nil {
		return nil, err
	}
	defer func() {
		authErr := setQueryAuthorizer(conn, nil)
		_, resetErr := conn.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf("PRAGMA query_only = %d", previous))
		if cleanupErr := errors.Join(authErr, resetErr); cleanupErr != nil {
			// A partially restored physical connection cannot rejoin the pool.
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			result = nil
			err = errors.Join(err, fmt.Errorf("restore SQLite connection: %w", cleanupErr))
		}
	}()
	if _, err := conn.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
		return nil, err
	}
	policy, err := readAuthorizer(ctx, conn, pragmaArgument)
	if err != nil {
		return nil, err
	}
	if err := setQueryAuthorizer(conn, policy); err != nil {
		return nil, err
	}
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values := make([]any, len(names))
	dest := make([]any, len(names))
	for i := range values {
		dest[i] = &values[i]
	}
	result = []map[string]any{}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(names))
		for i, name := range names {
			value := values[i]
			if data, ok := value.([]byte); ok {
				value = string(data)
			}
			row[name] = value
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
