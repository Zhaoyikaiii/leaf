package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"theforest/cli/internal/config"
	"theforest/cli/internal/embedding"
	"theforest/cli/internal/model"
	"theforest/cli/internal/store"
	"theforest/cli/internal/testutil"
)

func TestChunkBackfillIncrementalAndRebuild(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	v.cfg.Embedding.ModelDir = t.TempDir()
	s, err := store.OpenVault(t.Context(), v.root, v.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	first := filepath.Join(v.root, "a.md")
	second := filepath.Join(v.root, "b.md")
	writeFile(t, first, "# Doc\n\n## One\nfirst\n### Two\nsecond\n")
	writeFile(t, second, "# Extra\nbody\n")
	v.sync(t, s, false)
	if rows := query(t, s, "SELECT * FROM note_chunks"); len(rows) != 0 {
		t.Fatal(rows)
	}
	checkWrite := true
	fake := &testutil.StubEmbedder{ID: "v1", Vector: func(string) []float32 {
		if checkWrite {
			checkWrite = false
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := s.Ent().BoardBaseline.Create().SetID("test").SetContentHash("h").SetContent("").Exec(ctx); err != nil {
				t.Fatalf("SQLite writer blocked by inference: %v", err)
			}
		}
		return []float32{3, 4}
	}}
	if err := s.SetEmbedder(fake); err != nil {
		t.Fatal(err)
	}
	r := v.sync(t, s, false)
	if r.Unchanged != 2 || r.ChunksEmbedded != 3 || len(fake.Texts) != 3 {
		t.Fatalf("backfill = %+v, %v", r, fake.Texts)
	}
	rows := query(t, s, "SELECT chunk_index, heading, dim, hex(vector) AS data FROM note_chunks ORDER BY record_key, chunk_index")
	for _, row := range rows {
		if row["dim"] != int64(2) || row["data"] != "9A99193FCDCC4C3F" {
			t.Fatalf("encoding %v", row)
		}
	}
	for _, full := range []bool{false, true} {
		fake.Texts = nil
		if r := v.sync(t, s, full); r.ChunksEmbedded != 0 || len(fake.Texts) != 0 {
			t.Fatalf("re-embedded unchanged chunks: %+v %v", r, fake.Texts)
		}
	}
	writeFile(t, first, "# Doc\n\n## One\nfirst\n### Two\nchanged\n")
	if r := v.sync(t, s, false); r.ChunksEmbedded != 1 || len(fake.Texts) != 1 || !strings.Contains(fake.Texts[0], "changed") {
		t.Fatalf("edit = %+v %v", r, fake.Texts)
	}
	v.cfg.Embedding.Enabled = false
	writeFile(t, first, "# Doc\n\n## One\nfirst\n")
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	if r := v.sync(t, s, false); r.Deleted != 1 || r.ChunksEmbedded != 0 {
		t.Fatal(r)
	}
	if rows := query(t, s, "SELECT heading FROM note_chunks"); len(rows) != 1 || rows[0]["heading"] != "One" {
		t.Fatalf("shrink/cascade = %v", rows)
	}
	v.cfg.Embedding.Enabled = true
	next := &testutil.StubEmbedder{ID: "v2", Vector: fake.Vector}
	if err := s.SetEmbedder(next); err != nil || !fake.Closed {
		t.Fatalf("model replacement = %v", err)
	}
	if r := v.sync(t, s, false); r.ChunksEmbedded != 1 || len(next.Texts) != 1 {
		t.Fatal(r)
	}
	if rows := query(t, s, "SELECT model_id FROM note_chunks"); len(rows) != 1 || rows[0]["model_id"] != "v2" {
		t.Fatal(rows)
	}
	next.Err = embedding.ErrModelUnavailable
	writeFile(t, first, "## Different\nnew\n")
	if r := v.sync(t, s, false); r.Updated != 1 || r.ChunksEmbedded != 0 {
		t.Fatal(r)
	}
	if rows := query(t, s, "SELECT * FROM note_chunks"); len(rows) != 0 {
		t.Fatalf("obsolete vector survived: %v", rows)
	}
	next.Err = nil
	if r := v.sync(t, s, false); r.Unchanged != 1 || r.ChunksEmbedded != 1 {
		t.Fatal(r)
	}
}

func TestPartialEmbeddingRetry(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	s := openMemory(t)
	var body strings.Builder
	for i := range 18 {
		fmt.Fprintf(&body, "## Section%d\ntext\n", i)
	}
	writeFile(t, filepath.Join(v.root, "doc.md"), body.String())
	fake := &testutil.StubEmbedder{ID: "partial", Vector: func(text string) []float32 {
		if strings.Contains(text, "Section17") {
			return nil
		}
		return []float32{1}
	}}
	s.SetEmbedder(fake)
	r, err := s.SyncVault(t.Context(), v.root, v.cfg, false)
	if err == nil || r.ChunksEmbedded != 16 || len(query(t, s, "SELECT id FROM note_chunks")) != 16 {
		t.Fatalf("failed batch = %+v, %v", r, err)
	}
	if rows := query(t, s, `SELECT rowid FROM note_fts WHERE note_fts MATCH 'Section17'`); len(rows) != 1 {
		t.Fatal(rows)
	}
	fake.Texts = nil
	fake.Vector = func(string) []float32 { return []float32{1} }
	if r := v.sync(t, s, false); r.Unchanged != 1 || r.ChunksEmbedded != 2 || len(fake.Texts) != 2 {
		t.Fatalf("partial retry = %+v %v", r, fake.Texts)
	}
}

func TestChunkBackfillForLegacyIndexAndMixedModels(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	dbPath := filepath.Join(t.TempDir(), "index.db")
	path := filepath.Join(v.root, "doc.md")
	writeFile(t, path, "## First\none\n## Second\ntwo\n")
	open := func() (*store.Store, *testutil.StubEmbedder) {
		t.Helper()
		s, err := store.OpenDisk(t.Context(), dbPath)
		if err != nil {
			t.Fatal(err)
		}
		fake := &testutil.StubEmbedder{ID: "current", Vector: func(string) []float32 { return []float32{1} }}
		if err := s.SetEmbedder(fake); err != nil {
			t.Fatal(err)
		}
		return s, fake
	}
	s, _ := open()
	v.sync(t, s, false)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// A previous version indexed both sections but persisted only the first vector.
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.ExecContext(t.Context(), "DROP TABLE note_chunk_plans; DELETE FROM note_chunks WHERE chunk_index = 1"); err != nil {
		t.Fatal(err)
	}
	s, fake := open()
	t.Cleanup(func() { s.Close() })
	checkBackfill := func() {
		t.Helper()
		fake.Texts = nil
		r := v.sync(t, s, false)
		if r.Unchanged != 1 || r.ChunksEmbedded != 1 || len(fake.Texts) != 1 || !strings.Contains(fake.Texts[0], "Second") {
			t.Fatalf("expected only the second section to be backfilled: %+v, texts=%v", r, fake.Texts)
		}
	}
	checkBackfill()

	// Even when the number of rows matches the plan, a batch from a different
	// model cannot certify that this document's embedding finished.
	if _, err := db.ExecContext(t.Context(), "UPDATE note_chunks SET model_id = 'previous' WHERE chunk_index = 1"); err != nil {
		t.Fatal(err)
	}
	checkBackfill()
}

func TestHybridSearchRRFAndFallback(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	s := openMemory(t)
	fake := &testutil.StubEmbedder{ID: "rrf", Vector: func(text string) []float32 {
		switch {
		case text == "needle" || text == "芽" || text == "bloom" || strings.Contains(text, "bright"):
			return []float32{10, 0}
		case strings.Contains(text, "dual"):
			return []float32{3, 4}
		case strings.Contains(text, "zero"):
			return []float32{0, 0}
		default:
			return []float32{-1, 0}
		}
	}}
	s.SetEmbedder(fake)
	for path, body := range map[string]string{
		"a-weak": "needle " + strings.Repeat("long filler ", 100),
		"b-sem":  "## Adverse\ncold\n### Positive\nbright",
		"m-dual": "dual needle", "z-strong": strings.Repeat("needle ", 8), "zero": "zero",
	} {
		writeFile(t, filepath.Join(v.root, path+".md"), "---\ntags: [rank]\n---\n"+body)
	}
	v.sync(t, s, false)
	search := func(term string, limit int, want ...string) {
		t.Helper()
		hits, err := s.ListNotes(t.Context(), model.SearchFilter{Query: term, Kind: model.NodeKindNote, Tag: "rank", Limit: limit}, v.cfg)
		var ids []string
		for _, h := range hits {
			ids = append(ids, h.NoteID)
		}
		if err != nil || !slices.Equal(ids, want) {
			t.Fatalf("%q: got %v, %v; want %v", term, ids, err, want)
		}
	}
	search("needle", 0, "m-dual", "b-sem", "z-strong", "a-weak")
	search("needle", 2, "m-dual", "b-sem")
	search("bloom", 0, "b-sem", "m-dual")
	search("芽", 0, "b-sem", "m-dual")
	fake.Err = embedding.ErrModelUnavailable
	search("needle", 0, "a-weak", "m-dual", "z-strong")
	search("bloom", 0)
	fake.Err = errors.New("unexpected inference failure")
	_, err := s.ListNotes(t.Context(), model.SearchFilter{Query: "needle"}, v.cfg)
	if !errors.Is(err, fake.Err) {
		t.Fatalf("lost inference error: %v", err)
	}
	fake.Err = nil
	v.cfg.Embedding.Enabled = false
	search("needle", 0, "a-weak", "m-dual", "z-strong")
	v.cfg.Embedding.Enabled = true
	fake.ID = "another-model"
	fake.Err = errors.New("must not infer without matching vectors")
	search("needle", 0, "a-weak", "m-dual", "z-strong")
}

func TestHybridMetadataAndReadyFilters(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	s := openMemory(t)
	s.SetEmbedder(&testutil.StubEmbedder{ID: "filters", Vector: func(string) []float32 { return []float32{1} }})
	base := "kind: task\nproject: P\nkanban: B\nsprint: S\ntask: T\ntags: [tag]\nstatus: todo\n"
	write := func(id, fields, body string) {
		writeFile(t, filepath.Join(v.root, id+".md"), "---\nid: "+id+"\n"+fields+"---\n"+body)
	}
	write("winner", base+"depends_on: [done]\n", "flowers")
	write("missing", base+"depends_on: [absent]\n", "keyword")
	write("malformed", base+"depends_on: [17]\n", "keyword")
	write("done", "kind: task\nstatus: done\n", "keyword")
	for _, field := range []string{"kind: task", "project: P", "kanban: B", "sprint: S", "task: T", "tags: [tag]", "status: todo"} {
		wrong := "else"
		if field == "kind: task" {
			wrong = "note"
		}
		key, _, _ := strings.Cut(field, ":")
		write(key, strings.Replace(base, field, key+": "+wrong, 1), "keyword")
	}
	v.sync(t, s, false)
	filter := model.SearchFilter{Query: "keyword", Kind: model.NodeKindTask, Project: "P", Kanban: "B", Sprint: "S", Task: "T", Tag: "tag", Status: "todo", ReadyOnly: true, Limit: 1}
	hits, err := s.ListNotes(t.Context(), filter, v.cfg)
	if err != nil || len(hits) != 1 || hits[0].NoteID != "winner" {
		t.Fatalf("filtered semantic-only result %v, %v", hits, err)
	}
	filter.Kind = model.NodeKindNote
	if hits, err := s.ListNotes(t.Context(), filter, v.cfg); err != nil || len(hits) != 0 {
		t.Fatalf("ready non-task: %v, %v", hits, err)
	}
}
