package main_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"theforest/cli/internal/kanban"
	"theforest/cli/internal/model"
	"theforest/cli/internal/workflow"
)

const (
	taskPath = "fieldwork/check.md"
	scope    = "## Scope\n\nCollect compassmarker readings.\n\n"
	taskFile = "---\nkind: task\nid: T-7\nstatus: todo\nproject: field-team\nsprint: S-2\ntags: [survey]\n---\n\n" +
		"# Verify readings\n\n" + scope + "## Acceptance\n\nConfirm the readings.\n"
)

func TestLeafEndToEnd(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "leaf")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build leaf: %v\n%s", err, output)
	}
	t.Run("CLI", func(t *testing.T) {
		testCLI(t, binary)
	})
	t.Run("MCPStdio", func(t *testing.T) {
		testMCP(t, binary)
	})
}

func seedVault(t *testing.T, root string) {
	t.Helper()
	for path, content := range map[string]string{
		"teams/field.md": "---\nkind: project\nid: field-team\n---\n\n# Field team\n",
		"plans/may.md":   "---\nkind: sprint\nid: S-2\nproject: field-team\n---\n\n# Second survey\n",
		taskPath:         taskFile,
	} {
		name := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

type leafCLI struct {
	binary string
	root   string
}

func (cli leafCLI) cmd(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, cli.binary, append([]string{"--vault-root", cli.root, "--json"}, args...)...)
}

func (cli leafCLI) run(t *testing.T, result any, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := cli.cmd(ctx, args...)
	cmd.Stderr = os.Stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("leaf %q: %v", args, err)
	}
	if err := json.Unmarshal(output, result); err != nil {
		t.Fatalf("decode leaf %q: %v\n%s", args, err, output)
	}
}

func checkTaskContext(t *testing.T, bundle workflow.TaskContextBundle) {
	t.Helper()
	if bundle.Target.NoteID != "T-7" || bundle.Target.RelPath != taskPath ||
		bundle.Project == nil || bundle.Project.NoteID != "field-team" ||
		bundle.Sprint == nil || bundle.Sprint.NoteID != "S-2" {
		t.Fatalf("wrong task, project or sprint in context: %+v", bundle)
	}
}

func checkGraph(t *testing.T, graph model.GraphResult) {
	t.Helper()
	if graph.Root.NoteID != "T-7" || graph.Depth != 1 {
		t.Fatalf("unexpected graph root %q or depth %d", graph.Root.NoteID, graph.Depth)
	}
	for _, target := range []string{"field-team", "S-2"} {
		if !slices.ContainsFunc(graph.Edges, func(edge model.GraphEdgeView) bool {
			return edge.Relation == "belongs_to" && edge.FromID == "T-7" && edge.ToID == target
		}) {
			t.Errorf("missing T-7 belongs_to %s in %+v", target, graph.Edges)
		}
	}
}

func checkSection(t *testing.T, note workflow.NoteContentResult, heading, content string) {
	t.Helper()
	if note.Note.NoteID != "T-7" || note.Section == nil || *note.Section != heading || note.Content != content {
		t.Fatalf("read %q: got section %v, note %q, content %q; want %q", heading, note.Section, note.Note.NoteID, note.Content, content)
	}
}

