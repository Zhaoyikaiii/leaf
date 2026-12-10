package store_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"theforest/cli/internal/config"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
)

type testVault struct {
	root  string
	cfg   model.VaultConfig
	count int
}

// 仅复制真实模板的配置与可索引 Markdown，所有编辑都落在临时目录。
func copyVault(t *testing.T) testVault {
	t.Helper()
	repository := filepath.Join("..", "..", "..")
	cfg, err := config.Load(repository)
	if err != nil {
		t.Fatal(err)
	}
	files, err := parser.DiscoverMarkdownFiles(repository, cfg.Index.IgnoreDirs)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	copyFile := func(src, dst string) {
		t.Helper()
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, dst, string(data))
	}
	copyFile(config.ConfigPath(repository), config.ConfigPath(root))
	for _, file := range files {
		copyFile(file.AbsPath, filepath.Join(root, file.RelPath))
	}
	return testVault{root, cfg, len(files)}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func openMemory(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.OpenMemory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func (v testVault) sync(t *testing.T, s *store.Store, full bool) model.SyncReport {
	t.Helper()
	r, err := s.SyncVault(t.Context(), v.root, v.cfg, full)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func getNote(t *testing.T, s *store.Store, id string) *model.NoteDetail {
	t.Helper()
	n, err := s.GetNote(t.Context(), id)
	if err != nil || n == nil {
		t.Fatalf("GetNote(%q) returned (%v, %v)", id, n, err)
	}
	return n
}

func wantMissing(t *testing.T, s *store.Store, identifier string) {
	t.Helper()
	if n, err := s.GetNote(t.Context(), identifier); n != nil || err != nil {
		t.Fatalf("GetNote(%q) = (%v, %v), want (nil, nil)", identifier, n, err)
	}
}

func query(t *testing.T, s *store.Store, sql string) []map[string]any {
	t.Helper()
	rows, err := s.QueryReadOnly(t.Context(), sql)
	if err != nil {
		t.Fatalf("QueryReadOnly(%q): %v", sql, err)
	}
	return rows
}

func assertCounts(t *testing.T, report model.SyncReport, added, updated, deleted, unchanged int) {
	t.Helper()
	if report.Added != added || report.Updated != updated || report.Deleted != deleted ||
		report.Unchanged != unchanged || report.TotalNotes != added+updated+unchanged {
		t.Fatalf("sync report %+v; want added=%d updated=%d deleted=%d unchanged=%d total=%d",
			report, added, updated, deleted, unchanged, added+updated+unchanged)
	}
}

func TestIncrementalSyncAndMove(t *testing.T) {
	v := copyVault(t)
	s := openMemory(t)
	first := v.sync(t, s, false)
	assertCounts(t, first, v.count, 0, 0, 0)
	stats, err := s.Stats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalNotes != v.count || stats.TotalEdges == 0 || first.EdgesWritten != stats.TotalEdges {
		t.Fatalf("initial report %+v, stats %+v", first, stats)
	}
	if stats.ByKind["task"] != 2 || stats.ByEdge["depends_on"] != 1 {
		t.Errorf("unexpected task/dependency breakdown: %+v", stats)
	}
	if n, err := s.Ent().Note.Query().Count(t.Context()); err != nil || n != v.count {
		t.Fatalf("Ent note count = %d, %v; want %d", n, err, v.count)
	}
	again := v.sync(t, s, false)
	assertCounts(t, again, 0, 0, 0, v.count)
	if again.EdgesWritten != 0 {
		t.Fatalf("unchanged sync rewrote %d edges", again.EdgesWritten)
	}

	task := getNote(t, s, "DEMO-01")
	if len(task.Headings) == 0 || task.Frontmatter["id"] != task.NoteID || task.Assignee == nil || *task.Assignee != "codex" {
		t.Errorf("incomplete task metadata: headings=%v frontmatter=%v assignee=%v", task.Headings, task.Frontmatter, task.Assignee)
	}
	for _, id := range []string{task.RelPath, task.RecordKey, strings.TrimSuffix(task.RelPath, ".md"), strings.ReplaceAll(task.RelPath, "/", "\\")} {
		if n := getNote(t, s, id); n.NoteID != task.NoteID {
			t.Fatalf("lookup %q returned %s", id, n.NoteID)
		}
	}
	taskPath := filepath.Join(v.root, task.RelPath)
	content := task.Content + "\nEditedForIndexTest\n"
	writeFile(t, taskPath, content)
	assertCounts(t, v.sync(t, s, false), 0, 1, 0, v.count-1)
	if n := getNote(t, s, task.NoteID); n.Content != content || n.ContentHash != parser.SHA256Hex([]byte(content)) {
		t.Fatal("edit did not replace the stored content and hash")
	}
	if rows := query(t, s, "SELECT note_id FROM note_fts WHERE note_fts MATCH 'EditedForIndexTest'"); len(rows) != 1 || rows[0]["note_id"] != task.NoteID {
		t.Fatalf("FTS after task edit = %v", rows)
	}

	drop := getNote(t, s, "inbox-quickstart")
	if err := os.Remove(filepath.Join(v.root, drop.RelPath)); err != nil {
		t.Fatal(err)
	}
	assertCounts(t, v.sync(t, s, false), 0, 0, 1, v.count-1)
	wantMissing(t, s, drop.NoteID)
	if rows := query(t, s, "SELECT note_id FROM note_fts WHERE note_id = 'inbox-quickstart'"); len(rows) != 0 {
		t.Fatalf("deleted FTS row remains: %v", rows)
	}

	// 文件移动后，由稳定 ID 定义的关系必须保留。相对 Markdown 链接则随新位置解析。
	const moved = "custom/deep/moved.md"
	newPath := filepath.Join(v.root, moved)
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(taskPath, newPath); err != nil {
		t.Fatal(err)
	}
	assertCounts(t, v.sync(t, s, false), 1, 0, 1, v.count-2)
	n := getNote(t, s, task.NoteID)
	if n.RelPath != moved || n.Kind != task.Kind || n.RecordKey != parser.RecordKey(moved) {
		t.Fatalf("moved task has path %q, kind %q, record key %q", n.RelPath, n.Kind, n.RecordKey)
	}
	wantMissing(t, s, task.RelPath)
	if rows := query(t, s, "SELECT record_key FROM note_fts WHERE note_fts MATCH 'EditedForIndexTest'"); len(rows) != 1 || rows[0]["record_key"] != n.RecordKey {
		t.Fatalf("FTS keys after move = %v, want %s", rows, n.RecordKey)
	}
	g, err := s.GraphNeighbors(t.Context(), task.NoteID, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertTaskEdges(t, g)
	rebuilt := v.sync(t, s, true)
	assertCounts(t, rebuilt, v.count-1, 0, 0, 0)
	if !rebuilt.FullRebuild || rebuilt.EdgesWritten == 0 {
		t.Errorf("incomplete full rebuild: %+v", rebuilt)
	}
}

func TestDiskPersistenceAndMemoryIsolation(t *testing.T) {
	v := copyVault(t)
	path := config.ResolvedDBPath(v.root, v.cfg)
	s, err := store.OpenDisk(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	// 真实关闭并重新打开数据库，不再同步 Vault。
	var before model.IndexStats
	t.Run("populate disk", func(t *testing.T) {
		defer func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		}()
		v.sync(t, s, false)
		before, err = s.Stats(t.Context())
		if err != nil {
			t.Fatal(err)
		}
	})
	reopened, err := store.OpenDisk(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	task := getNote(t, reopened, "DEMO-01")
	after, err := reopened.Stats(t.Context())
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("Stats after reopen = (%+v, %v), want %+v", after, err, before)
	}
	if task.Kind != "task" || len(task.Content) == 0 {
		t.Fatalf("incomplete persisted task %s", task.NoteID)
	}
	if rows := query(t, reopened, "SELECT note_id FROM note_fts WHERE note_fts MATCH 'SQLite' AND note_id='DEMO-01'"); len(rows) != 1 {
		t.Fatalf("persisted FTS search = %v", rows)
	}
	g, err := reopened.GraphNeighbors(t.Context(), task.NoteID, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertTaskEdges(t, g)
	populated, empty := openMemory(t), openMemory(t)
	for _, tc := range []struct {
		s      *store.Store
		pragma string
		value  any
	}{
		{reopened, "journal_mode", "wal"},
		{reopened, "busy_timeout", int64(5000)},
		{populated, "busy_timeout", int64(5000)},
		{reopened, "foreign_keys", int64(1)},
		{populated, "foreign_keys", int64(1)},
		{reopened, "query_only", int64(1)},
		{populated, "query_only", int64(1)},
	} {
		rows := query(t, tc.s, "PRAGMA "+tc.pragma)
		column := tc.pragma
		if column == "busy_timeout" {
			column = "timeout"
		}
		if len(rows) != 1 || rows[0][column] != tc.value {
			t.Errorf("PRAGMA %s = %v, want %v", tc.pragma, rows, tc.value)
		}
	}
	v.sync(t, populated, false)
	wantMissing(t, empty, task.NoteID)
}

func TestSyncRollback(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("full=%t", full), func(t *testing.T) {
			v := copyVault(t)
			s := openMemory(t)
			v.sync(t, s, false)
			// 两次读取相同的有序投影，能发现行数不变但内容、检索结果或边端点改变。
			projections := []string{
				"SELECT * FROM notes ORDER BY record_key",
				"SELECT * FROM note_fts ORDER BY record_key",
				"SELECT record_key FROM note_fts WHERE note_fts MATCH 'SQLite' ORDER BY record_key",
				"SELECT * FROM relation_edges ORDER BY id",
			}
			before := make([][]map[string]any, len(projections))
			for i, sql := range projections {
				before[i] = query(t, s, sql)
			}
			task := getNote(t, s, "DEMO-01")
			writeFile(t, filepath.Join(v.root, task.RelPath), task.Content+"\nRollbackProbe [[life-weekly-review]]\n")
			writeFile(t, filepath.Join(v.root, "000-valid.md"), "# RollbackProbe\n\n[[DEMO-01]]")
			bad := filepath.Join(v.root, "zzz-invalid.md")
			writeFile(t, bad, "---\nid: [missing closing bracket\n---\n")
			if _, err := s.SyncVault(t.Context(), v.root, v.cfg, full); err == nil {
				t.Fatal("sync accepted invalid YAML")
			}
			for i, sql := range projections {
				if got := query(t, s, sql); !reflect.DeepEqual(got, before[i]) {
					t.Errorf("failed sync changed %q", sql)
				}
			}
			if rows := query(t, s, "SELECT note_id FROM note_fts WHERE note_fts MATCH 'RollbackProbe'"); len(rows) != 0 {
				t.Errorf("failed sync exposed new FTS matches %v", rows)
			}
			if err := os.Remove(bad); err != nil {
				t.Fatal(err)
			}
			assertCounts(t, v.sync(t, s, false), 1, 1, 0, v.count-1)
		})
	}
}

func TestListNotes(t *testing.T) {
	v := copyVault(t)
	s := openMemory(t)
	writeFile(t, filepath.Join(v.root, "literals.md"), "---\nkind: literal\n---\n# Search\n\n100% k_x green \"cedar\" leaves.")
	writeFile(t, filepath.Join(v.root, "plain.md"), "---\nkind: literal\n---\n# Other\n\n100 kax green cedar leaves.")
	v.sync(t, s, false)
	for _, tc := range []struct {
		name  string
		f     model.SearchFilter
		want  string // 必须出现的示例 ID，多项以空格分隔。
		exact bool
	}{
		{"Chinese", model.SearchFilter{Query: "图谱"}, "graph-index-notes", false},
		{"Chinese trigram", model.SearchFilter{Query: "图谱索引"}, "graph-index-notes", false},
		{"one rune", model.SearchFilter{Query: "图"}, "graph-index-notes", false},
		{"two ASCII runes", model.SearchFilter{Query: "AI"}, "README", false},
		{"English", model.SearchFilter{Query: "SQLite"}, "DEMO-01 graph-index-notes", false},
		{"quoted text", model.SearchFilter{Kind: "literal", Query: `"cedar"`}, "literals", true},
		{"literal percent", model.SearchFilter{Kind: "literal", Query: "%"}, "literals", true},
		{"literal underscore", model.SearchFilter{Kind: "literal", Query: "_"}, "literals", true},
		{"kind", model.SearchFilter{Kind: "task"}, "DEMO-01 DEMO-02", true},
		{"project", model.SearchFilter{Project: "demo-app"}, "SPRINT-01 DEMO-01 DEMO-02", true},
		{"sprint", model.SearchFilter{Sprint: "SPRINT-01"}, "DEMO-01 DEMO-02", true},
		{"task", model.SearchFilter{Task: "DEMO-01"}, "EV-DEMO-01-01 HO-DEMO-01-01 APR-DEMO-01", true},
		{"status", model.SearchFilter{Status: "todo"}, "DEMO-02", true},
		{"tag", model.SearchFilter{Tag: "mcp"}, "DEMO-01", true},
		{"tag prefix", model.SearchFilter{Tag: "indexin"}, "", true},
		{"combined", model.SearchFilter{Query: "SQLite", Kind: "task", Project: "demo-app", Sprint: "SPRINT-01", Status: "pending_approval", Tag: "indexing"}, "DEMO-01", true},
		{"conflicting filters", model.SearchFilter{Kind: "evidence", Status: "todo"}, "", true},
		{"limit", model.SearchFilter{Kind: "task", Limit: 1}, "DEMO-01", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ListNotes(t.Context(), tc.f)
			if err != nil {
				t.Fatal(err)
			}
			var ids, paths []string
			for _, n := range got {
				ids, paths = append(ids, n.NoteID), append(paths, n.RelPath)
			}
			if !slices.IsSorted(paths) {
				t.Errorf("paths out of order: %v", paths)
			}
			want := strings.Fields(tc.want)
			if tc.exact && len(ids) != len(want) {
				t.Errorf("IDs = %v, want %v", ids, want)
			}
			for _, id := range want {
				if !slices.Contains(ids, id) {
					t.Errorf("IDs %v missing %s", ids, id)
				}
			}
		})
	}
	t.Run("default limit", func(t *testing.T) {
		for i := range 21 {
			writeFile(t, filepath.Join(v.root, fmt.Sprintf("batch/%02d.md", i)), "---\nkind: batch\n---\n")
		}
		v.sync(t, s, false)
		for _, tc := range []struct{ limit, count int }{{0, 20}, {-1, 20}, {10000, 21}} {
			notes, err := s.ListNotes(t.Context(), model.SearchFilter{Kind: "batch", Limit: tc.limit})
			if err != nil || len(notes) != tc.count {
				t.Errorf("limit %d returned %d rows, %v; want %d", tc.limit, len(notes), err, tc.count)
			}
		}
	})
}

type expectedEdge struct{ relation, from, to, direction string }

func assertEdge(t *testing.T, g model.GraphResult, want expectedEdge) {
	t.Helper()
	for _, e := range g.Edges {
		if e.Relation == want.relation && e.FromID == want.from && e.ToID == want.to && e.Direction == want.direction {
			return
		}
	}
	t.Errorf("missing %s: %s -> %s (%s)", want.relation, want.from, want.to, want.direction)
}

func assertTaskEdges(t *testing.T, g model.GraphResult) {
	t.Helper()
	for _, want := range []expectedEdge{
		{"belongs_to", "DEMO-01", "SPRINT-01", "out"},
		{"belongs_to", "DEMO-01", "demo-app", "out"},
		{"evidenced_by", "DEMO-01", "EV-DEMO-01-01", "out"},
		{"handed_off_by", "DEMO-01", "HO-DEMO-01-01", "out"},
		{"reviewed_by", "DEMO-01", "APR-DEMO-01", "out"},
		{"links_to", "DEMO-01", "graph-index-notes", "out"},
		{"depends_on", "DEMO-02", "DEMO-01", "in"},
	} {
		assertEdge(t, g, want)
	}
}

func TestGraphNeighbors(t *testing.T) {
	v := copyVault(t)
	s := openMemory(t)
	// 增加一个只连到知识笔记的节点，使一跳与两跳的可达节点集合有确定差异。
	writeFile(t, filepath.Join(v.root, "two-hop.md"), "# Second hop\n\n[[graph-index-notes]]")
	v.sync(t, s, false)
	for _, depth := range []int{1, 2} {
		t.Run(fmt.Sprintf("depth=%d", depth), func(t *testing.T) {
			g, err := s.GraphNeighbors(t.Context(), "DEMO-01", depth)
			if err != nil {
				t.Fatal(err)
			}
			if g.Root.NoteID != "DEMO-01" || g.Depth != depth {
				t.Fatalf("got root %s depth %d", g.Root.NoteID, g.Depth)
			}
			var ids, paths []string
			for _, n := range g.Nodes {
				ids, paths = append(ids, n.NoteID), append(paths, n.RelPath)
			}
			if !slices.IsSorted(paths) || len(slices.Compact(slices.Clone(paths))) != len(paths) {
				t.Errorf("expected sorted, unique node paths; got %v", paths)
			}
			for _, id := range []string{"DEMO-01", "SPRINT-01", "demo-app", "EV-DEMO-01-01", "HO-DEMO-01-01", "APR-DEMO-01", "graph-index-notes", "DEMO-02"} {
				if !slices.Contains(ids, id) {
					t.Errorf("nodes missing %s", id)
				}
			}
			assertTaskEdges(t, g)
			if slices.Contains(ids, "two-hop") != (depth == 2) {
				t.Errorf("unexpected two-hop reachability at depth %d", depth)
			}
			if depth == 2 {
				assertEdge(t, g, expectedEdge{"links_to", "two-hop", "graph-index-notes", "in"})
			}
		})
	}
}

func TestLinkResolution(t *testing.T) {
	v := copyVault(t)
	s := openMemory(t)
	for _, n := range []struct{ path, id, title string }{
		{"resolve/a.md", "selected-path", "Chosen title"},
		{"resolve/b.md", "resolve/a.md", "Path as ID"},
		{"resolve/id-override.md", "resolve/a", "Stem as ID"},
		{"resolve/first/shared.md", "Twin", "Matching titles"},
		{"resolve/second/shared.md", "TWIN", "Matching titles"},
	} {
		content := fmt.Sprintf("---\nid: %s\ntitle: %s\n---\n", n.id, n.title)
		writeFile(t, filepath.Join(v.root, n.path), content)
	}
	baseline := v.sync(t, s, false)
	// 别名让每个输入引用与结果边一一对应，也能检查重复链接是否去重。
	const links = `[[resolve/./a.md|path]]
[[resolve/a|exact id]]
[[SELECTED-PATH|folded id]]
[[resolve/b|extensionless]]
[[id-override|stem]]
[[id-override|stem]]
[[CHOSEN TITLE|title]]
[[Twin|exact case]]
[[twin|ambiguous ID]]
[[shared|ambiguous stem]]
[[matching titles|ambiguous title]]`
	writeFile(t, filepath.Join(v.root, "references.md"), "# References\n\n"+links)
	r := v.sync(t, s, false)
	if r.UnresolvedLinks != baseline.UnresolvedLinks+3 {
		t.Errorf("expected three additional unresolved links, got %d", r.UnresolvedLinks-baseline.UnresolvedLinks)
	}
	g, err := s.GraphNeighbors(t.Context(), "references", 1)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"path": "selected-path", "exact id": "resolve/a", "folded id": "selected-path",
		"extensionless": "resolve/a.md", "stem": "resolve/a", "title": "selected-path", "exact case": "Twin",
	}
	if len(g.Edges) != len(want) {
		t.Errorf("expected %d links, got %d", len(want), len(g.Edges))
	}
	got := map[string]string{}
	for _, e := range g.Edges {
		if e.Label == nil || e.Direction != "out" || e.Relation != "links_to" {
			t.Fatalf("unexpected link edge %+v", e)
		}
		got[*e.Label] = e.ToID
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("resolved links = %v, want %v", got, want)
	}
}

