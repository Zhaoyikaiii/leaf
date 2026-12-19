package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchemaViewsAndInspect(t *testing.T) {
	vault := t.TempDir()
	schema := `lint: {enforce: true}
guidelines: |
  所有项目和任务保持清晰层级。
properties:
  status:
    type: enum
    values: [draft, active, archived]
    default: active
  priority: {type: integer, min: 1, max: 5}
entities:
  - entity: moc
    description: 导航入口
    match: {filename_regex: '(?i)^readme\.md$'}
  - entity: project
    description: 项目总览
    required_keys: [status, belongs_to]
    match: {frontmatter: {key: kind, equals: project}}
  - entity: task
    description: 具体任务
    required_keys: [status, belongs_to]
    properties:
      status:
        type: enum
        values: [todo, in_progress, blocked, done]
        default: todo
  - entity: task
    match: {path: "projects/*.md"}
relations:
  - name: belongs_to
    description: 归属层级
    is_hierarchy: true
    tree_scope: membership
  - name: depends_on
    acyclic: true
  - name: supersedes
supersession_relation: supersedes
hierarchies:
  - name: folder_tree
    source: filesystem_path
  - name: moc_outline
    source: indented_list
    only_in_entities: [moc]
`
	views := `views:
  - name: 进行中的任务
    description: 当前正在推进的任务
    anchor: README.md
    direction: descendants
    entity: task
    where:
      status: in_progress
    ancestors: true
  - name: 高优任务
    entity: task
    where:
      priority: {gte: 4}
`
	writeTestFiles(t, vault, map[string]string{
		"schema.yaml": schema,
		ViewsFilename: views,
		"README.md":   "# 首页\n\n- [[projects/App.md]]\n",
		"projects/App.md": `---
kind: project
status: active
belongs_to: "[[/README.md]]"
---
# App
`,
		"projects/Task1.md": `---
kind: task
status: in_progress
priority: 5
belongs_to: "[[/projects/App.md]]"
---
# Task 1
`,
		"projects/Task2.md": `---
kind: task
status: todo
priority: 2
belongs_to: "[[/projects/App.md]]"
---
# Task 2
`,
		"notes/Scratch.md": "# Scratch\n",
	})

	store, err := Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Reconcile(context.Background(), vault, nil); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}

	// 视图通过工作区单独读取，不进入索引配置。
	ws, err := store.Workspace(context.Background(), vault)
	if err != nil {
		t.Fatalf("workspace failed: %v", err)
	}
	if strings.Contains(ws.Schema, "进行中的任务") || len(ws.Views) != 2 || ws.Views[0].Where["status"] != "in_progress" {
		t.Fatalf("views=%+v error=%s", ws.Views, ws.ViewsError)
	}
	prompt, err := SchemaPrompt(vault, "", nil)
	if err != nil || !strings.Contains(prompt, `entity=task | where={"status":"in_progress"}`) ||
		!strings.Contains(prompt, `"include_entities":["project"]`) {
		t.Fatalf("missing view filters or project lookup: %v\n%s", err, prompt)
	}

	// 同一视图可限定到项目。空项目不能退回全库，调用方也不能覆盖视图的条件。
	for _, tc := range []struct {
		name string
		req  QueryRequest
		want string
		fail bool
	}{
		{"固定范围和归属", QueryRequest{View: "进行中的任务"}, "projects/Task1.md", false},
		{"指定项目", QueryRequest{View: "高优任务", Scope: ScopeSpec{Anchors: []string{"projects/App.md"}, Direction: "descendants"}}, "projects/Task1.md", false},
		{"项目入口默认包含下级任务", QueryRequest{View: "高优任务", Scope: ScopeSpec{Anchors: []string{"projects/App.md"}}}, "projects/Task1.md", false},
		{"直接使用目录提示", QueryRequest{View: "高优任务", Scope: ScopeSpec{Folder: "projects/"}}, "projects/Task1.md", false},
		{"目录层级锚点", QueryRequest{View: "高优任务", Scope: ScopeSpec{TreeScope: "folder_tree", Anchors: []string{"projects/"}}}, "projects/Task1.md", false},
		{"其他目录", QueryRequest{View: "高优任务", Scope: ScopeSpec{Folder: "notes/"}}, "", false},
		{"拒绝绝对路径", QueryRequest{View: "高优任务", Scope: ScopeSpec{Folder: "/projects/"}}, "", true},
		{"拒绝根斜杠", QueryRequest{View: "高优任务", Scope: ScopeSpec{Folder: "/"}}, "", true},
		{"拒绝上级目录", QueryRequest{View: "高优任务", Scope: ScopeSpec{Folder: "../"}}, "", true},
		{"无匹配项目", QueryRequest{View: "高优任务", Scope: ScopeSpec{Anchors: []string{"notes/Scratch.md"}, Direction: "descendants"}}, "", false},
		{"错误名称", QueryRequest{View: "不存在"}, "", true},
		{"覆盖条件", QueryRequest{View: "进行中的任务", Where: map[string]any{"status": "todo"}}, "", true},
		{"覆盖范围", QueryRequest{View: "进行中的任务", Scope: ScopeSpec{Anchors: []string{"notes/Scratch.md"}}}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.Query(t.Context(), vault, tc.req, nil)
			if (err != nil) != tc.fail {
				t.Fatalf("query error = %v", err)
			}
			if tc.want == "" {
				if len(got.Items) != 0 {
					t.Fatalf("unexpected items: %+v", got.Items)
				}
				return
			}
			if got.Mode != "graph_only" || len(got.Items) != 1 || got.Items[0].Path != tc.want {
				t.Fatalf("query = %+v", got)
			}
			if tc.req.View == "进行中的任务" && len(got.Items[0].Ancestors) == 0 {
				t.Fatal("missing ancestors")
			}
		})
	}

	// Verify InspectSchema returns counts, entities, views, relations, guidelines.
	overview, err := store.InspectSchema(context.Background(), vault)
	if err != nil {
		t.Fatalf("inspect schema failed: %v", err)
	}
	if !overview.HasRootSchema || !overview.EnforceLint {
		t.Fatalf("expected root schema with lint enforce: %+v", overview)
	}
	if overview.TotalNotes != 5 || overview.FallbackNoteCount != 1 {
		t.Fatalf("unexpected note counts: total=%d fallback=%d counts=%v", overview.TotalNotes, overview.FallbackNoteCount, overview.EntityCounts)
	}
	if overview.EntityCounts["task"] != 2 || overview.EntityCounts["project"] != 1 || overview.EntityCounts["moc"] != 1 {
		t.Fatalf("unexpected entity counts: %v", overview.EntityCounts)
	}
	if overview.Entities[2].NoteCount != 2 || overview.Entities[3].NoteCount != 0 {
		t.Fatalf("同名规则重复统计: %+v", overview.Entities)
	}
	if len(overview.Views) != 2 || overview.Views[0].Name != "进行中的任务" {
		t.Fatalf("unexpected views: %+v", overview.Views)
	}
	if len(overview.Files) != 1 || overview.Files[0].Path != "schema.yaml" {
		t.Fatalf("unexpected files: %+v", overview.Files)
	}
	if len(overview.FolderEdges) == 0 {
		t.Fatalf("expected folder_edges to be populated: %+v", overview.FolderEdges)
	}

	// Verify ExplainNote for task (entity override of status).
	exp, err := store.ExplainNote(context.Background(), vault, "projects/Task1.md")
	if err != nil {
		t.Fatalf("explain task failed: %v", err)
	}
	if exp.Entity != "task" || exp.Fallback || exp.SourceFile != "schema.yaml" {
		t.Fatalf("unexpected task explanation: %+v", exp)
	}
	var statusProp *SchemaPropertyInfo
	for i := range exp.EffectiveProperties {
		if exp.EffectiveProperties[i].Name == "status" {
			statusProp = &exp.EffectiveProperties[i]
		}
	}
	if statusProp == nil || !strings.Contains(statusProp.Source, "task") || len(statusProp.Values) != 4 {
		t.Fatalf("expected entity-specific status enum on task, got: %+v", statusProp)
	}

	// Verify ExplainNote for fallback note.
	fallbackExp, err := store.ExplainNote(context.Background(), vault, "notes/Scratch.md")
	if err != nil {
		t.Fatalf("explain fallback failed: %v", err)
	}
	if fallbackExp.Entity != "note" || !fallbackExp.Fallback {
		t.Fatalf("expected fallback note explanation: %+v", fallbackExp)
	}

	// 迭代由任务的归属和状态决定。限制返回一条明细时，汇总仍覆盖所有匹配项。
	write(t, vault, ViewsFilename, views+`
  - {name: 迭代任务, entity: task, anchor: README.md, tree_scope: membership, ancestors: true}
  - {name: 进行中的迭代, entity: task, anchor: README.md, tree_scope: membership, ancestors: true, where: {status: in_progress}}
`)
	for _, tc := range []struct {
		name, view, folder string
		total, progress    int
	}{
		{"按上级汇总", "迭代任务", "", 2, 1},
		{"按状态筛选", "进行中的迭代", "projects", 1, 1},
		{"不同目录", "迭代任务", "notes", 0, 0},
		{"无指定树", "高优任务", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := QueryRequest{View: tc.view, Limit: 1, Scope: ScopeSpec{Folder: tc.folder}}
			result, err := store.Query(t.Context(), vault, req, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.total == 0 {
				if len(result.ParentGroups) != 0 {
					t.Fatal(result.ParentGroups)
				}
				return
			}
			group := result.ParentGroups["projects/App.md"]
			if len(result.ParentGroups) != 1 || group.Title != "App" || group.Count != tc.total ||
				group.StatusCounts["in_progress"] != tc.progress || group.StatusCounts["todo"] != tc.total-tc.progress ||
				len(result.Items) != 1 || result.Items[0].Status != "in_progress" {
				t.Fatalf("unexpected groups or items: %+v", result)
			}
		})
	}
	write(t, vault, "projects/Task1.md", "---\nkind: task\nstatus: done\nbelongs_to: \"[[/projects/App.md]]\"\n---\n# Task 1\n")
	syncNow(t, store, vault)
	result, err := store.Query(t.Context(), vault, QueryRequest{View: "进行中的迭代"}, nil)
	if err != nil || len(result.Items)+len(result.ParentGroups) != 0 {
		t.Fatalf("finished task still visible: %+v, %v", result, err)
	}
}

