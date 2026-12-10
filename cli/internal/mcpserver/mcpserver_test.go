package mcpserver_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"theforest/cli/internal/config"
	"theforest/cli/internal/kanban"
	"theforest/cli/internal/mcpserver"
	"theforest/cli/internal/model"
	"theforest/cli/internal/workflow"
)

const taskPath = "delivery/scope.md"

func newVaultSession(t *testing.T) (string, *mcp.ClientSession) {
	t.Helper()
	root := t.TempDir()
	cfg := config.Default()
	cfg.Vault.Name = "Transport test vault"
	cfg.Sync.AutoPull, cfg.Sync.AutoKanban = false, false
	cfg.Schema.DefaultKanbanPath = "boards/all.md"
	if err := config.Save(root, cfg); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		"portfolio.md": "---\nkind: project\nid: P1\n---\n# Portfolio\n",
		"release.md":   "---\nkind: sprint\nid: S1\nproject: P1\n---\n# Release\n",
		"another.md":   "---\nkind: task\nid: T2\nstatus: todo\n---\n# Other project\n",
		taskPath: `---
kind: task
id: T1
project: P1
sprint: S1
status: todo
tags: [transport]
---
# Ship client

## Scope

Read the wire.

## Validation

Call every tool.
`,
	} {
		filename := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	server, err := mcpserver.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := server.MCP().Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "leaf-integration-test", Version: "1.0"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return root, session
}

type args = map[string]any

func call(t *testing.T, session *mcp.ClientSession, name string, input args) *mcp.CallToolResult {
	t.Helper()
	r, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return r
}

func invoke[T any](t *testing.T, session *mcp.ClientSession, name string, input args) T {
	t.Helper()
	r := call(t, session, name, input)
	if r.IsError || r.StructuredContent == nil {
		diagnostic, _ := json.Marshal(r.Content)
		t.Fatalf("%s did not return structured data: %s", name, diagnostic)
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var decoded T
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("decoding %s result: %v", name, err)
	}
	return decoded
}

func readVaultFile(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestVaultToolsThroughMCP(t *testing.T) {
	root, session := newVaultSession(t)
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	required := map[string][]string{
		"record_evidence":  {"summary", "task_id", "title"},
		"create_handoff":   {"from_agent", "task_id", "to_agent"},
		"request_approval": {"summary", "task_id"},
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		if want, ok := required[tool.Name]; ok {
			var schema struct{ Required []string }
			data, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &schema); err != nil {
				t.Fatal(err)
			}
			slices.Sort(schema.Required)
			if !slices.Equal(schema.Required, want) {
				t.Errorf("%s required fields = %v, want %v", tool.Name, schema.Required, want)
			}
		}
	}
	slices.Sort(names)
	wantNames := []string{
		"create_handoff", "get_note", "kanban_sync", "query_graph", "query_sql", "record_evidence",
		"request_approval", "search_notes", "task_context", "vault_config", "vault_sync",
	}
	if !slices.Equal(names, wantNames) {
		t.Fatalf("tools/list = %v, want %v", names, wantNames)
	}
	vault := invoke[struct {
		Root   string `json:"vault_root"`
		Config model.VaultConfig
	}](t, session, "vault_config", args{})
	if filepath.Clean(vault.Root) != root || vault.Config.Vault.Name != "Transport test vault" || vault.Config.Schema.DefaultKanbanPath != "boards/all.md" {
		t.Fatalf("vault_config = %+v", vault)
	}
	indexed := invoke[workflow.NoteContentResult](t, session, "get_note", args{"identifier": "T1"})
	if indexed.Note.RelPath != taskPath || indexed.Content != readVaultFile(t, root, taskPath) {
		t.Fatalf("initial index lookup returned %+v", indexed)
	}
	sync := invoke[workflow.VaultSyncResult](t, session, "vault_sync", args{"pull": false, "full_rebuild": true, "sync_kanban": true})
	if sync.Pull != nil || !sync.Index.FullRebuild || sync.Index.TotalNotes != 4 ||
		sync.Kanban == nil || sync.Kanban.KanbanPath != "boards/all.md" || sync.Kanban.TotalTasks != 2 {
		t.Fatalf("vault_sync = %+v", sync)
	}
	if _, err := os.Stat(filepath.Join(root, vault.Config.Index.DBPath)); err != nil {
		t.Fatalf("disk index: %v", err)
	}
	found := invoke[struct{ Notes []model.NoteSummary }](t, session, "search_notes", args{
		"query": "wire", "kind": "task", "project": "P1", "sprint": "S1",
		"status": "todo", "tag": "transport", "limit": 1,
	})
	if len(found.Notes) != 1 || found.Notes[0].NoteID != "T1" || found.Notes[0].RelPath != taskPath {
		t.Fatalf("search_notes = %+v", found)
	}
	section := invoke[workflow.NoteContentResult](t, session, "get_note", args{"identifier": "T1", "section": "Scope"})
	if section.Section == nil || *section.Section != "Scope" || strings.TrimSpace(section.Content) != "## Scope\n\nRead the wire." {
		t.Fatalf("get_note returned section %v, content %q", section.Section, section.Content)
	}
	graph := invoke[model.GraphResult](t, session, "query_graph", args{"identifier": taskPath})
	if graph.Root.NoteID != "T1" || graph.Depth != 1 || !slices.ContainsFunc(graph.Edges, func(e model.GraphEdgeView) bool {
		return e.Relation == "belongs_to" && e.FromID == "T1" && e.ToID == "S1"
	}) {
		t.Fatalf("query_graph = %+v", graph)
	}
	for _, depth := range []int{-1, 0, 4} {
		if r := call(t, session, "query_graph", args{"identifier": "T1", "depth": depth}); !r.IsError {
			t.Errorf("query_graph accepted out-of-range depth %d", depth)
		}
	}
	if r := call(t, session, "query_sql", args{"query": "DELETE FROM notes"}); !r.IsError {
		t.Fatal("query_sql accepted a write")
	}
	rows := invoke[struct{ Rows []struct{ Count int } }](t, session, "query_sql", args{"query": "SELECT count(*) AS count FROM notes WHERE kind = 'task'"})
	if len(rows.Rows) != 1 || rows.Rows[0].Count != 2 {
		t.Fatalf("query_sql = %+v", rows)
	}
}

