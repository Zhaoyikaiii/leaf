package wuwei

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/mcptools"
)

func TestMCPStdioChild(t *testing.T) {
	if os.Getenv("WUWEI_TEST_MCP_CHILD") != "1" {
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
	cmd.Env = append(os.Environ(), "WUWEI_TEST_MCP_CHILD=1")
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "wuwei-tests", Version: "1"}, nil)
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
	if err := os.Mkdir(filepath.Join(root, ".wuwei"), 0700); err != nil {
		t.Fatal(err)
	}
	writeLibraryFile(t, root, ".wuwei/schema.yaml", `entities:
  - entity: package
    match: {path: "packages/*/README.md"}
    naming: {filename: README.md, parent_dir_regex: '^[a-z]+$'}
    layout: {directories: "packages/*", optional_files: [notes.md]}
`)
	call("describe_schema", schemaInput{Entity: "package"}, false, &schema)
	if !strings.Contains(schema.Prompt, "layout.directories=packages/*") {
		t.Fatal(schema)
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
	writeLibraryFile(t, root, index.WorkflowsFilename, `workflows:
  - id: inbox
    trigger: {type: created, entity: note}
    actions: [{type: agent_prompt, prompt: "Review {{path}}"}]
`)
	var created index.EditResult
	call("create_note", index.CreateRequest{Path: "inbox/draft.md", Content: &body}, false, &created)
	if len(created.WorkflowActions) != 1 || created.WorkflowActions[0].Action.Prompt != "Review inbox/draft.md" {
		t.Fatalf("missing workflow hint: %+v", created)
	}
	writeLibraryFile(t, root, index.WorkflowsFilename, "workflows: []")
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
	// 通过真实 stdio 会话验证组合草稿和严格写入使用同一目录规则。
	packageDraft := map[string]string{"packages/one/README.md": "# One", "packages/one/typo.md": "# Notes"}
	call("lint_vault", index.LintRequest{Drafts: packageDraft}, false, &lint)
	if len(lint.Issues) != 1 || lint.Issues[0].Code != "layout_file" || lint.Issues[0].RuleSource != ".wuwei/schema.yaml" {
		t.Fatal(lint)
	}
	call("create_note", index.CreateRequest{Path: "packages/Bad/README.md", Content: new("# Bad")}, true, &lint)
	if len(lint.Issues) != 1 || lint.Issues[0].Code != "parent_dir" {
		t.Fatal(lint)
	}
	if _, err := os.Stat(filepath.Join(root, "packages")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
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
		!strings.Contains(note.Content, "<!-- wuwei:boundary -->\nKeep the task scoped.\n<!-- /wuwei:boundary -->") {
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

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	if b.token != "" {
		clone.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.base.RoundTrip(clone)
}

func TestMCPStreamableHTTP(t *testing.T) {
	// 验证 Streamable HTTP /mcp 的鉴权与读写闭环，供远端机器经 SSH 反向隧道写入本机主库。
	root, data := t.TempDir(), t.TempDir()
	writeLibraryFile(t, root, "note.md", "# Remote\n\ninitial")
	host := &libraryHost{ctx: t.Context(), data: data, modelDir: filepath.Join(data, "absent")}
	t.Cleanup(host.close)
	if _, err := host.open(root); err != nil {
		t.Fatal(err)
	}
	a := host.current
	cases := []struct {
		name        string
		serverToken string
		clientToken string
		wantConnect bool
		notePath    string
	}{
		{name: "缺少令牌时拒绝连接", serverToken: "secret-token", clientToken: "", wantConnect: false},
		{name: "错误令牌时拒绝连接", serverToken: "secret-token", clientToken: "wrong-token", wantConnect: false},
		{name: "正确令牌允许读取并写入笔记", serverToken: "secret-token", clientToken: "secret-token", wantConnect: true, notePath: "remote-auth.md"},
		{name: "未配置令牌时允许本地无鉴权访问", serverToken: "", clientToken: "", wantConnect: true, notePath: "remote-open.md"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTestServer(t, mcpHTTPHandler(a, tc.serverToken))
			clientHTTP := srv.Client()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			transport := &mcp.StreamableClientTransport{
				Endpoint:   srv.URL + "/mcp",
				HTTPClient: &http.Client{Transport: bearerRoundTripper{token: tc.clientToken, base: clientHTTP.Transport}},
			}
			session, err := mcp.NewClient(&mcp.Implementation{Name: "remote-test", Version: "1"}, nil).Connect(ctx, transport, nil)
			if !tc.wantConnect {
				if err == nil {
					_ = session.Close()
					t.Fatal("expected unauthorized error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			res, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      "create_note",
				Arguments: map[string]any{"path": tc.notePath, "content": "# Created via HTTP MCP\n"},
			})
			if err != nil || res.IsError {
				t.Fatalf("create_note failed: %v %+v", err, res)
			}
			got, err := os.ReadFile(filepath.Join(root, tc.notePath))
			if err != nil || string(got) != "# Created via HTTP MCP\n" {
				t.Fatalf("unexpected written file: %q err=%v", got, err)
			}
		})
	}
}

func TestManageAndInspectWorkspace(t *testing.T) {
	// 验证 inspect_workspace 状态快照与 manage_workspace_group 的 6 种工作区动作及错误处理。
	root, data := t.TempDir(), t.TempDir()
	writeLibraryFile(t, root, "project.md", "# Project\n\n[[far]]\n")
	writeLibraryFile(t, root, "task.md", "---\nparent: \"[[project]]\"\n---\n# Task\n\nSee [[design]]\n")
	writeLibraryFile(t, root, "design.md", "# Design\n")
	writeLibraryFile(t, root, "far.md", "# Far\n")
	host := &libraryHost{ctx: t.Context(), data: data, modelDir: filepath.Join(data, "absent")}
	t.Cleanup(host.close)
	if _, err := host.open(root); err != nil {
		t.Fatal(err)
	}
	a := host.current

	// 桌面端尚未同步前应返回 available=false 且 groups 为空。
	snap, err := inspectWorkspace(a, t.Context(), inspectWorkspaceInput{})
	if err != nil || snap.Available || len(snap.Groups) != 0 {
		t.Fatalf("expected unavailable empty snapshot, got %+v err=%v", snap, err)
	}
	// 写入状态快照后，inspect_workspace 应按当前知识库精确返回。
	if err := SaveWorkspaceState(data, WorkspaceStateSnapshot{
		Root:          root,
		SelectedGroup: "默认",
		Groups: []WorkspaceGroupSnapshot{{
			ID: "default", Name: "默认", Color: 0, Selected: true, ActiveNote: "task.md",
			Cards: []WorkspaceCardSnapshot{{Path: "task.md", Pinned: true}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	snap, err = inspectWorkspace(a, t.Context(), inspectWorkspaceInput{})
	if err != nil || !snap.Available || snap.SelectedGroup != "默认" || len(snap.Groups) != 1 || !snap.Groups[0].Cards[0].Pinned {
		t.Fatalf("unexpected workspace snapshot: %+v err=%v", snap, err)
	}

	cases := []struct {
		name       string
		req        manageWorkspaceGroupInput
		wantErr    bool
		wantAction string
		wantPaths  []string
		wantHops   int
	}{
		{
			name:       "默认 open 展开 1 跳关联笔记并保留连线",
			req:        manageWorkspaceGroupInput{Name: "新事项A", Focus: "task.md"},
			wantAction: "open",
			wantPaths:  []string{"task.md", "project.md", "design.md"},
			wantHops:   2,
		},
		{
			name:       "expand_hops 为 0 时仅打开显式传入路径",
			req:        manageWorkspaceGroupInput{Action: "open", Name: "仅显式", Focus: "task.md", Paths: []string{"design.md"}, ExpandHops: new(0)},
			wantAction: "open",
			wantPaths:  []string{"task.md", "design.md"},
			wantHops:   1,
		},
		{
			name:       "受 max_notes 上限约束",
			req:        manageWorkspaceGroupInput{Action: "open", Name: "限流组", Focus: "task.md", MaxNotes: 2},
			wantAction: "open",
			wantPaths:  []string{"task.md", "project.md"},
			wantHops:   1,
		},
		{
			name:       "支持 select 切换工作组",
			req:        manageWorkspaceGroupInput{Action: "select", Name: "新事项A"},
			wantAction: "select",
		},
		{
			name:       "支持 close_notes 关闭指定笔记",
			req:        manageWorkspaceGroupInput{Action: "close_notes", Name: "新事项A", Paths: []string{"/design.md", "design.md"}},
			wantAction: "close_notes",
			wantPaths:  []string{"design.md"},
		},
		{
			name:       "支持 close_unpinned 清理当前组未固定卡片",
			req:        manageWorkspaceGroupInput{Action: "close_unpinned"},
			wantAction: "close_unpinned",
		},
		{
			name:       "支持 rename 重命名工作组",
			req:        manageWorkspaceGroupInput{Action: "rename", Name: "新事项A", NewName: "新事项B", Color: new(3)},
			wantAction: "rename",
		},
		{
			name:       "支持 delete 删除工作组",
			req:        manageWorkspaceGroupInput{Action: "delete", Name: "新事项B"},
			wantAction: "delete",
		},
		{
			name:    "未知 action 报错且不入队",
			req:     manageWorkspaceGroupInput{Action: "unknown", Name: "新事项A"},
			wantErr: true,
		},
		{
			name:    "close_notes 缺少路径报错且不入队",
			req:     manageWorkspaceGroupInput{Action: "close_notes", Name: "新事项A"},
			wantErr: true,
		},
		{
			name:    "不存在的笔记路径报错且不入队",
			req:     manageWorkspaceGroupInput{Action: "open", Name: "缺文件", Focus: "missing.md"},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			act, err := manageWorkspaceGroup(a, ctx, tc.req)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", act)
				}
				drained, derr := DrainWorkspaceActions(data, root)
				if derr != nil || len(drained) != 0 {
					t.Fatalf("expected empty queue on error, got %+v err=%v", drained, derr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if act.Action != tc.wantAction || !slices.Equal(act.Paths, tc.wantPaths) || len(act.Hops) != tc.wantHops {
				t.Fatalf("got action=%q paths=%v hops=%v, want action=%q paths=%v hops=%d", act.Action, act.Paths, act.Hops, tc.wantAction, tc.wantPaths, tc.wantHops)
			}
			drained, err := DrainWorkspaceActions(data, root)
			if err != nil || len(drained) != 1 || drained[0].Action != tc.wantAction {
				t.Fatalf("unexpected drained actions: %+v err=%v", drained, err)
			}
			again, err := DrainWorkspaceActions(data, root)
			if err != nil || len(again) != 0 {
				t.Fatalf("expected drained queue to be empty, got %+v err=%v", again, err)
			}
		})
	}
}