func TestSidebarViewPaths(t *testing.T) {
	s, root := fixture(t)
	write(t, root, ViewsFilename, `views:
  - {name: 全部, entity: note}
  - {name: 检索, q: needle}
  - {name: 未命中, q: absent}
  - {name: 引用, relation: links_to}
`)
	// 超过普通查询的 100 条上限和侧栏的 150 条分页大小。
	for i := range 153 {
		write(t, root, fmt.Sprintf("N%d.md", i), "# needle\n")
	}
	write(t, root, "Index.md", "# Index\n[[N0]]")
	syncNow(t, s, root)
	for _, tc := range []struct {
		name string
		want int
	}{{"全部", 154}, {"检索", 153}, {"未命中", 0}, {"引用", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			paths, err := s.ViewPaths(t.Context(), root, ViewRequest{Name: tc.name, ActiveNote: "Index.md"})
			if err != nil || len(paths) != tc.want || paths == nil {
				t.Fatalf("paths = %d, err = %v", len(paths), err)
			}
			if tc.name == "引用" && paths[0] != "N0.md" {
				t.Fatalf("unexpected target %v", paths)
			}
		})
	}
}

func TestEmptySharedViews(t *testing.T) {
	s, root := fixture(t)
	syncNow(t, s, root)
	// 未创建或清空视图文件时，前端都应收到空列表。
	for _, content := range []string{"", "views:", "views: []"} {
		write(t, root, ViewsFilename, content)
		w, err := s.Workspace(t.Context(), root)
		if err != nil || w.ViewsError != "" || w.Views == nil || len(w.Views) != 0 {
			t.Fatalf("%q: %+v %v", content, w, err)
		}
	}
}

