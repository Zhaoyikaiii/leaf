package leaf

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"leaf.local/app/internal/index"
	"leaf.local/app/internal/workflow"
)

func TestWorkflowAPI(t *testing.T) {
	h := testLibrary(t, map[string]string{"schema.yaml": "properties: {status: {type: enum, values: [open, done]}}", "A.md": "---\nstatus: open\n---\n# A"}, "", false)
	srv := httptest.NewTestServer(t, h.handler("4317", ""))
	client := srv.Client()
	call := func(method, route string, input any, authorized bool, status int, out any) {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, "http://127.0.0.1:4317/api/"+route, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if authorized {
			req.Header.Set("X-Leaf-Request", "1")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s %s: %s", method, route, resp.Status)
		}
		if out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var view index.WorkflowView
	call("GET", "workflows", nil, false, 200, &view)
	if view.Error != "" || len(view.Workflows) != 0 {
		t.Fatal(view)
	}
	const raw = `workflows:
  - id: test
    trigger: {entity: note, to: done}
    actions: [{type: agent_prompt, prompt: "Review {{title}}"}]
`
	save := index.WorkflowSave{YAML: raw, ExpectedHash: view.ContentHash}
	call("PUT", "workflows", save, false, 403, nil)
	call("PUT", "workflows", index.WorkflowSave{YAML: "workflows: ["}, true, 400, nil)
	call("PUT", "workflows", index.WorkflowSave{Root: "stale", YAML: raw}, true, 400, nil)
	call("PUT", "workflows", save, true, 200, &view)
	call("PUT", "workflows", save, true, 409, nil)
	if view.YAML != raw || len(view.Workflows) != 1 {
		t.Fatal(view)
	}
	var plan workflow.WorkflowPlan
	call("POST", "workflows/simulate", index.WorkflowSimulation{Path: "A.md", To: "done"}, true, 200, &plan)
	if len(plan.Matched) != 1 || len(plan.Actions) != 1 || plan.Actions[0].Status != "planned" {
		t.Fatal(plan)
	}
	call("GET", "workflows", nil, false, 200, &view)
	if len(view.Recent) != 0 {
		t.Fatal(view)
	}
	n, err := h.current.store.Note(t.Context(), "A.md")
	if err != nil || n.Properties["status"] != "open" {
		t.Fatal(n, err)
	}
	var edited index.EditResult
	call("POST", "note", index.EditRequest{Path: n.Path, ExpectedHash: n.ContentHash, Content: new("---\nstatus: done\n---\n# A")}, true, 200, &edited)
	if len(edited.WorkflowActions) != 1 || edited.WorkflowActions[0].Action.Prompt != "Review A" {
		t.Fatal(edited)
	}
	call("GET", "workflows", nil, false, 200, &view)
	if len(view.Recent) != 1 || view.Recent[0].CausationID != edited.WorkflowActions[0].CausationID {
		t.Fatal(view)
	}
	if err := os.WriteFile(filepath.Join(h.current.root, index.WorkflowsFilename), []byte("bad: true"), 0600); err != nil {
		t.Fatal(err)
	}
	call("GET", "workflows", nil, false, 200, &view)
	if view.Error == "" {
		t.Fatal(view)
	}
}

func TestWorkflowEditNeverReplaysAnEarlierHint(t *testing.T) {
	h := testLibrary(t, map[string]string{"schema.yaml": "properties: {status: {type: string}}", "A.md": "---\nstatus: open\n---\n# A"}, "", false)
	a := h.current
	if _, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: `workflows:
  - id: finish
    trigger: {entity: note, from: open, to: done}
    actions: [{type: agent_prompt, prompt: "Finished"}]
`}); err != nil {
		t.Fatal(err)
	}
	for i, status := range []string{"done", "waiting", "done"} {
		n, err := a.store.Note(t.Context(), "A.md")
		if err != nil {
			t.Fatal(err)
		}
		res, err := canvasEdit(a, t.Context(), index.EditRequest{Path: n.Path, ExpectedHash: n.ContentHash, Content: new("---\nstatus: " + status + "\n---\n# A")})
		if err != nil || (len(res.WorkflowActions) > 0) != (i == 0) {
			t.Fatal(i, res, err)
		}
	}
}