func TestQueryReadOnly(t *testing.T) {
	v := copyVault(t)
	s := openMemory(t)
	v.sync(t, s, false)
	for _, tc := range []struct{ sql, want string }{
		{"SELECT note_id AS value FROM notes WHERE note_id='DEMO-01'", "DEMO-01"},
		{"SELECT json_extract(frontmatter_json, '$.id') AS value FROM notes WHERE note_id='DEMO-01'", "DEMO-01"},
		{`SELECT value FROM json_each('["first"]')`, "first"},
		{"/* one statement */ SELECT 'left;right' AS value; -- end", "left;right"},
		{"WITH demo AS (SELECT note_id FROM notes WHERE note_id='DEMO-01') SELECT note_id AS value FROM demo", "DEMO-01"},
		{"SELECT CAST('plain text' AS BLOB) AS value", "plain text"},
	} {
		rows := query(t, s, tc.sql)
		if len(rows) != 1 || rows[0]["value"] != tc.want {
			t.Errorf("%s = %v, want %q", tc.sql, rows, tc.want)
		}
	}
	for _, sql := range []string{"PRAGMA table_info(notes)", "EXPLAIN SELECT note_id FROM notes"} {
		if len(query(t, s, sql)) == 0 {
			t.Errorf("%s returned no rows", sql)
		}
	}
	for _, sql := range []string{
		"DELETE FROM notes",
		"INSERT INTO notes(note_id) SELECT 'unused' WHERE 0",
		"DROP TABLE notes",
		"WITH unused AS (SELECT 1) DELETE FROM notes WHERE 0",
		"PRAGMA query_only('')",
		"SELECT 1; SELECT 2",
		"SELECT 1; DELETE FROM notes",
	} {
		if _, err := s.QueryReadOnly(t.Context(), sql); err == nil {
			t.Errorf("accepted %q", sql)
		}
	}
	// 拒绝写操作后，同一 Store 的常规同步仍应可以写入。
	writeFile(t, filepath.Join(v.root, "after-query.md"), "# After query")
	assertCounts(t, v.sync(t, s, false), 1, 0, 0, v.count)
}
