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
	"gopkg.in/yaml.v3"

	"theforest/cli/internal/kanban"
	"theforest/cli/internal/model"
	"theforest/cli/internal/workflow"
)

const (
	taskPath = "fieldwork/check.md"
	scope    = "## Scope\n\nCollect compassmarker readings.\n\n"
	taskFile = "---\nkind: task\nid: DEMO-01\nstatus: todo\nproject: demo-app\nkanban: KANBAN-DEMO\nsprint: SPRINT-01\ntags: [survey]\n---\n\n" +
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
		"teams/field.md": "---\nkind: project\nid: demo-app\n---\n\n# Field team\n",
		"kanban.md":      "---\nkind: kanban\nid: KANBAN-DEMO\nproject: demo-app\n---\n\n# Survey board\n",
		"plans/may.md":   "---\nkind: sprint\nid: SPRINT-01\nproject: demo-app\nkanban: KANBAN-DEMO\n---\n\n# Second survey\n",
		"rules/proof.md": "---\nkind: rule\nid: RULE-EVIDENCE\nscope: global\n---\n\n# Record the evidence\n",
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
	return exec.CommandContext(ctx, cli.binary, append([]string{"--vault-root", cli.root}, args...)...)
}

func (cli leafCLI) checkText(t *testing.T, args []string, fragments ...string) {
	t.Helper()
	output, err := cli.cmd(t.Context(), args...).CombinedOutput()
	if err != nil {
		t.Fatalf("leaf %q: %v\n%s", args, err, output)
	}
	for _, fragment := range fragments {
		if !strings.Contains(string(output), fragment) {
			t.Errorf("leaf %q output missing %q:\n%s", args, fragment, output)
		}
	}
}

func (cli leafCLI) run(t *testing.T, result any, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := cli.cmd(ctx, append([]string{"--json"}, args...)...)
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
	if bundle.Target.NoteID != "DEMO-01" || bundle.Target.RelPath != taskPath ||
		bundle.Project == nil || bundle.Project.NoteID != "demo-app" ||
		bundle.Kanban == nil || bundle.Kanban.NoteID != "KANBAN-DEMO" ||
		bundle.Sprint == nil || bundle.Sprint.NoteID != "SPRINT-01" {
		t.Fatalf("wrong task, project, kanban or sprint in context: %+v", bundle)
	}
	if !slices.ContainsFunc(bundle.Rules, func(n model.NoteSummary) bool {
		return n.Kind == model.NodeKindRule && n.NoteID == "RULE-EVIDENCE"
	}) {
		t.Fatalf("RULE-EVIDENCE missing from task context rules: %+v", bundle.Rules)
	}
}

func checkGraph(t *testing.T, graph model.GraphResult) {
	t.Helper()
	if graph.Root.NoteID != "DEMO-01" || graph.Depth != 2 {
		t.Fatalf("unexpected graph root %q or depth %d", graph.Root.NoteID, graph.Depth)
	}
	for _, want := range []struct {
		from, to string
		relation model.RelationKind
	}{
		{"DEMO-01", "SPRINT-01", model.RelationBelongsTo},
		{"DEMO-01", "KANBAN-DEMO", model.RelationBelongsTo},
		{"DEMO-01", "demo-app", model.RelationBelongsTo},
		{"DEMO-01", "RULE-EVIDENCE", model.RelationGovernedBy},
		{"SPRINT-01", "KANBAN-DEMO", model.RelationBelongsTo},
		{"KANBAN-DEMO", "demo-app", model.RelationBelongsTo},
	} {
		if !slices.ContainsFunc(graph.Edges, func(edge model.GraphEdgeView) bool {
			return edge.Relation == want.relation && edge.FromID == want.from && edge.ToID == want.to
		}) {
			t.Errorf("missing %s --%s--> %s in %+v", want.from, want.relation, want.to, graph.Edges)
		}
	}
}

func checkSection(t *testing.T, note workflow.NoteContentResult, heading, content string) {
	t.Helper()
	if note.Note.NoteID != "DEMO-01" || note.Section == nil || *note.Section != heading || note.Content != content {
		t.Fatalf("read %q: got section %v, note %q, content %q; want %q", heading, note.Section, note.Note.NoteID, note.Content, content)
	}
}