func TestTaskWorkflowThroughMCP(t *testing.T) {
	root, session := newVaultSession(t)
	before := readVaultFile(t, root, taskPath)
	approvalArgs := args{
		"task_id": "T1", "reviewer": "Alice", "summary": "Ready for review",
		"evidence_ids": []string{}, "checklist": []string{"Inspect the transcript"},
	}
	r := call(t, session, "request_approval", approvalArgs)
	if !r.IsError || len(r.Content) == 0 {
		t.Fatalf("expected evidence gate to reject request: %+v", r)
	}
	msg, ok := r.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(strings.ToLower(msg.Text), "evidence") {
		t.Fatalf("expected missing-evidence diagnostic, got %+v", r.Content[0])
	}
	if _, err := os.Stat(filepath.Join(root, "delivery", "approval.md")); !errors.Is(err, os.ErrNotExist) || readVaultFile(t, root, taskPath) != before {
		t.Fatalf("rejected approval changed task or created an approval file: %v", err)
	}
	evidence := invoke[workflow.MutationResult](t, session, "record_evidence", args{
		"task_id": "T1", "id": "EV1", "title": "Wire test", "producer": "tester",
		"command": "go test ./...", "result": "passed", "summary": "All checks passed",
		"output": "PASS transport", "artifacts": []string{taskPath},
	})
	if evidence.NoteID != "EV1" || evidence.Kind != "evidence" || !strings.Contains(readVaultFile(t, root, evidence.RelPath), "PASS transport") {
		t.Fatalf("record_evidence = %+v", evidence)
	}
	results := invoke[struct{ Notes []model.NoteSummary }](t, session, "search_notes", args{"task": "T1", "kind": "evidence"})
	if len(results.Notes) != 1 || results.Notes[0].NoteID != "EV1" {
		t.Fatalf("search for indexed evidence = %+v", results)
	}
	handoff := invoke[workflow.MutationResult](t, session, "create_handoff", args{
		"task_id": "T1", "id": "HO1", "title": "Review handoff", "from_agent": "tester", "to_agent": "reviewer",
		"completed": []string{"Ran suite"}, "blockers": []string{}, "next_steps": []string{"Inspect changes"},
		"next_files": []string{taskPath}, "evidence_ids": []string{"EV1"},
	})
	if handoff.NoteID != "HO1" || handoff.Kind != "handoff" || !strings.Contains(readVaultFile(t, root, handoff.RelPath), "Inspect changes") {
		t.Fatalf("create_handoff = %+v", handoff)
	}
	approvalArgs["evidence_ids"] = []string{"EV1"}
	approval := invoke[workflow.MutationResult](t, session, "request_approval", approvalArgs)
	if approval.Kind != "approval" || !strings.Contains(readVaultFile(t, root, approval.RelPath), "- [ ] Inspect the transcript") {
		t.Fatalf("request_approval = %+v", approval)
	}
	bundle := invoke[workflow.TaskContextBundle](t, session, "task_context", args{"identifier": "T1"})
	if bundle.Target.Status == nil || *bundle.Target.Status != "pending_approval" {
		t.Errorf("unexpected indexed task after approval: %+v", bundle.Target)
	}
	if bundle.Project == nil || bundle.Project.NoteID != "P1" || bundle.Sprint == nil || bundle.Sprint.NoteID != "S1" {
		t.Errorf("task_context project=%+v sprint=%+v", bundle.Project, bundle.Sprint)
	}
	if bundle.LatestHandoff == nil || bundle.LatestHandoff.NoteID != "HO1" || !slices.Equal(bundle.LatestHandoff.EvidenceRefs, []string{"EV1"}) {
		t.Errorf("task_context latest handoff=%+v", bundle.LatestHandoff)
	}
	if len(bundle.Evidence) != 1 || bundle.Evidence[0].NoteID != "EV1" || len(bundle.Approvals) != 1 || bundle.Approvals[0].NoteID != approval.NoteID {
		t.Errorf("task_context evidence=%+v approvals=%+v", bundle.Evidence, bundle.Approvals)
	}
	board := invoke[kanban.SyncReport](t, session, "kanban_sync", args{"project": "P1", "sprint": "S1", "output": "views/release.md"})
	if board.KanbanPath != "views/release.md" || !board.Changed || board.TotalTasks != 1 {
		t.Fatalf("kanban_sync = %+v", board)
	}
	contents := readVaultFile(t, root, board.KanbanPath)
	if !strings.Contains(contents, "T1 Ship client") || !strings.Contains(contents, "../delivery/approval.md") || strings.Contains(contents, "T2") {
		t.Fatalf("unexpected filtered board:\n%s", contents)
	}
}