func testCLI(t *testing.T, binary string) {
	cli := leafCLI{binary: binary, root: t.TempDir()}
	var initResult struct {
		VaultRoot string `json:"vault_root"`
	}
	cli.run(t, &initResult, "init")
	if filepath.Clean(initResult.VaultRoot) != filepath.Clean(cli.root) {
		t.Fatalf("init vault_root = %q, want %q", initResult.VaultRoot, cli.root)
	}
	var snippets string
	cli.run(t, &snippets, "mcp", "config")
	if !strings.Contains(snippets, "[mcp_servers.leaf]") || !strings.Contains(snippets, "--vault-root") {
		t.Fatalf("mcp config omitted the leaf server invocation:\n%s", snippets)
	}
	seedVault(t, cli.root)

	var syncResult workflow.VaultSyncResult
	cli.run(t, &syncResult, "sync", "--no-pull", "--no-kanban")
	if syncResult.Pull != nil || syncResult.Kanban != nil || syncResult.Index.Added < 3 || syncResult.Index.EdgesWritten < 3 {
		t.Fatalf("local index sync = %+v", syncResult)
	}
	var stats model.IndexStats
	cli.run(t, &stats, "index", "status")
	if stats.ByKind["task"] != 1 || stats.ByEdge["belongs_to"] != 3 {
		t.Fatalf("index status = %+v", stats)
	}
	var hits []model.NoteSummary
	cli.run(t, &hits, "search", "--query", "compassmarker", "--tag", "survey", "--kind", "task")
	if len(hits) != 1 || hits[0].NoteID != "T-7" || hits[0].Title != "Verify readings" {
		t.Fatalf("search results = %+v", hits)
	}
	var section workflow.NoteContentResult
	cli.run(t, &section, "read", "T-7", "--section", "Scope")
	checkSection(t, section, "Scope", scope)

	var graph model.GraphResult
	cli.run(t, &graph, "graph", "T-7", "--depth", "1")
	checkGraph(t, graph)
	var rows []struct {
		ID     string `json:"note_id"`
		Status string `json:"status"`
	}
	cli.run(t, &rows, "query", "SELECT note_id, status FROM notes WHERE kind = 'task'")
	if len(rows) != 1 || rows[0].ID != "T-7" || rows[0].Status != "todo" {
		t.Fatalf("query rows = %+v", rows)
	}

	var bundle workflow.TaskContextBundle
	cli.run(t, &bundle, "task", "context", "T-7")
	checkTaskContext(t, bundle)
	request := []string{"task", "request-approval", "--task", "T-7", "--reviewer", "lead", "--summary", "Review the readings"}
	output, err := cli.cmd(t.Context(), request...).CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || !strings.Contains(strings.ToLower(string(output)), "evidence") {
		t.Fatalf("request without evidence: got %v, %s", err, output)
	}
	cli.run(t, &bundle, "task", "context", "T-7")
	if len(bundle.Approvals) != 0 || bundle.Target.Status == nil || *bundle.Target.Status != "todo" {
		t.Fatalf("failed request changed the task: approvals=%+v status=%v", bundle.Approvals, bundle.Target.Status)
	}

	var evidence, handoff, approval workflow.MutationResult
	cli.run(t, &evidence, "task", "evidence", "--task", "T-7", "--title", "Reading count",
		"--producer", "surveyor", "--command", "leaf query", "--result", "pass", "--summary", "Verified all readings")
	cli.run(t, &handoff, "task", "handoff", "--task", "T-7", "--from", "surveyor", "--to", "lead",
		"--completed", "Verified readings", "--next", "Review evidence", "--next-file", evidence.RelPath, "--evidence", evidence.NoteID)
	cli.run(t, &approval, request...)
	cli.run(t, &bundle, "task", "context", "T-7")
	if evidence.Kind != "evidence" || len(bundle.Evidence) != 1 || bundle.Evidence[0].NoteID != evidence.NoteID ||
		handoff.Kind != "handoff" || bundle.LatestHandoff == nil || bundle.LatestHandoff.NoteID != handoff.NoteID ||
		!slices.Contains(bundle.LatestHandoff.EvidenceRefs, evidence.NoteID) ||
		!slices.Contains(bundle.SuggestedNextFiles, evidence.RelPath) {
		t.Fatalf("missing evidence or handoff in context: %+v", bundle)
	}
	if approval.Kind != "approval" || len(bundle.Approvals) != 1 || bundle.Approvals[0].NoteID != approval.NoteID ||
		bundle.Approvals[0].Decision == nil || *bundle.Approvals[0].Decision != "pending" ||
		bundle.Target.Status == nil || *bundle.Target.Status != "pending_approval" {
		t.Fatalf("missing pending review in context: %+v", bundle)
	}
	var decision workflow.MutationResult
	cli.run(t, &decision, "task", "approve", approval.NoteID, "--decision", "approved", "--reviewer", "lead", "--comment", "Readings verified")
	if decision.NoteID != approval.NoteID {
		t.Fatalf("decision updated %q, want %q", decision.NoteID, approval.NoteID)
	}
	var board kanban.SyncReport
	cli.run(t, &board, "kanban", "sync", "--output", "board.md")
	if board.TotalTasks != 1 || board.CountsByLane["已完成"] != 1 || board.KanbanPath != "board.md" {
		t.Fatalf("kanban sync = %+v", board)
	}
	markdown, err := os.ReadFile(filepath.Join(cli.root, board.KanbanPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"- [x] T-7", evidence.RelPath, handoff.RelPath, "[审批(approved)](" + approval.RelPath + ")"} {
		if !strings.Contains(string(markdown), fragment) {
			t.Errorf("kanban is missing %q:\n%s", fragment, markdown)
		}
	}

	var rebuilt model.SyncReport
	cli.run(t, &rebuilt, "index", "rebuild")
	if !rebuilt.FullRebuild || rebuilt.TotalNotes < 7 {
		t.Fatalf("rebuild missed workflow files: %+v", rebuilt)
	}
	var done []model.NoteSummary
	cli.run(t, &done, "task", "list", "--sprint", "S-2", "--status", "done")
	if len(done) != 1 || done[0].NoteID != "T-7" {
		t.Fatalf("completed tasks after rebuilding the index = %+v", done)
	}
}

func testMCP(t *testing.T, binary string) {
	root := t.TempDir()
	seedVault(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--vault-root", root, "mcp", "serve")
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "leaf-e2e", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connect to leaf: %v", err)
	}
	defer func() {
		if err := session.Close(); err != nil {
			t.Errorf("close stdio session: %v", err)
		}
	}()
	listed, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	want := []string{"create_handoff", "get_note", "kanban_sync", "query_graph", "query_sql", "record_evidence",
		"request_approval", "search_notes", "task_context", "vault_config", "vault_sync"}
	if !slices.Equal(names, want) {
		t.Fatalf("ListTools = %v, want %v", names, want)
	}
	call := func(name string, args map[string]any, dest any) {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(result.Content) == 0 {
			t.Fatalf("%s returned no content", name)
		}
		body, ok := result.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("%s content = %T, want text", name, result.Content[0])
		}
		if result.IsError {
			t.Fatalf("%s: %s", name, body.Text)
		}
		if err := json.Unmarshal([]byte(body.Text), dest); err != nil {
			t.Fatalf("decode %s: %v\n%s", name, err, body.Text)
		}
	}

	var syncResult workflow.VaultSyncResult
	call("vault_sync", map[string]any{"pull": false, "full_rebuild": true, "sync_kanban": false}, &syncResult)
	if !syncResult.Index.FullRebuild || syncResult.Index.TotalNotes != 3 {
		t.Fatalf("vault_sync = %+v", syncResult)
	}
	var bundle workflow.TaskContextBundle
	call("task_context", map[string]any{"identifier": "T-7"}, &bundle)
	checkTaskContext(t, bundle)
	var graph model.GraphResult
	call("query_graph", map[string]any{"identifier": "T-7", "depth": 1}, &graph)
	checkGraph(t, graph)

	// Adding a previously unindexed heading tests both fresh contents and fresh section boundaries.
	const live = "## Follow-up\n\nRecheck the east marker.\n\n"
	if err := os.WriteFile(filepath.Join(root, taskPath), []byte(strings.Replace(taskFile, scope, scope+live, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	var section workflow.NoteContentResult
	call("get_note", map[string]any{"identifier": "T-7", "section": "Follow-up"}, &section)
	checkSection(t, section, "Follow-up", live)
}
