package index

import (
	"context"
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
    match: {frontmatter: {key: kind, equals: task}}
relations:
  - name: belongs_to
    description: 归属层级
    is_hierarchy: true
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
views:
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

	// Verify Workspace merged YAML includes views.
	ws, err := store.Workspace(context.Background(), vault)
	if err != nil {
		t.Fatalf("workspace failed: %v", err)
	}
	if !strings.Contains(ws.Schema, "进行中的任务") || !strings.Contains(ws.Schema, "in_progress") {
		t.Fatalf("merged schema missing views:\n%s", ws.Schema)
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
	if len(overview.Views) != 2 || overview.Views[0].Name != "进行中的任务" {
		t.Fatalf("unexpected views: %+v", overview.Views)
	}
	if len(overview.Files) != 1 || overview.Files[0].Path != "schema.yaml" {
		t.Fatalf("unexpected files: %+v", overview.Files)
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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileSchema([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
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
