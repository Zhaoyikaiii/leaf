package leaf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"leaf.local/app/internal/index"
	"leaf.local/app/internal/mcptools"
)

func TestMCPStdioChild(t *testing.T) {
	if os.Getenv("LEAF_TEST_MCP_CHILD") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			if err := Run(os.Args[i+1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	os.Exit(2)
}

func TestMCPStdioTools(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) { testMCPStdioTools(t, version) })
	}
}

func testMCPStdioTools(t *testing.T, version string) {
	root, data := t.TempDir(), t.TempDir()
	writeLibraryFile(t, root, "schema.yaml", `lint: {enforce: true}
guidelines: Prefer links to the current experiment.
properties:
  priority: {type: integer, min: 1, max: 5}
  status: {type: enum, values: [draft, active]}
entities:
  - entity: research
    description: A research note
    match: {frontmatter: {key: entity, equals: research}}
    required_keys: [owner]
    protected_blocks:
      boundary: Keep the task scoped.
relations:
  - name: within
    is_hierarchy: true
    from: research
    to: note
  - name: next_step
    acyclic: true
`)
	writeLibraryFile(t, root, "a.md", "# Ocean\n\n[[B]]\nWhales swim in the ocean.")
	writeLibraryFile(t, root, "b.md", "# B")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMCPStdioChild$", "--", "mcp", "-root", root, "-data", data, "-model", filepath.Join(data, "absent"))
	cmd.Env = append(os.Environ(), "LEAF_TEST_MCP_CHILD=1")
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "leaf-tests", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if init := session.InitializeResult(); init == nil || !strings.Contains(init.Instructions, "Prefer links to the current experiment.") ||
		!strings.Contains(init.Instructions, "within (research -> note)") || !strings.Contains(init.Instructions, "describe_schema") {
		t.Fatalf("missing MCP initialization contract: %+v", init)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if known, readOnly := mcptools.Classify(tool.Name); !known || tool.Annotations == nil || tool.Annotations.ReadOnlyHint != readOnly {
			t.Fatalf("ACP classification differs from server annotations: %+v", tool)
		}
	}
	slices.Sort(names)
	wantNames := mcptools.Names()
	slices.Sort(wantNames)
	if !slices.Equal(names, wantNames) {
		t.Fatal(names)
	}
	call := func(name string, args any, wantError bool, out any) {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError != wantError {
			details, _ := json.Marshal(res.Content)
			t.Fatalf("%s: isError=%v: %s", name, res.IsError, details)
		}
		if out == nil {
			return
		}
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: %s: %v", name, raw, err)
		}
	}
	var schema schemaResult
	call("describe_schema", schemaInput{Entity: "research", Relations: []string{"within"}}, false, &schema)
	if !strings.Contains(schema.Prompt, "A research note") || !strings.Contains(schema.Prompt, "within (research -> note)") ||
		!strings.Contains(schema.Prompt, "Prefer links to the current experiment.") ||
		!strings.Contains(schema.Prompt, "within: '[[/Example-note.md]]'") || strings.Contains(schema.Prompt, "next_step") {
		t.Fatal(schema)
	}
	call("describe_schema", schemaInput{Entity: "unknown"}, true, nil)
	// 同一 MCP 会话内修改共享视图，按名称查询应立即使用新配置。
	if err := os.Mkdir(filepath.Join(root, ".leaf"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ config, path string }{
		{"views: [{name: 速查, q: whales}]", "a.md"},
		{"views: [{name: 速查, anchor: a.md, relation: links_to}]", "b.md"},
		{"views: [{name: 速查, entity: unknown}]", ""},
		{"views: []", ""},
	} {
		writeLibraryFile(t, root, index.ViewsFilename, tc.config)
		if tc.path != "" {
			call("describe_schema", schemaInput{}, false, &schema)
			if !strings.Contains(schema.Prompt, "速查") {
				t.Fatal("shared view missing from describe_schema")
			}
		}
		var got index.QueryResult
		call("query_vault", map[string]any{"view": "速查"}, tc.path == "", &got)
		if tc.path != "" && (len(got.Items) != 1 || got.Items[0].Path != tc.path) {
			t.Fatalf("view %q: %+v", tc.config, got)
		}
	}
	// 客户端将 text 用作关键词检索时，响应仍返回标准模式名称。
	for _, mode := range []string{"keyword", "text"} {
		var result index.QueryResult
		call("query_vault", map[string]any{"q": "whales", "mode": mode, "include_entities": []string{"note"}}, false, &result)
		if result.Mode != "keyword" || len(result.Items) != 1 || result.Items[0].Path != "a.md" {
			t.Fatal(mode, result)
		}
	}
	var packed index.PackedContext
	call("pack_context", map[string]any{"query": map[string]any{"q": "whales", "mode": "keyword"}, "max_chars": 500}, false, &packed)
	if packed.Characters > 500 || !strings.Contains(packed.Context, "Whales") || !strings.Contains(packed.Context, "a.md → b.md") {
		t.Fatal(packed)
	}
	var graph index.Graph
	call("inspect_graph", map[string]any{"center": "a.md", "hops": 1}, false, &graph)
	if len(graph.Nodes) != 2 || len(graph.Edges) != 1 {
		t.Fatal(graph)
	}
	call("inspect_graph", map[string]any{"center": "a.md", "exclude_relations": []string{"links_to"}}, false, &graph)
	if len(graph.Nodes) != 1 || len(graph.Edges) != 0 {
		t.Fatal(graph)
	}
	var query index.QueryResult
	call("query_vault", map[string]any{"mode": "graph_only", "scope": map[string]any{
		"anchors": []string{"a.md"}, "direction": "neighbors", "include_hierarchies": []string{"moc_outline"},
	}}, false, &query)
	if len(query.Items) != 0 {
		t.Fatal(query)
	}
	var note index.Note
	call("read_note", noteInput{Path: "a.md"}, false, &note)
	if note.Title != "Ocean" || note.ContentHash == "" {
		t.Fatal(note)
	}
	content := "# Revised\nObservation."
	edit := index.EditRequest{Path: note.Path, ExpectedHash: note.ContentHash, Content: &content}
	var saved index.EditResult
	call("edit_note", edit, false, &saved)
	if !saved.Updated || saved.ContentHash == note.ContentHash {
		t.Fatal(saved)
	}
	var conflict index.EditConflict
	call("edit_note", edit, true, &conflict)
	if conflict.CurrentContent != content || conflict.ContentHash != saved.ContentHash {
		t.Fatal(conflict)
	}
	call("read_note", noteInput{Path: "a.md"}, false, &note)
	if note.Content != content || note.ContentHash != saved.ContentHash {
		t.Fatal(note)
	}
	body := "# 草稿\n\n待处理"
	var created index.EditResult
	call("create_note", index.CreateRequest{Path: "inbox/draft.md", Content: &body}, false, &created)
	call("create_note", index.CreateRequest{Path: "inbox/draft.md", Content: &body}, true, nil)
	old, replacement := "待处理", "已完成"
	patch := index.EditRequest{Path: created.Path, ExpectedHash: created.ContentHash, OldText: &old, NewText: &replacement}
	call("edit_note", patch, false, &saved)
	var stale index.HashConflict
	call("edit_note", patch, true, &stale)
	if stale.ContentHash != saved.ContentHash {
		t.Fatal(stale)
	}
	var archived index.ArchiveResult
	call("archive_note", index.ArchiveRequest{Path: saved.Path, Destination: "archive/draft.md", ExpectedHash: saved.ContentHash}, false, &archived)
	call("read_note", noteInput{Path: archived.Path}, false, &note)
	if note.Content != "# 草稿\n\n已完成" || note.ContentHash != archived.ContentHash {
		t.Fatal(note)
	}
	call("read_note", noteInput{Path: archived.SourcePath}, true, nil)
	var diagnosis index.Diagnosis
	call("diagnose_vault", map[string]any{"limit": 1}, false, &diagnosis)
	if diagnosis.IsolatedNotes.Total != 3 || len(diagnosis.IsolatedNotes.Items) != 1 {
		t.Fatal(diagnosis)
	}
	task := "---\nnext_step: '[[task]]'\n---\n# Task"
	var lint lintResult
	call("lint_vault", index.LintRequest{Path: "task.md", Content: &task}, false, &lint)
	if len(lint.Issues) != 1 || lint.Issues[0].Code != "cycle" || !strings.Contains(lint.Issues[0].Message, "next_step cycle") {
		t.Fatal(lint)
	}
	if diagnosis.RelationCycles.Total != 0 || diagnosis.RelationCycles.Items == nil {
		t.Fatal(diagnosis.RelationCycles)
	}

	scaffold := index.ScaffoldRequest{Path: "sessions/research.md", Entity: "research", Parent: "[[/b.md]]"}
	call("scaffold_note", scaffold, true, &lint)
	if len(lint.Issues) != 1 || lint.Issues[0].Code != "required_key" || lint.Issues[0].Path != scaffold.Path {
		t.Fatal(lint)
	}
	if _, err := os.Stat(filepath.Join(root, scaffold.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid scaffold changed the vault: %v", err)
	}
	scaffold.Properties = map[string]string{"owner": "Researcher", "priority": "4", "status": "active"}
	call("scaffold_note", scaffold, false, &created)
	call("read_note", noteInput{Path: scaffold.Path}, false, &note)
	if note.ContentHash != created.ContentHash || note.Entity != scaffold.Entity ||
		!strings.Contains(note.Content, "<!-- leaf:boundary -->\nKeep the task scoped.\n<!-- /leaf:boundary -->") {
		t.Fatal(note)
	}
	if note.Properties["priority"] != 4.0 || note.Properties["status"] != "active" {
		t.Fatal(note.Properties)
	}
	where := map[string]any{"priority": map[string]any{"gte": 3}, "status": "active"}
	call("query_vault", map[string]any{"mode": "graph_only", "where": where}, false, &query)
	if len(query.Items) != 1 || query.Items[0].Path != scaffold.Path {
		t.Fatal(query)
	}
	call("query_vault", map[string]any{"mode": "graph_only", "where": map[string]any{"priority": "4"}}, true, nil)
	call("pack_context", map[string]any{"query": map[string]any{"mode": "graph_only", "where": where}}, false, &packed)
	if !strings.Contains(packed.Context, scaffold.Path) {
		t.Fatal(packed)
	}
	call("lint_vault", index.LintRequest{Path: scaffold.Path}, false, &lint)
	if lint.Issues == nil || len(lint.Issues) != 0 {
		t.Fatal(lint)
	}
	// A new draft can make links from existing notes ambiguous.
	var parent index.Note
	call("read_note", noteInput{Path: "b.md"}, false, &parent)
	call("archive_note", index.ArchiveRequest{Path: "b.md", Destination: "archive/b.md", ExpectedHash: parent.ContentHash}, true, &lint)
	if len(lint.Issues) != 1 || lint.Issues[0].Code != "link" || lint.Issues[0].Path != scaffold.Path {
		t.Fatal(lint)
	}
	call("read_note", noteInput{Path: scaffold.Path}, false, &note)
	call("create_note", index.CreateRequest{Path: "uses-b.md", Content: new("[[B]]")}, false, nil)
	draft := index.LintRequest{Path: "other/b.md", Content: new("# B")}
	call("lint_vault", draft, false, &lint)
	if len(lint.Issues) != 1 || lint.Issues[0].Path != "uses-b.md" || lint.Issues[0].Line != 1 || lint.Issues[0].Code != "link" || lint.Issues[0].Warning {
		t.Fatal(lint)
	}
	if _, err := os.Stat(filepath.Join(root, draft.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("draft lint wrote a file: %v", err)
	}
	call("lint_vault", index.LintRequest{Content: new("")}, true, nil)

	bad := index.CreateRequest{Path: "broken.md", Content: new("Unknown_Key:: [[B]]\n")}
	call("create_note", bad, true, &lint)
	if len(lint.Issues) != 1 || lint.Issues[0].Path != bad.Path || lint.Issues[0].Code != "unknown_key" {
		t.Fatal(lint)
	}
	if _, err := os.Stat(filepath.Join(root, bad.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid create changed the vault: %v", err)
	}
	edit = index.EditRequest{Path: note.Path, ExpectedHash: note.ContentHash, OldText: new("# research"), NewText: new("# research\n\nwithin:: [[/sessions/research.md]]")}
	call("edit_note", edit, true, &lint)
	if !slices.ContainsFunc(lint.Issues, func(issue index.LintIssue) bool {
		return issue.Code == "relation_endpoint" && strings.Contains(issue.Message, "allowed targets: note") &&
			strings.Contains(issue.Message, `Allowed relations from "research" to "research": next_step.`)
	}) {
		t.Fatal(lint)
	}
	before, err := os.ReadFile(filepath.Join(root, scaffold.Path))
	if err != nil || string(before) != note.Content {
		t.Fatal(string(before), err)
	}
	edit.OldText, edit.NewText = nil, nil
	edit.Content = new("Unknown_Key:: [[B]]\n")
	call("edit_note", edit, true, &lint)
	if len(lint.Issues) != 1 || lint.Issues[0].Code != "unknown_key" {
		t.Fatal(lint)
	}
	call("lint_vault", index.LintRequest{Path: scaffold.Path}, false, &lint)
	if len(lint.Issues) != 0 {
		t.Fatal(lint)
	}
	call("lint_vault", index.LintRequest{Path: bad.Path, Content: new("")}, false, &lint)
	if len(lint.Issues) != 0 {
		t.Fatal(lint)
	}
	call("read_note", noteInput{Path: "a.md"}, false, &parent)
	related := relatedNoteInput{Path: "Explanation.md", Source: parent.Path, ExpectedHash: parent.ContentHash, Relation: "links_to", Reverse: true, Body: "A related note"}
	call("create_related_note", related, false, &created)
	call("read_note", noteInput{Path: created.Path}, false, &note)
	if !strings.Contains(note.Content, "A related note") || !strings.Contains(note.Content, "[[/a.md]]") {
		t.Fatal(note)
	}
	related.Path, related.Reverse = "Followup.md", false
	call("create_related_note", related, false, &created)
	call("read_note", noteInput{Path: parent.Path}, false, &note)
	if !strings.Contains(note.Content, "[[/Followup.md]]") {
		t.Fatal(note)
	}
	related.Path = "Stale.md"
	call("create_related_note", related, true, nil)
	if _, err := os.Stat(filepath.Join(root, related.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

}

func TestMCPRepairAfterExternalLintRejection(t *testing.T) {
	h := testLibrary(t, map[string]string{"schema.yaml": "lint: {enforce: true}\n", "Index.md": "[[A]]", "A.md": "# A"}, "", false)
	a := h.current
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	server, err := newMCPServer(a).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "repair", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(name string, args any, out any, wantError bool) {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || r.IsError != wantError {
			t.Fatalf("%s: %v %v", name, r, err)
		}
		raw, err := json.Marshal(r.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	writeLibraryFile(t, a.root, "Index.md", "[[Missing]]")
	a.startIndex()
	if err := a.awaitIndex(ctx); err == nil {
		t.Fatal("expected lint failure")
	}
	var accepted indexedNote
	call("read_note", noteInput{"Index.md"}, &accepted, false)
	if accepted.Content != "[[A]]" || !strings.Contains(accepted.IndexWarning, "Missing") {
		t.Fatal(accepted)
	}
	req := index.EditRequest{Path: "Index.md", ExpectedHash: accepted.ContentHash, Content: new("Fixed [[A]]")}
	var conflict index.EditConflict
	call("edit_note", req, &conflict, true)
	if conflict.CurrentContent != "[[Missing]]" {
		t.Fatal(conflict)
	}
	req.ExpectedHash = conflict.ContentHash
	var saved index.EditResult
	call("edit_note", req, &saved, false)
	var repaired indexedNote
	call("read_note", noteInput{"Index.md"}, &repaired, false)
	if repaired.Content != *req.Content || repaired.IndexWarning != "" || saved.ContentHash != repaired.ContentHash {
		t.Fatal(repaired)
	}
}