func checkPendingReview(t *testing.T, bundle workflow.TaskContextBundle, evidence, handoff, approval workflow.MutationResult) {
	t.Helper()
	if evidence.Kind != model.NodeKindEvidence || len(bundle.Evidence) != 1 || bundle.Evidence[0].NoteID != evidence.NoteID ||
		handoff.Kind != model.NodeKindHandoff || bundle.LatestHandoff == nil || bundle.LatestHandoff.NoteID != handoff.NoteID ||
		!slices.Contains(bundle.LatestHandoff.EvidenceRefs, evidence.NoteID) ||
		!slices.Contains(bundle.SuggestedNextFiles, evidence.RelPath) {
		t.Fatalf("missing evidence or handoff in context: %+v", bundle)
	}
	if approval.Kind != model.NodeKindApproval || len(bundle.Approvals) != 1 || bundle.Approvals[0].NoteID != approval.NoteID ||
		bundle.Approvals[0].Decision == nil || *bundle.Approvals[0].Decision != model.ApprovalPending ||
		bundle.Target.Status == nil || *bundle.Target.Status != "pending_approval" {
		t.Fatalf("missing pending review in context: %+v", bundle)
	}
}

// Move the rendered card intact, as an Obsidian drag between lanes would.
func moveCard(t *testing.T, boardPath, taskID, toLane string) {
	t.Helper()
	raw, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	cardIndex := slices.IndexFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, "- [ ] "+taskID+" ") || strings.HasPrefix(line, "- [x] "+taskID+" ")
	})
	if cardIndex < 0 {
		t.Fatalf("missing card for %s in %s:\n%s", taskID, boardPath, raw)
	}
	card := lines[cardIndex]
	lines = slices.Delete(lines, cardIndex, cardIndex+1)
	laneIndex := slices.Index(lines, "## "+toLane)
	if laneIndex < 0 {
		t.Fatalf("missing lane %q in %s", toLane, boardPath)
	}
	lines = slices.Insert(lines, laneIndex+1, "", card)
	if err := os.WriteFile(boardPath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
}