func TestWorkflowCLICreate(t *testing.T) {
	cache, root := t.TempDir(), t.TempDir()
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(key, cache)
	}
	if err := os.Mkdir(filepath.Join(root, ".leaf"), 0700); err != nil {
		t.Fatal(err)
	}
	writeLibraryFile(t, root, "schema.yaml", "properties: {priority: {type: integer}}")
	writeLibraryFile(t, root, index.WorkflowsFilename, `workflows:
  - id: initialize
    trigger: {type: created, entity: note}
    actions: [{type: set_property, field: priority, value: "1"}]
`)
	if err := runWorkflow([]string{"new", "--root", root, "Work.md"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "Work.md"))
	if err != nil || !bytes.Contains(raw, []byte("priority: 1")) {
		t.Fatal(string(raw), err)
	}
}

func TestWorkflowMCPTools(t *testing.T) {
	h := testLibrary(t, map[string]string{
		"schema.yaml": "properties: {status: {type: enum, values: [open, done]}}",
		"A.md":        "---\nstatus: open\n---\n# A\n",
	}, "", false)
	client, _ := subscribeDynamicMCP(t, h)
	call := func(name string, args map[string]any, out any) {
		t.Helper()
		res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: err=%v res=%+v", name, err, res)
		}
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	var view index.WorkflowView
	call("inspect_workflows", map[string]any{}, &view)
	if view.Error != "" || len(view.Workflows) != 0 {
		t.Fatal(view)
	}
	const raw = `workflows:
  - id: review-done
    trigger: {entity: note, to: done}
    actions: [{type: agent_prompt, prompt: "Summarize {{title}}"}]
`
	call("save_workflows", map[string]any{"yaml": raw, "expected_hash": view.ContentHash}, &view)
	if len(view.Workflows) != 1 || view.Workflows[0].ID != "review-done" {
		t.Fatal(view)
	}
	var plan workflow.WorkflowPlan
	call("simulate_workflow", map[string]any{"path": "A.md", "to": "done"}, &plan)
	if len(plan.Matched) != 1 || len(plan.Actions) != 1 || plan.Actions[0].Action.Prompt != "Summarize A" {
		t.Fatal(plan)
	}
}

