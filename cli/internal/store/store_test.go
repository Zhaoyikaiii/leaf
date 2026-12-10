package store_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"theforest/cli/internal/config"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
	"theforest/cli/internal/testutil"
)

type testVault struct {
	root  string
	cfg   model.VaultConfig
	count int
}

// Tests assert the contents of the shipped demo. Local notes and additional
// evidence in the working vault must not alter its counts or search results.
func copyVault(t *testing.T) testVault {
	t.Helper()
	repository := filepath.Join("..", "..", "..")
	cfg, err := config.Load(repository)
	if err != nil {
		t.Fatal(err)
	}
	const sprint = "projects/demo-app/sprints/sprint-01/"
	files := []string{
		"README.md", "inbox/quickstart.md", "kanban.md", "knowledge/graph-index-notes.md",
		"life/weekly-review.md", "rules/evidence-and-handoff.md", "projects/demo-app/project.md",
		sprint + "sprint.md", sprint + "task-01/spec.md", sprint + "task-01/approval.md",
		sprint + "task-01/evidence-01.md", sprint + "task-01/handoff-01.md", sprint + "task-02/spec.md",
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
	for _, rel := range files {
		copyFile(filepath.Join(repository, rel), filepath.Join(root, rel))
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

func (v testVault) writeNote(t *testing.T, id string, kind model.NodeKind, fields string) {
	t.Helper()
	content := fmt.Sprintf("---\nid: %s\nkind: %s\n%s\n---\n", id, kind, fields)
	writeFile(t, filepath.Join(v.root, id+".md"), content)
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

func neighbors(t *testing.T, s *store.Store, id string, depth int) model.GraphResult {
	t.Helper()
	g, err := s.GraphNeighbors(t.Context(), id, depth)
	if err != nil {
		t.Fatalf("GraphNeighbors(%q, %d): %v", id, depth, err)
	}
	return g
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
	if stats.ByKind[model.NodeKindTask] != 2 || stats.ByKind[model.NodeKindKanban] != 1 ||
		stats.ByKind[model.NodeKindRule] != 1 || stats.ByEdge[model.RelationDependsOn] != 1 ||
		stats.ByEdge[model.RelationGovernedBy] == 0 {
		t.Errorf("unexpected node or relation counts: %+v", stats)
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
	assertTaskEdges(t, neighbors(t, s, task.NoteID, 1))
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
	if task.Kind != model.NodeKindTask || len(task.Content) == 0 || task.Kanban == nil || *task.Kanban != "KANBAN-DEMO" {
		t.Fatalf("incomplete persisted task %s", task.NoteID)
	}
	rule := getNote(t, reopened, "RULE-EVIDENCE")
	if rule.Kind != model.NodeKindRule || rule.RuleScope == nil || *rule.RuleScope != model.RuleScopeGlobal {
		t.Errorf("persisted rule kind %q, scope %v", rule.Kind, rule.RuleScope)
	}
	approval := getNote(t, reopened, "APR-DEMO-01")
	if approval.Decision == nil || *approval.Decision != model.ApprovalPending {
		t.Errorf("persisted approval decision = %v", approval.Decision)
	}
	if rows := query(t, reopened, "SELECT note_id FROM note_fts WHERE note_fts MATCH 'SQLite' AND note_id='DEMO-01'"); len(rows) != 1 {
		t.Fatalf("persisted FTS search = %v", rows)
	}
	assertTaskEdges(t, neighbors(t, reopened, task.NoteID, 1))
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
			bad := filepath.Join(v.root, "zzz-write-error.md")
			writeFile(t, bad, "# Storage failure probe\n")
			testutil.RejectIndexPath(s.Ent(), "zzz-write-error.md")
			if _, err := s.SyncVault(t.Context(), v.root, v.cfg, full); err == nil {
				t.Fatal("sync succeeded despite the injected write failure")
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

func TestFallbackWarningsSurviveReopenAndClearOnRepair(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	path := config.ResolvedDBPath(v.root, v.cfg)
	s, err := store.OpenDisk(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	v.writeNote(t, "P", model.NodeKindProject, "")
	v.writeNote(t, "T", model.NodeKindTask, "project: P\n")
	bad := map[string]string{
		"bad/header.md": "---\nid: [unfinished\n---\n# Bad syntax\n\nSearchableprobe [[T]].\n",
		"bad/kind.md":   "---\nkind: bogus\n---\n# Bad kind\n\nSearchableprobe [[T]].\n",
	}
	for rel, raw := range bad {
		writeFile(t, filepath.Join(v.root, rel), raw)
	}
	check := func(report model.SyncReport) {
		t.Helper()
		if len(report.Warnings) != 2 || report.Warnings[0].RelPath != "bad/header.md" || !strings.Contains(report.Warnings[0].Error, "invalid YAML") ||
			report.Warnings[1].RelPath != "bad/kind.md" || !strings.Contains(report.Warnings[1].Error, `invalid node kind "bogus"`) {
			t.Fatalf("unexpected sync warnings: %+v", report.Warnings)
		}
	}
	check(v.sync(t, s, false))
	for rel, raw := range bad {
		n := getNote(t, s, rel)
		if n.Kind != model.NodeKindNote || n.Content != raw || n.ContentHash != parser.SHA256Hex([]byte(raw)) || n.Frontmatter == nil || len(n.Frontmatter) != 0 {
			t.Fatalf("fallback for %s: %+v", rel, n)
		}
	}
	hits, err := s.ListNotes(t.Context(), model.SearchFilter{Query: "Searchableprobe"}, v.cfg)
	if err != nil || len(hits) != 2 {
		t.Fatalf("FTS matches = %+v, err = %v", hits, err)
	}
	g := neighbors(t, s, "T", 1)
	for _, e := range []expectedEdge{
		{model.RelationBelongsTo, "T", "P", "out"},
		{model.RelationLinksTo, "bad/header", "T", "in"},
		{model.RelationLinksTo, "bad/kind", "T", "in"},
	} {
		assertEdge(t, g, e)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.OpenDisk(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	s = reopened
	again := v.sync(t, s, false)
	check(again)
	assertCounts(t, again, 0, 0, 0, 4)
	check(v.sync(t, s, true))
	writeFile(t, filepath.Join(v.root, "bad/header.md"), "---\nkind: task\nid: FIXED\nproject: P\n---\n# Repaired\n")
	writeFile(t, filepath.Join(v.root, "bad/kind.md"), "---\nkind: rule\nid: RULE\nscope: global\n---\n")
	fixed := v.sync(t, s, false)
	if len(fixed.Warnings) != 0 || fixed.Updated != 2 || getNote(t, s, "FIXED").Kind != model.NodeKindTask || getNote(t, s, "RULE").Kind != model.NodeKindRule {
		t.Fatalf("after repair: %+v", fixed)
	}
}

func TestListNotes(t *testing.T) {
	v := copyVault(t)
	s := openMemory(t)
	const literalFields = "---\ntags: [search-fixture]\n---\n"
	writeFile(t, filepath.Join(v.root, "chinese.md"), "# 图谱索引\n")
	writeFile(t, filepath.Join(v.root, "literals.md"), literalFields+"# Search\n\n100% k_x green \"cedar\" leaves.")
	writeFile(t, filepath.Join(v.root, "plain.md"), literalFields+"# Other\n\n100 kax green cedar leaves.")
	v.sync(t, s, false)
	for _, tc := range []struct {
		name  string
		f     model.SearchFilter
		want  string // Required note IDs, separated by spaces.
		exact bool
	}{
		{"Chinese", model.SearchFilter{Query: "图谱"}, "chinese", false},
		{"Chinese trigram", model.SearchFilter{Query: "图谱索引"}, "chinese", false},
		{"one rune", model.SearchFilter{Query: "图"}, "chinese", false},
		{"two ASCII runes", model.SearchFilter{Query: "AI"}, "README", false},
		{"English", model.SearchFilter{Query: "SQLite"}, "DEMO-01 graph-index-notes", false},
		{"quoted text", model.SearchFilter{Tag: "search-fixture", Query: `"cedar"`}, "literals", true},
		{"literal percent", model.SearchFilter{Tag: "search-fixture", Query: "%"}, "literals", true},
		{"literal underscore", model.SearchFilter{Tag: "search-fixture", Query: "_"}, "literals", true},
		{"kind", model.SearchFilter{Kind: model.NodeKindTask}, "DEMO-01 DEMO-02", true},
		{"rules", model.SearchFilter{Kind: model.NodeKindRule}, "RULE-EVIDENCE", true},
		{"boards", model.SearchFilter{Kind: model.NodeKindKanban}, "KANBAN-DEMO", true},
		{"project", model.SearchFilter{Project: "demo-app"}, "KANBAN-DEMO SPRINT-01 DEMO-01 DEMO-02", true},
		{"kanban", model.SearchFilter{Kanban: "KANBAN-DEMO"}, "SPRINT-01 DEMO-01 DEMO-02", true},
		{"sprint", model.SearchFilter{Sprint: "SPRINT-01"}, "DEMO-01 DEMO-02", true},
		{"task", model.SearchFilter{Task: "DEMO-01"}, "EV-DEMO-01-01 HO-DEMO-01-01 APR-DEMO-01", true},
		{"status", model.SearchFilter{Status: "todo"}, "DEMO-02", true},
		{"tag", model.SearchFilter{Tag: "mcp"}, "DEMO-01", true},
		{"tag prefix", model.SearchFilter{Tag: "indexin"}, "", true},
		{"combined", model.SearchFilter{Query: "SQLite", Kind: model.NodeKindTask, Project: "demo-app", Kanban: "KANBAN-DEMO", Sprint: "SPRINT-01", Status: "pending_approval", Tag: "indexing"}, "DEMO-01", true},
		{"conflicting filters", model.SearchFilter{Kind: model.NodeKindEvidence, Status: "todo"}, "", true},
		{"limit", model.SearchFilter{Kind: model.NodeKindTask, Limit: 1}, "DEMO-01", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ListNotes(t.Context(), tc.f, v.cfg)
			if err != nil {
				t.Fatal(err)
			}
			var ids, paths []string
			for _, n := range got {
				ids, paths = append(ids, n.NoteID), append(paths, n.RelPath)
				if tc.f.Kanban != "" && (n.Kanban == nil || *n.Kanban != tc.f.Kanban) {
					t.Errorf("summary %s has kanban %v", n.NoteID, n.Kanban)
				}
				if n.NoteID == "RULE-EVIDENCE" && (n.RuleScope == nil || *n.RuleScope != model.RuleScopeGlobal) {
					t.Errorf("rule summary has scope %v", n.RuleScope)
				}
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
			writeFile(t, filepath.Join(v.root, fmt.Sprintf("batch/%02d.md", i)), "---\ntags: [batch]\n---\n")
		}
		v.sync(t, s, false)
		for _, tc := range []struct{ limit, count int }{{0, 20}, {-1, 20}, {10000, 21}} {
			notes, err := s.ListNotes(t.Context(), model.SearchFilter{Tag: "batch", Limit: tc.limit}, v.cfg)
			if err != nil || len(notes) != tc.count {
				t.Errorf("limit %d returned %d rows, %v; want %d", tc.limit, len(notes), err, tc.count)
			}
		}
	})
}

type expectedEdge struct {
	relation            model.RelationKind
	from, to, direction string
}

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
		{model.RelationBelongsTo, "DEMO-01", "SPRINT-01", "out"},
		{model.RelationBelongsTo, "DEMO-01", "KANBAN-DEMO", "out"},
		{model.RelationBelongsTo, "DEMO-01", "demo-app", "out"},
		{model.RelationBelongsTo, "EV-DEMO-01-01", "DEMO-01", "in"},
		{model.RelationBelongsTo, "HO-DEMO-01-01", "DEMO-01", "in"},
		{model.RelationBelongsTo, "APR-DEMO-01", "DEMO-01", "in"},
		{model.RelationGovernedBy, "DEMO-01", "RULE-EVIDENCE", "out"},
		{model.RelationEvidencedBy, "DEMO-01", "EV-DEMO-01-01", "out"},
		{model.RelationHandedOffBy, "DEMO-01", "HO-DEMO-01-01", "out"},
		{model.RelationReviewedBy, "DEMO-01", "APR-DEMO-01", "out"},
		{model.RelationLinksTo, "DEMO-01", "graph-index-notes", "out"},
		{model.RelationDependsOn, "DEMO-02", "DEMO-01", "in"},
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
			g := neighbors(t, s, "DEMO-01", depth)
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
			for _, id := range []string{"DEMO-01", "SPRINT-01", "KANBAN-DEMO", "demo-app", "RULE-EVIDENCE", "EV-DEMO-01-01", "HO-DEMO-01-01", "APR-DEMO-01", "graph-index-notes", "DEMO-02"} {
				if !slices.Contains(ids, id) {
					t.Errorf("nodes missing %s", id)
				}
			}
			assertTaskEdges(t, g)
			if slices.Contains(ids, "two-hop") != (depth == 2) {
				t.Errorf("unexpected two-hop reachability at depth %d", depth)
			}
			if depth == 2 {
				assertEdge(t, g, expectedEdge{model.RelationLinksTo, "two-hop", "graph-index-notes", "in"})
			}
		})
	}
	approval := neighbors(t, s, "APR-DEMO-01", 1)
	assertEdge(t, approval, expectedEdge{model.RelationEvidencedBy, "APR-DEMO-01", "EV-DEMO-01-01", "out"})
}

func TestHierarchyNeighbors(t *testing.T) {
	v := copyVault(t)
	s := openMemory(t)
	v.sync(t, s, false)
	for _, root := range []string{"DEMO-01", "SPRINT-01", "KANBAN-DEMO", "demo-app"} {
		t.Run(root, func(t *testing.T) {
			g := neighbors(t, s, root, 1)
			assertEdge(t, g, expectedEdge{model.RelationGovernedBy, root, "RULE-EVIDENCE", "out"})
			for _, pair := range [][2]string{
				{"DEMO-01", "SPRINT-01"}, {"SPRINT-01", "KANBAN-DEMO"}, {"KANBAN-DEMO", "demo-app"},
				{"DEMO-01", "KANBAN-DEMO"}, {"DEMO-01", "demo-app"}, {"SPRINT-01", "demo-app"},
			} {
				switch root {
				case pair[0]:
					assertEdge(t, g, expectedEdge{model.RelationBelongsTo, pair[0], pair[1], "out"})
				case pair[1]:
					assertEdge(t, g, expectedEdge{model.RelationBelongsTo, pair[0], pair[1], "in"})
				}
			}
		})
	}
}

func TestRuleBindings(t *testing.T) {
	v := copyVault(t)
	s := openMemory(t)
	for _, n := range []struct {
		id     string
		kind   model.NodeKind
		fields string
	}{
		{"R-P", model.NodeKindRule, fmt.Sprintf("scope: %s\nproject: demo-app", model.RuleScopeProject)},
		{"R-MISSING-P", model.NodeKindRule, fmt.Sprintf("scope: %s\nproject: missing-project", model.RuleScopeProject)},
		{"R-S", model.NodeKindRule, fmt.Sprintf("scope: %s\nsprint: SPRINT-01", model.RuleScopeSprint)},
		{"R-T", model.NodeKindRule, fmt.Sprintf("scope: %s\ntask: DEMO-01", model.RuleScopeTask)},
		{"R-EXPLICIT", model.NodeKindRule, ""},
		{"A-DIRECT", model.NodeKindApproval, "project: demo-app\nsprint: SPRINT-01\nrules: [R-P]"},
		{"EXPLICIT-NOTE", model.NodeKindNote, "rules: [R-T, R-EXPLICIT, R-EXPLICIT]"},
		{"OTHER", model.NodeKindProject, ""},
		{"OTHER-TASK", model.NodeKindTask, "project: OTHER"},
		{"ORPHAN-TASK", model.NodeKindTask, "project: missing-project"},
	} {
		v.writeNote(t, n.id, n.kind, n.fields)
	}
	v.sync(t, s, false)
	for _, tc := range []struct{ id, sources string }{
		{"RULE-EVIDENCE", "demo-app KANBAN-DEMO SPRINT-01 DEMO-01 DEMO-02 APR-DEMO-01 A-DIRECT OTHER OTHER-TASK ORPHAN-TASK"},
		{"R-P", "demo-app KANBAN-DEMO SPRINT-01 DEMO-01 DEMO-02 A-DIRECT"},
		{"R-MISSING-P", "ORPHAN-TASK"},
		{"R-S", "SPRINT-01 DEMO-01 DEMO-02 APR-DEMO-01 A-DIRECT"},
		{"R-T", "DEMO-01 APR-DEMO-01 EXPLICIT-NOTE"},
		{"R-EXPLICIT", "EXPLICIT-NOTE"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			var sources []string
			for _, e := range neighbors(t, s, tc.id, 1).Edges {
				if e.Relation != model.RelationGovernedBy {
					continue
				}
				if e.ToID != tc.id || e.Direction != "in" {
					t.Errorf("unexpected rule edge %+v", e)
				}
				sources = append(sources, e.FromID)
			}
			want := strings.Fields(tc.sources)
			slices.Sort(want)
			slices.Sort(sources)
			if !slices.Equal(sources, want) {
				t.Errorf("governed nodes = %v, want %v", sources, want)
			}
		})
	}
}

func TestIncrementalMetadataUpdateAndClear(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	s := openMemory(t)
	v.writeNote(t, "B", model.NodeKindKanban, "")
	update := func(taskFields, ruleFields, approvalFields string) {
		t.Helper()
		v.writeNote(t, "T", model.NodeKindTask, taskFields)
		v.writeNote(t, "R", model.NodeKindRule, ruleFields)
		v.writeNote(t, "A", model.NodeKindApproval, approvalFields)
		v.sync(t, s, false)
	}
	update("", "", "")
	update("kanban: B\nrules: [R]", fmt.Sprintf("scope: %s\ntask: T", model.RuleScopeTask), fmt.Sprintf("decision: %s", model.ApprovalApproved))
	task := getNote(t, s, "T")
	rule := getNote(t, s, "R")
	approval := getNote(t, s, "A")
	if task.Kanban == nil || *task.Kanban != "B" || !slices.Equal(task.RuleRefs, []string{"R"}) ||
		rule.RuleScope == nil || *rule.RuleScope != model.RuleScopeTask ||
		approval.Decision == nil || *approval.Decision != model.ApprovalApproved {
		t.Fatalf("updated kanban=%v rules=%v scope=%v decision=%v", task.Kanban, task.RuleRefs, rule.RuleScope, approval.Decision)
	}
	g := neighbors(t, s, "T", 1)
	assertEdge(t, g, expectedEdge{model.RelationBelongsTo, "T", "B", "out"})
	assertEdge(t, g, expectedEdge{model.RelationGovernedBy, "T", "R", "out"})
	update("", "", "")
	task = getNote(t, s, "T")
	rule = getNote(t, s, "R")
	approval = getNote(t, s, "A")
	if task.Kanban != nil || len(task.RuleRefs) != 0 || rule.RuleScope != nil || approval.Decision != nil {
		t.Errorf("cleared kanban=%v rules=%v scope=%v decision=%v", task.Kanban, task.RuleRefs, rule.RuleScope, approval.Decision)
	}
	if edges := neighbors(t, s, "T", 1).Edges; len(edges) != 0 {
		t.Errorf("stale edges after metadata was cleared: %v", edges)
	}
}

func TestIndexedTimestamps(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	v.cfg.Schema.Frontmatter.CreatedAtKey = "created"
	v.cfg.Schema.Frontmatter.UpdatedAtKey = "modified"
	s := openMemory(t)
	v.writeNote(t, "T", model.NodeKindTask, "created: 2026-01-02T07:00:00+08:00\nmodified: '2026-01-02T00:00:00.123456789Z'")
	v.sync(t, s, false)
	hits, err := s.ListNotes(t.Context(), model.SearchFilter{Kind: model.NodeKindTask}, v.cfg)
	if err != nil || len(hits) != 1 {
		t.Fatalf("search: %v, %v", hits, err)
	}
	for _, n := range []model.NoteSummary{hits[0], getNote(t, s, "T").NoteSummary} {
		if n.CreatedAt == nil || n.CreatedAt.Format(time.RFC3339Nano) != "2026-01-01T23:00:00Z" ||
			n.UpdatedAt == nil || n.UpdatedAt.Format(time.RFC3339Nano) != "2026-01-02T00:00:00.123456789Z" {
			t.Fatalf("indexed times = %v, %v", n.CreatedAt, n.UpdatedAt)
		}
	}
	v.writeNote(t, "T", model.NodeKindTask, "")
	v.sync(t, s, false)
	if n := getNote(t, s, "T"); n.CreatedAt != nil || n.UpdatedAt != nil {
		t.Fatal("removed frontmatter timestamps persisted in SQLite")
	}
	v.writeNote(t, "T", model.NodeKindTask, "modified: someday")
	r := v.sync(t, s, false)
	if len(r.Warnings) != 1 || r.Warnings[0].RelPath != "T.md" || getNote(t, s, "T.md").Kind != model.NodeKindNote {
		t.Fatalf("invalid timestamp did not trigger fallback: %+v", r)
	}
}

func TestReadyQueue(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	s := openMemory(t)
	const scope = "project: P\nsprint: S\nkanban: K\ntags: [jobs]\ntitle: ReadyMarker\n"
	v.writeNote(t, "DONE", model.NodeKindTask, "status: done")
	v.writeNote(t, "ALIAS", model.NodeKindTask, "status: ComPleTed")
	v.writeNote(t, "NOTE", model.NodeKindNote, "status: done")
	v.writeNote(t, "DUP", model.NodeKindTask, "status: done")
	writeFile(t, filepath.Join(v.root, "duplicate.md"), "---\nkind: task\nid: DUP\nstatus: done\n---\n")
	v.writeNote(t, "ACTIVE", model.NodeKindTask, "status: in_progress")
	v.writeNote(t, "REVIEW", model.NodeKindTask, "status: pending_approval")
	v.writeNote(t, "BAD-LIST", model.NodeKindTask, "status: todo\ndepends_on: [DONE, 123]")
	v.writeNote(t, "BAD-REF", model.NodeKindTask, "status: todo\ndepends_on: [[MISSING]]")
	v.writeNote(t, "Z-free", model.NodeKindTask, scope+"status: TODO")
	v.writeNote(t, "Z-resolved", model.NodeKindTask, scope+"status: BackLog\ndepends_on: [' DONE ', DONE, ALIAS, '[[ALIAS]]', './ALIAS.md']")
	v.writeNote(t, "Z-other", model.NodeKindTask, "status: todo\nproject: Q\nsprint: Other")
	for i, dep := range []string{"ACTIVE", "REVIEW", "Z-free", "missing", "NOTE", "DUP"} {
		v.writeNote(t, fmt.Sprintf("B-%d", i), model.NodeKindTask, scope+"status: todo\ndepends_on: [DONE, "+dep+"]")
	}
	for i := range 145 {
		v.writeNote(t, fmt.Sprintf("A-%02d", i), model.NodeKindTask, scope+"status: todo\ndepends_on: [missing]")
	}
	v.sync(t, s, false)
	check := func(f model.SearchFilter, want ...string) {
		t.Helper()
		f.ReadyOnly = true
		rows, err := s.ListNotes(t.Context(), f, v.cfg)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.NoteID)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("ready filter %+v returned %v, want %v", f, ids, want)
		}
	}
	check(model.SearchFilter{}, "Z-free", "Z-other", "Z-resolved")
	check(model.SearchFilter{Kind: model.NodeKindTask, Project: "P", Kanban: "K", Sprint: "S", Query: "ReadyMarker", Tag: "jobs", Limit: 1}, "Z-free")
	check(model.SearchFilter{Status: "TODO", Project: "P"}, "Z-free")
	check(model.SearchFilter{Status: "In_Progress"})
	check(model.SearchFilter{Kind: model.NodeKindNote})
	for _, f := range []model.SearchFilter{{Project: "other"}, {Sprint: "other"}, {Kanban: "other"}, {Query: "absent"}, {Tag: "other"}} {
		check(f)
	}

	// Removing the todo lane makes the configured default lane authoritative.
	v.cfg.Kanban.Lanes = []model.KanbanLaneConfig{
		{Name: "Delivery", Status: "released", Aliases: []string{"completed"}, Done: true},
		{Name: "Intake", Status: "queued", Aliases: []string{"BackLog"}},
		{Name: "Archive", Status: "done", Done: true},
	}
	v.cfg.Kanban.DefaultLane = "intake"
	v.writeNote(t, "Z-free", model.NodeKindTask, scope+"status: queued")
	v.sync(t, s, false)
	check(model.SearchFilter{}, "Z-free", "Z-resolved")
}

func TestLinkKinds(t *testing.T) {
	v := testVault{root: t.TempDir(), cfg: config.Default()}
	s := openMemory(t)
	v.writeNote(t, "Target", model.NodeKindNote, "")
	const links = "[[Target|Target]] [Target](Target.md)"
	writeFile(t, filepath.Join(v.root, "source.md"), "---\nrelated: [Target, Target]\n---\n"+links+"\n\n"+links)
	v.sync(t, s, false)
	edges, err := s.Ent().RelationEdge.Query().WithFromNote().WithToNote().All(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[model.LinkKind]int{}
	for _, edge := range edges {
		if edge.Relation != model.RelationLinksTo || edge.Edges.FromNote.NoteID != "source" || edge.Edges.ToNote.NoteID != "Target" ||
			edge.Label == nil || *edge.Label != "Target" || edge.LinkKind == nil {
			t.Fatalf("unexpected link edge %v", edge)
		}
		got[*edge.LinkKind]++
	}
	want := map[model.LinkKind]int{model.LinkKindRelated: 1, model.LinkKindMarkdown: 1, model.LinkKindWikilink: 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("link counts by kind = %v, want %v", got, want)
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
	g := neighbors(t, s, "references", 1)
	want := map[string]string{
		"path": "selected-path", "exact id": "resolve/a", "folded id": "selected-path",
		"extensionless": "resolve/a.md", "stem": "resolve/a", "title": "selected-path", "exact case": "Twin",
	}
	if len(g.Edges) != len(want) {
		t.Errorf("expected %d links, got %d", len(want), len(g.Edges))
	}
	got := map[string]string{}
	for _, e := range g.Edges {
		if e.Label == nil || e.Direction != "out" || e.Relation != model.RelationLinksTo {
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