func checkApplied(t *testing.T, root string, report kanban.ApplyReport, boardPath, oldStatus string) {
	t.Helper()
	want := kanban.AppliedTaskChange{
		TaskID: "DEMO-01", RelPath: taskPath, OldStatus: oldStatus, NewStatus: "in_progress", Lane: "进行中",
	}
	if report.KanbanPath != boardPath || !slices.Equal(report.Updated, []kanban.AppliedTaskChange{want}) {
		t.Fatalf("kanban apply = %+v, want %s with change %+v", report, boardPath, want)
	}
	raw, err := os.ReadFile(filepath.Join(root, taskPath))
	if err != nil {
		t.Fatal(err)
	}
	header, _, ok := strings.Cut(strings.TrimPrefix(string(raw), "---\n"), "\n---\n")
	if !ok {
		t.Fatalf("missing task frontmatter:\n%s", raw)
	}
	var fields struct{ Status string }
	if err := yaml.Unmarshal([]byte(header), &fields); err != nil || fields.Status != "in_progress" {
		t.Fatalf("task frontmatter after move: status=%q err=%v\n%s", fields.Status, err, header)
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
	if syncResult.Pull != nil || syncResult.Kanban != nil || syncResult.Index.Added != 5 {
		t.Fatalf("local index sync = %+v", syncResult)
	}
	var stats model.IndexStats
	cli.run(t, &stats, "index", "status")
	if stats.ByKind[model.NodeKindTask] != 1 || stats.ByEdge[model.RelationBelongsTo] != 6 {
		t.Fatalf("index status = %+v", stats)
	}
	cli.checkText(t, []string{"index", "status"}, "Notes (5)", "rule\t1", "task\t1", "belongs_to\t6", "governed_by\t4")
	var hits []model.NoteSummary
	cli.run(t, &hits, "search", "--query", "compassmarker", "--tag", "survey", "--kind", " TASK ", "--kanban", "KANBAN-DEMO")
	if len(hits) != 1 || hits[0].NoteID != "DEMO-01" || hits[0].Title != "Verify readings" {
		t.Fatalf("search results = %+v", hits)
	}
	cli.run(t, &hits, "search", "--kanban", "KANBAN-MISSING")
	if len(hits) != 0 {
		t.Fatalf("search matched an unrelated kanban: %+v", hits)
	}
	cli.run(t, &hits, "search", "--kind=")
	if len(hits) != stats.TotalNotes {
		t.Fatalf("empty --kind returned %d of %d notes", len(hits), stats.TotalNotes)
	}
	missing := leafCLI{binary: binary, root: filepath.Join(cli.root, "absent-vault")}
	output, err := missing.cmd(t.Context(), "search", "--kind", "typo").CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || !strings.Contains(string(output), `invalid node kind "typo"`) {
		t.Fatalf("invalid --kind: got %v, %s", err, output)
	}
	var section workflow.NoteContentResult
	cli.run(t, &section, "read", "DEMO-01", "--section", "Scope")
	checkSection(t, section, "Scope", scope)

	var graph model.GraphResult
	cli.run(t, &graph, "graph", "DEMO-01", "--depth", "2")
	checkGraph(t, graph)
	var rows []struct {
		ID     string `json:"note_id"`
		Status string `json:"status"`
	}
	cli.run(t, &rows, "query", "SELECT note_id, status FROM notes WHERE kind = 'task'")
	if len(rows) != 1 || rows[0].ID != "DEMO-01" || rows[0].Status != "todo" {
		t.Fatalf("query rows = %+v", rows)
	}

	var bundle workflow.TaskContextBundle
	cli.run(t, &bundle, "task", "context", "DEMO-01")
	checkTaskContext(t, bundle)
	request := []string{"task", "request-approval", "--task", "DEMO-01", "--reviewer", "lead", "--summary", "Review the readings"}
	output, err = cli.cmd(t.Context(), request...).CombinedOutput()
	if !errors.As(err, &exitErr) || !strings.Contains(strings.ToLower(string(output)), "evidence") {
		t.Fatalf("request without evidence: got %v, %s", err, output)
	}
	cli.run(t, &bundle, "task", "context", "DEMO-01")
	if len(bundle.Approvals) != 0 || bundle.Target.Status == nil || *bundle.Target.Status != "todo" {
		t.Fatalf("failed request changed the task: approvals=%+v status=%v", bundle.Approvals, bundle.Target.Status)
	}

	var evidence, handoff, approval workflow.MutationResult
	cli.run(t, &evidence, "task", "evidence", "--task", "DEMO-01", "--title", "Reading count",
		"--producer", "surveyor", "--command", "leaf query", "--result", "pass", "--summary", "Verified all readings")
	cli.run(t, &handoff, "task", "handoff", "--task", "DEMO-01", "--from", "surveyor", "--to", "lead",
		"--completed", "Verified readings", "--next", "Review evidence", "--next-file", evidence.RelPath, "--evidence", evidence.NoteID)
	cli.run(t, &approval, request...)
	cli.run(t, &bundle, "task", "context", "DEMO-01")
	checkPendingReview(t, bundle, evidence, handoff, approval)
	cli.checkText(t, []string{"task", "context", "DEMO-01"},
		"Target\n  task DEMO-01", "kanban KANBAN-DEMO", "Rules\n  rule RULE-EVIDENCE",
		"scope=global", "decision=pending", "Latest handoff\n  handoff "+handoff.NoteID)
	var decision workflow.MutationResult
	cli.run(t, &decision, "task", "approve", approval.NoteID, "--decision", "approved", "--reviewer", "lead", "--comment", "Readings verified")
	if decision.NoteID != approval.NoteID {
		t.Fatalf("decision updated %q, want %q", decision.NoteID, approval.NoteID)
	}
	var board kanban.SyncReport
	cli.run(t, &board, "kanban", "sync", "--output", "kanban.md")
	if board.TotalTasks != 1 || board.CountsByLane["已完成"] != 1 || board.KanbanPath != "kanban.md" {
		t.Fatalf("kanban sync = %+v", board)
	}
	markdown, err := os.ReadFile(filepath.Join(cli.root, board.KanbanPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"- [x] DEMO-01", evidence.RelPath, handoff.RelPath, "[审批(approved)](" + approval.RelPath + ")"} {
		if !strings.Contains(string(markdown), fragment) {
			t.Errorf("kanban is missing %q:\n%s", fragment, markdown)
		}
	}

	var rebuilt model.SyncReport
	cli.run(t, &rebuilt, "index", "rebuild")
	if !rebuilt.FullRebuild || rebuilt.TotalNotes != 8 {
		t.Fatalf("rebuild missed workflow files: %+v", rebuilt)
	}
	var done []model.NoteSummary
	cli.run(t, &done, "task", "list", "--sprint", "SPRINT-01", "--status", "done", "--kanban", "KANBAN-DEMO")
	if len(done) != 1 || done[0].NoteID != "DEMO-01" {
		t.Fatalf("completed tasks after rebuilding the index = %+v", done)
	}
	cli.run(t, &done, "task", "list", "--kanban", "KANBAN-MISSING")
	if len(done) != 0 {
		t.Fatalf("task list matched an unrelated kanban: %+v", done)
	}

	// Capture the completed lane on a second board before moving the default board's card.
	const secondBoard = "views/completed.md"
	var snapshot kanban.SyncReport
	cli.run(t, &snapshot, "kanban", "sync", "--output", secondBoard)
	moveCard(t, filepath.Join(cli.root, board.KanbanPath), "DEMO-01", "进行中")
	var applied kanban.ApplyReport
	cli.run(t, &applied, "kanban", "apply")
	checkApplied(t, cli.root, applied, board.KanbanPath, "done")
	cli.run(t, &rows, "query", "SELECT note_id, status FROM notes WHERE note_id = 'DEMO-01'")
	if len(rows) != 1 || rows[0].ID != "DEMO-01" || rows[0].Status != "in_progress" {
		t.Fatalf("indexed task immediately after kanban apply = %+v", rows)
	}
	cli.run(t, &applied, "kanban", "apply", "--board", secondBoard)
	if applied.KanbanPath != secondBoard || len(applied.Updated) != 1 || applied.Updated[0].NewStatus != "done" {
		t.Fatalf("kanban apply --board %s = %+v", secondBoard, applied)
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
	want := []string{"create_handoff", "get_note", "kanban_apply", "kanban_sync", "query_graph", "query_sql", "record_evidence",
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

	var config struct {
		VaultRoot string            `json:"vault_root"`
		Config    model.VaultConfig `json:"config"`
	}
	call("vault_config", map[string]any{}, &config)
	if filepath.Clean(config.VaultRoot) != filepath.Clean(root) || config.Config.Schema.DefaultKanbanPath != "kanban.md" {
		t.Fatalf("vault_config = %+v", config)
	}
	var syncResult workflow.VaultSyncResult
	call("vault_sync", map[string]any{"pull": false, "full_rebuild": true, "sync_kanban": false}, &syncResult)
	if !syncResult.Index.FullRebuild || syncResult.Index.TotalNotes != 5 {
		t.Fatalf("vault_sync = %+v", syncResult)
	}
	var hits struct {
		Notes []model.NoteSummary `json:"notes"`
	}
	call("search_notes", map[string]any{"kanban": "KANBAN-DEMO", "kind": "task", "query": "compassmarker"}, &hits)
	if len(hits.Notes) != 1 || hits.Notes[0].NoteID != "DEMO-01" {
		t.Fatalf("search_notes = %+v", hits)
	}
	var bundle workflow.TaskContextBundle
	call("task_context", map[string]any{"identifier": "DEMO-01"}, &bundle)
	checkTaskContext(t, bundle)
	var graph model.GraphResult
	call("query_graph", map[string]any{"identifier": "DEMO-01", "depth": 2}, &graph)
	checkGraph(t, graph)

	// Adding a previously unindexed heading tests both fresh contents and fresh section boundaries.
	const live = "## Follow-up\n\nRecheck the east marker.\n\n"
	if err := os.WriteFile(filepath.Join(root, taskPath), []byte(strings.Replace(taskFile, scope, scope+live, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	var section workflow.NoteContentResult
	call("get_note", map[string]any{"identifier": "DEMO-01", "section": "Follow-up"}, &section)
	checkSection(t, section, "Follow-up", live)

	var evidence, handoff, approval workflow.MutationResult
	call("record_evidence", map[string]any{
		"task_id": "DEMO-01", "title": "Reading count", "summary": "Verified all readings",
	}, &evidence)
	call("create_handoff", map[string]any{
		"task_id": "DEMO-01", "from_agent": "surveyor", "to_agent": "lead",
		"next_files": []string{evidence.RelPath}, "evidence_ids": []string{evidence.NoteID},
	}, &handoff)
	call("request_approval", map[string]any{
		"task_id": "DEMO-01", "reviewer": "lead", "summary": "Review the readings",
	}, &approval)
	call("task_context", map[string]any{"identifier": "DEMO-01"}, &bundle)
	checkPendingReview(t, bundle, evidence, handoff, approval)

	const boardPath = "views/review.md"
	var board kanban.SyncReport
	call("kanban_sync", map[string]any{"output": boardPath, "project": "demo-app"}, &board)
	if board.KanbanPath != boardPath || board.CountsByLane["待审批"] != 1 {
		t.Fatalf("kanban_sync = %+v", board)
	}
	moveCard(t, filepath.Join(root, boardPath), "DEMO-01", "进行中")
	var applied kanban.ApplyReport
	call("kanban_apply", map[string]any{"board": boardPath}, &applied)
	checkApplied(t, root, applied, boardPath, "pending_approval")
	var indexed struct {
		Rows []struct{ Status string } `json:"rows"`
	}
	call("query_sql", map[string]any{"query": "SELECT status FROM notes WHERE note_id = 'DEMO-01'"}, &indexed)
	if len(indexed.Rows) != 1 || indexed.Rows[0].Status != "in_progress" {
		t.Fatalf("indexed status immediately after kanban_apply: %+v", indexed.Rows)
	}
}