func TestScheduledWorkflowTickAndAgentRunner(t *testing.T) {
	h := testLibrary(t, map[string]string{
		"schema.yaml": "properties: {status: {type: string}}",
		"A.md":        "# A\n",
	}, "", false)
	a := h.current
	var calls []workflow.WorkflowAction
	var emitTrace func(status, output, errMsg string, done bool)
	a.store.SetWorkflowAgentRunner(func(_ context.Context, _ string, _ workflow.EntityChange, action workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
		calls = append(calls, action)
		return index.WorkflowAgentResult{
			Terminal: "workspace/wf-dispatch-1",
			Track: func(update func(status, output, errMsg string, done bool)) {
				emitTrace = update
			},
		}, nil
	})
	const raw = `workflows:
  - id: morning-sync
    name: 早间汇总
    trigger: {type: schedule, cron: "30 9 * * *"}
    actions:
      - id: dispatch
        type: agent_prompt
        machine: workspace
        agent: claude
        cwd: /data/project
        prompt: "汇总 {{date}} {{time}} 进展"
`
	if _, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: raw}); err != nil {
		t.Fatal(err)
	}
	sim, err := simulateWorkflow(a, t.Context(), index.WorkflowSimulation{Type: "schedule", WorkflowID: "morning-sync"})
	if err != nil || len(sim.Matched) != 1 || len(sim.Actions) != 1 || sim.Actions[0].Target != "workspace · claude" || len(calls) != 0 {
		t.Fatalf("unexpected simulation: sim=%+v err=%v calls=%d", sim, err, len(calls))
	}
	lastFired := map[string]int64{}
	at := time.Date(2026, 12, 15, 9, 30, 12, 0, time.Local)
	a.tickWorkflowSchedules(at, lastFired)
	a.tickWorkflowSchedules(at.Add(20*time.Second), lastFired) // Same minute must not double-fire
	if len(calls) != 1 || calls[0].Machine != "workspace" || calls[0].Agent != "claude" || calls[0].Cwd != "/data/project" {
		t.Fatalf("unexpected calls: %+v", calls)
	}
	view, err := a.store.Workflows(a.root)
	if err != nil || len(view.Recent) != 1 || view.Recent[0].Status != "running" || view.Recent[0].Terminal != "workspace/wf-dispatch-1" || view.Recent[0].Target != "workspace · claude" {
		t.Fatalf("unexpected running activity: %+v %v", view.Recent, err)
	}
	if len(view.Scheduled) != 1 || view.Scheduled[0].LastStatus != "running" {
		t.Fatalf("unexpected running scheduled list: %+v", view.Scheduled)
	}
	if emitTrace == nil {
		t.Fatal("expected trace tracker callback to be registered")
	}
	emitTrace("running", "checking PR #1670...", "", false)
	view, _ = a.store.Workflows(a.root)
	if view.Recent[0].Output != "checking PR #1670..." || view.Recent[0].Status != "running" {
		t.Fatalf("unexpected streaming output: %+v", view.Recent[0])
	}
	emitTrace("applied", "checking PR #1670...\nall clean", "", true)
	view, err = a.store.Workflows(a.root)
	if err != nil || view.Recent[0].Status != "applied" || view.Recent[0].FinishedAt == "" || view.Recent[0].Output != "checking PR #1670...\nall clean" {
		t.Fatalf("unexpected finished activity: %+v %v", view.Recent, err)
	}
	if len(view.Scheduled) != 1 || view.Scheduled[0].WorkflowID != "morning-sync" || view.Scheduled[0].NextRun == "" || view.Scheduled[0].LastStatus != "applied" || view.Scheduled[0].Target != "workspace · claude" {
		t.Fatalf("unexpected scheduled list: %+v", view.Scheduled)
	}
	n1 := workflowTerminalName("gemini-pr-check", at)
	n2 := workflowTerminalName("gemini-pr-check", at)
	if n1 == n2 || !strings.HasPrefix(n1, "wf-gemini-pr-check-") {
		t.Fatalf("expected unique sanitized terminal names, got %q and %q", n1, n2)
	}
	if got := applyPermissionArgs("agy", "yolo", nil); len(got) != 1 || got[0] != "--dangerously-skip-permissions" {
		t.Fatalf("unexpected agy yolo args: %v", got)
	}
	if got := applyPermissionArgs("codex", "yolo", nil); len(got) != 1 || got[0] != "--dangerously-bypass-approvals-and-sandbox" {
		t.Fatalf("unexpected codex yolo args: %v", got)
	}
	if got := applyPermissionArgs("agy", "ask", nil); len(got) != 0 {
		t.Fatalf("expected no yolo args in ask mode: %v", got)
	}
	if got := applyModelArgs("agy", "gemini-4-neon-high", nil); len(got) != 2 || got[0] != "--model" || got[1] != "gemini-4-neon-high" {
		t.Fatalf("unexpected agy model args: %v", got)
	}
	if got := applyModelArgs("codex", "gpt-5.4", nil); len(got) != 2 || got[0] != "--model" || got[1] != "gpt-5.4" {
		t.Fatalf("unexpected codex model args: %v", got)
	}
	if got := applyModelArgs("claude", "sonnet", []string{"--model", "opus"}); len(got) != 2 || got[1] != "opus" {
		t.Fatalf("expected existing --model flag to be preserved: %v", got)
	}
	if got := applyModelArgs("codex", "gpt-5.4", []string{"-m", "o3"}); len(got) != 2 || got[1] != "o3" {
		t.Fatalf("expected existing -m flag to be preserved: %v", got)
	}
	// Verify SkipNext marks the upcoming slot as skipped and suppresses the scheduler on that minute.
	nextAt := at.Truncate(time.Minute).AddDate(0, 0, 1)
	a.store.SkipScheduledRun("morning-sync", nextAt)
	prevCalls := len(calls)
	a.tickWorkflowSchedules(nextAt, lastFired)
	a.tickWorkflowSchedules(nextAt.Add(15*time.Second), lastFired)
	if len(calls) != prevCalls {
		t.Fatalf("expected skipped minute to suppress firing, got %d calls", len(calls))
	}
	a.tickWorkflowSchedules(nextAt.AddDate(0, 0, 1), lastFired)
	if len(calls) != prevCalls+1 {
		t.Fatalf("expected next day's run to fire once, got %d calls", len(calls))
	}
}