func TestClientConfigSnippets(t *testing.T) {
	root := `D:\My Vault\团队's notes`
	binary := `C:\Program Files\leaf\leaf.exe`
	doc := mcpserver.RenderClientConfigs(root, binary)
	for _, client := range []string{"Codex", "Claude Code", "Antigravity", "Cursor", "Zed"} {
		if !strings.Contains(doc, client) {
			t.Errorf("missing instructions for %s", client)
		}
	}
	type launch struct {
		Command string   `json:"command" toml:"command"`
		Args    []string `json:"args" toml:"args"`
	}
	want := launch{Command: binary, Args: []string{"--vault-root", root, "mcp", "serve"}}
	seen := map[string]bool{}
	fences := regexp.MustCompile("(?ms)^```(toml|json)\\r?\\n(.*?)^```[ \\t]*\\r?$")
	for _, m := range fences.FindAllStringSubmatch(doc, -1) {
		var cfg map[string]map[string]launch
		if m[1] == "toml" {
			if _, err := toml.Decode(m[2], &cfg); err != nil {
				t.Fatal(err)
			}
		} else if err := json.Unmarshal([]byte(m[2]), &cfg); err != nil {
			t.Fatal(err)
		}
		for key, entries := range cfg {
			if got := entries["leaf"]; !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s.leaf = %+v, want %+v", m[1], key, got, want)
			}
			seen[m[1]+"/"+key] = true
		}
	}
	for _, key := range []string{"toml/mcp_servers", "json/mcpServers", "json/context_servers"} {
		if !seen[key] {
			t.Errorf("missing %s config", key)
		}
	}
}