func TestSchemaViewValidationRejectsInvalidFields(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "duplicate view name",
			yaml: "views:\n  - name: A\n  - name: A\n",
			want: "duplicate view name",
		},
		{
			name: "unknown direction",
			yaml: "views:\n  - name: A\n    direction: sideways\n",
			want: "unknown direction",
		},
		{
			name: "unknown entity",
			yaml: "views:\n  - name: A\n    entity: ghost\n",
			want: "unknown entity",
		},
		{
			name: "undeclared where property",
			yaml: "views:\n  - name: A\n    where:\n      mystery: 1\n",
			want: "undeclared property",
		},
		{"invalid operator for type", "views: [{name: A, where: {active: {gt: true}}}]", "not ordered"},
		{"invalid operand", "views: [{name: A, where: {active: typo}}]", "expected boolean"},
		{"bad syntax", "views: [", "yaml"},
		{"unknown field", "views: [{name: A, typo: true}]", "field typo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, root := fixture(t)
			write(t, root, "Idea.md", "# Idea")
			write(t, root, schemaFilename, "properties: {active: {type: boolean}}")
			syncNow(t, s, root)
			revision := s.GraphRevision()
			// 视图错误可以在工作区查看，已有索引和新笔记仍然可用。
			write(t, root, ViewsFilename, tc.yaml)
			result, err := s.Reconcile(t.Context(), root, []string{ViewsFilename})
			if err != nil || len(result.Paths) != 0 || result.GraphRevision != revision {
				t.Fatal(result, err)
			}
			w, err := s.Workspace(t.Context(), root)
			if err != nil || !strings.Contains(w.ViewsError, tc.want) || len(w.Views) != 0 {
				t.Fatal(w, err)
			}
			write(t, root, "Other.md", "# 新笔记")
			syncNow(t, s, root)
			write(t, root, ViewsFilename, "views: [{name: MyView, entity: note}]")
			w, err = s.Workspace(t.Context(), root)
			if err != nil || w.ViewsError != "" || len(w.Views) != 1 {
				t.Fatal(w, err)
			}
		})
	}
}

func TestInspectSchemaStructuredRulesAndRelations(t *testing.T) {
	vault := t.TempDir()
	schema := `properties:
  code:
    type: string
    unique: true
  status:
    type: enum
    values: [todo, in_progress, done]
    default: todo
    transitions:
      todo: [in_progress]
      in_progress: [done]
      done: []
constraints:
  - when: {status: done}
    require: [summary]
    message: 完成前需要填写摘要
entities:
  - entity: sprint
    description: 迭代总览
    match: {path: "sprints/*/README.md"}
  - entity: task
    description: 迭代任务
    match: {path: "sprints/**", frontmatter: {key: kind, equals: task}}
    required_keys: [status, belongs_to]
    required_headings: [背景, 方案]
    naming:
      filename: README.md
      parent_dir_regex: '^[0-9]{2}\.[a-z][a-zA-Z0-9]*$'
      unique_parent_prefix_regex: '^[0-9]{2}\.'
    layout:
      directories: "sprints/*/*"
      optional_files: [00.问题.md, 01.根因.md]
      allowed_directories: [evidence]
      allow_extra_files: false
    constraints:
      - when: {status: in_progress}
        forbid: [archived_at]
relations:
  - name: belongs_to
    from: task
    to: sprint
    is_hierarchy: true
  - name: depends_on
    from: task
    to: task
    acyclic: true
`
	writeTestFiles(t, vault, map[string]string{
		"schema.yaml":                    schema,
		"sprints/s01/README.md":          "# Sprint 01\n",
		"sprints/s01/01.alpha/README.md": "---\nkind: task\nstatus: in_progress\nbelongs_to: \"[[/sprints/s01/README.md]]\"\n---\n# Alpha\n\n## 背景\n\n## 方案\n",
		"sprints/s01/02.beta/README.md":  "---\nkind: task\nstatus: todo\nbelongs_to: \"[[/sprints/s01/README.md]]\"\ndepends_on: \"[[/sprints/s01/01.alpha/README.md]]\"\n---\n# Beta\n\n## 背景\n\n## 方案\n",
	})

	store, err := Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Reconcile(context.Background(), vault, nil); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	ov, err := store.InspectSchema(context.Background(), vault)
	if err != nil {
		t.Fatalf("inspect schema failed: %v", err)
	}

	var taskRule *SchemaEntityInfo
	for i := range ov.Entities {
		if ov.Entities[i].Entity == "task" {
			taskRule = &ov.Entities[i]
		}
	}
	if taskRule == nil {
		t.Fatalf("missing task rule in %+v", ov.Entities)
	}
	if taskRule.Naming == nil || taskRule.Naming.Filename != "README.md" || taskRule.Naming.ParentDirRegex == "" || taskRule.Naming.UniqueParentPrefixRegex == "" {
		t.Fatalf("unexpected naming info: %+v", taskRule.Naming)
	}
	if taskRule.MatchPath != "sprints/**" || ov.FolderCounts["sprints"] != 3 {
		t.Fatalf("unexpected match_path=%q folder_counts=%+v", taskRule.MatchPath, ov.FolderCounts)
	}
	if taskRule.Layout == nil || taskRule.Layout.Directories != "sprints/*/*" || len(taskRule.Layout.OptionalFiles) != 2 || len(taskRule.Layout.AllowedDirectories) != 1 || taskRule.Layout.AllowExtraFiles {
		t.Fatalf("unexpected layout info: %+v", taskRule.Layout)
	}
	if len(taskRule.Constraints) != 1 || taskRule.Constraints[0].When["status"] != "in_progress" {
		t.Fatalf("unexpected entity constraints: %+v", taskRule.Constraints)
	}
	if len(ov.Constraints) != 1 || ov.Constraints[0].Message != "完成前需要填写摘要" {
		t.Fatalf("unexpected global constraints: %+v", ov.Constraints)
	}
	var sawUnique, sawTransitions bool
	for _, p := range ov.Properties {
		if p.Name == "code" && p.Unique {
			sawUnique = true
		}
		if p.Name == "status" && len(p.Transitions["todo"]) == 1 && p.Transitions["todo"][0] == "in_progress" {
			sawTransitions = true
		}
	}
	if !sawUnique || !sawTransitions {
		t.Fatalf("expected unique and transitions in properties: %+v", ov.Properties)
	}
	if ov.RelationCounts["belongs_to"] != 2 || ov.RelationCounts["depends_on"] != 1 {
		t.Fatalf("unexpected relation counts: %+v", ov.RelationCounts)
	}
	if len(ov.ObservedEdges) < 2 {
		t.Fatalf("expected observed edges, got %+v", ov.ObservedEdges)
	}

	ex, err := store.ExplainNote(context.Background(), vault, "sprints/s01/01.alpha/README.md")
	if err != nil {
		t.Fatalf("explain note failed: %v", err)
	}
	if ex.Naming == nil || ex.Naming.Filename != "README.md" || ex.Layout == nil || len(ex.Constraints) != 1 {
		t.Fatalf("unexpected explain note structured rules: %+v", ex)
	}
}

func writeTestFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
