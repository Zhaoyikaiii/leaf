package wuwei

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"wuwei.local/app/internal/acp"
	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/workflow"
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
			req.Header.Set("X-Wuwei-Request", "1")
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
	var status map[string]any
	call("GET", "status", nil, false, 200, &status)
	if status["has_workflows"] != false {
		t.Fatalf("unexpected workflows in a new vault: %v", status)
	}
	var view index.WorkflowView
	call("GET", "workflows", nil, false, 200, &view)
	if view.Error != "" || len(view.Workflows) != 0 {
		t.Fatal(view)
	}
	run := WorkflowRunRequest{Root: h.current.root, WorkflowID: "missing"}
	call("POST", "workflows/run", run, true, 400, nil)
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
	call("GET", "status", nil, false, 200, &status)
	if status["has_workflows"] != true {
		t.Fatalf("saved workflows missing from vault status: %v", status)
	}
	call("PUT", "workflows", save, true, 409, nil)
	if view.YAML != raw || len(view.Workflows) != 1 {
		t.Fatal(view)
	}
	var problem struct{ Error string }
	call("POST", "workflows/run", run, true, 400, &problem)
	if !strings.Contains(problem.Error, "unknown scheduled workflow") || !strings.Contains(problem.Error, run.WorkflowID) {
		t.Fatalf("missing workflow diagnostic: %q", problem.Error)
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
	review := WorkflowReviewRequest{Root: "stale", CausationID: view.Recent[0].CausationID, Acknowledged: true}
	call("POST", "workflows/review", review, true, 400, nil)
	review.Root = h.current.root
	thread := index.WorkflowFollowUpRequest{Root: review.Root, CausationID: review.CausationID}
	call("POST", "workflows/follow-up", thread, false, 403, nil)
	var stored index.WorkflowFollowUpState
	call("POST", "workflows/follow-up", thread, true, 200, &stored)
	if stored.ContentHash != "" || stored.Content != "" {
		t.Fatal(stored)
	}
	thread.Content = `{"version":1,"runId":"` + review.CausationID + `","threads":[]}`
	call("POST", "workflows/follow-up", thread, true, 200, &stored)
	if stored.ContentHash == "" {
		t.Fatal("missing follow-up revision")
	}
	thread.Content += " "
	call("POST", "workflows/follow-up", thread, true, 409, nil)
	thread.Root = "stale"
	call("POST", "workflows/follow-up", thread, true, 400, nil)
	call("POST", "workflows/review", review, false, 403, nil)
	call("POST", "workflows/review", review, true, 200, &view)
	if len(view.Recent) != 1 || !view.Recent[0].Acknowledged || view.YAML != raw {
		t.Fatal(view)
	}
	review.CausationIDs = []string{review.CausationID}
	review.Acknowledged = false
	call("POST", "workflows/review", review, true, 400, nil)
	review.CausationID = ""
	// A false acknowledgement is omitted from JSON. Decode into a fresh view.
	var reopened index.WorkflowView
	call("POST", "workflows/review", review, true, 200, &reopened)
	if len(reopened.Recent) != 1 || reopened.Recent[0].Acknowledged {
		t.Fatal(reopened)
	}
	if err := os.WriteFile(filepath.Join(h.current.root, index.WorkflowsFilename), []byte("bad: true"), 0600); err != nil {
		t.Fatal(err)
	}
	call("GET", "workflows", nil, false, 200, &view)
	if view.Error == "" {
		t.Fatal(view)
	}
	call("POST", "workflows/run", run, true, 400, &problem)
	if !strings.Contains(problem.Error, view.Error) {
		t.Fatalf("invalid configuration: got %q, want %q", problem.Error, view.Error)
	}
}

const disabledAgentSchedule = `workflows:
  - id: check
    enabled: false
    trigger: {type: schedule, cron: "0 10 * * *"}
    actions: [{id: inspect, type: agent_prompt, agent: claude, prompt: inspect}]
`

func TestWorkflowPauseHTTP(t *testing.T) {
	h := testLibrary(t, nil, "", false)
	a := h.current
	handler := h.handler("4317", "")
	if _, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: disabledAgentSchedule}); err != nil {
		t.Fatal(err)
	}
	var update func(string, string, string, bool)
	var controlErr error
	var calls int
	a.store.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
		return index.WorkflowAgentResult{
			Track: func(fn func(string, string, string, bool)) { update = fn },
			SetPaused: func(ctx context.Context, paused bool) error {
				calls++
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 12*time.Second {
					t.Errorf("missing pause deadline: %v", deadline)
				}
				if controlErr != nil {
					return controlErr
				}
				if !paused {
					t.Error("expected a pause")
				}
				update("paused", "", "", false)
				return nil
			},
		}, nil
	})
	plan, err := a.store.RunWorkflowNow(t.Context(), a.root, "check", time.Now())
	if err != nil || len(plan.Actions) != 1 || update == nil {
		t.Fatal(plan, err)
	}
	rec := plan.Actions[0]
	req := WorkflowPauseRequest{Root: a.root, WorkflowID: rec.WorkflowID, CausationID: rec.CausationID, RecordID: rec.ID, Paused: true}
	pause := func(body any, authorized bool, want int) []byte {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1:4317/api/workflows/pause", bytes.NewReader(raw))
		if authorized {
			r.Header.Set("X-Wuwei-Request", "1")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("pause returned %d, want %d: %s", w.Code, want, w.Body)
		}
		return w.Body.Bytes()
	}
	pause(req, false, 403)
	stale := req
	stale.Root = "stale"
	pause(stale, true, 400)
	pause(struct {
		WorkflowPauseRequest
		Terminal string `json:"terminal"`
	}{req, "other"}, true, 400)
	if calls != 0 {
		t.Fatalf("%d invalid requests reached the agent", calls)
	}
	controlErr = errors.New("workflow run has ended")
	var problem struct{ Error string }
	if err := json.Unmarshal(pause(req, true, 400), &problem); err != nil || !strings.Contains(problem.Error, controlErr.Error()) {
		t.Fatalf("missing state conflict: %+v, %v", problem, err)
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		controlErr = err
		pause(req, true, 408)
	}
	controlErr = nil
	var view index.WorkflowView
	if err := json.Unmarshal(pause(req, true, 200), &view); err != nil || len(view.Recent) != 1 || view.Recent[0].Status != "paused" {
		t.Fatal(view, err)
	}
	update("stopped", "", "", true)
	pause(req, true, 400)
	if calls != 4 {
		t.Fatalf("unexpected control calls: %d", calls)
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
	if err := os.Mkdir(filepath.Join(root, ".wuwei"), 0700); err != nil {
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

func TestWorkflowAgentCommand(t *testing.T) {
	cfg := acp.Config{Providers: map[string]acp.ProviderConfig{
		"herdr:custom": {Command: "/opt/agent", Args: []string{"--trusted"}},
		"alias":        {Command: `C:\tools\agent.exe`},
		"herdr:empty":  {Command: " ", Args: []string{"arg"}},
		"herdr:codex":  {Args: []string{"--profile", "work"}},
	}}
	for _, agent := range []string{"", "cmd.exe", "/bin/sh", "evil", "herdr:evil", "herdr:/bin/sh", `..\codex`, "codex.exe", "codex --help", "agy;echo bad", "empty"} {
		if cmd, _, err := workflowAgentCommand(cfg, agent); !errors.Is(err, index.ErrInvalidEdit) || cmd != "" || !strings.Contains(err.Error(), "unsupported workflow agent") {
			t.Errorf("agent %q resolved to %q, error %v", agent, cmd, err)
		}
	}
	for agent, want := range map[string]string{
		"codex": "codex", "herdr:agy": "agy", "HERDR:ClAuDe": "claude", "ANTIGRAVITY": "antigravity",
		"Gemini": "gemini", "opencode": "opencode", "custom": "/opt/agent", "herdr:custom": "/opt/agent", "alias": `C:\tools\agent.exe`,
	} {
		cmd, args, err := workflowAgentCommand(cfg, agent)
		if err != nil || cmd != want {
			t.Errorf("agent %q resolved to %q, want %q, error %v", agent, cmd, want, err)
		}
		if want == "/opt/agent" && !slices.Equal(args, []string{"--trusted"}) || want == "codex" && !slices.Equal(args, []string{"--profile", "work"}) {
			t.Errorf("lost configured arguments for %q: %q", agent, args)
		}
	}
}

func TestWorkflowAgentProviderAndPromptFlags(t *testing.T) {
	for _, tc := range []struct {
		agent, cmd string
		args, want []string
	}{
		{"custom", `C:\custom\codex.exe`, nil, []string{"--dangerously-bypass-approvals-and-sandbox", "--"}},
		{"herdr:codex", "/opt/bin/wrapper", []string{"--full-auto"}, []string{"--full-auto", "--"}},
		{"herdr:gemini", "/opt/bin/wrapper", nil, []string{"--yolo", "-i"}},
		{"custom", `C:\custom\AGY.EXE`, nil, []string{"--dangerously-skip-permissions", "-i"}},
		{"claude", "/opt/bin/claude", []string{"--print"}, []string{"--print", "--dangerously-skip-permissions", "--"}},
		{"gemini", "gemini", []string{"--prompt"}, []string{"--yolo", "--prompt"}},
		{"gemini", "gemini", []string{"-i"}, []string{"--yolo", "-i"}},
		{"codex", "codex", []string{"--", "data"}, []string{"--dangerously-bypass-approvals-and-sandbox", "--", "data"}},
	} {
		cfg := acp.Config{Providers: map[string]acp.ProviderConfig{tc.agent: {Command: tc.cmd, Args: tc.args}}}
		cmd, args, err := workflowAgentCommand(cfg, tc.agent)
		if err != nil || cmd != tc.cmd {
			t.Fatal(cmd, err)
		}
		got, err := workflowAgentArgs(cmd, args, workflow.WorkflowAction{Agent: tc.agent, Permission: "yolo", Prompt: " \n--help"})
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q (%q): got %q, %v, want %q", tc.agent, cmd, got, err, tc.want)
		}
	}
	args, err := workflowAgentArgs("gemini", []string{"-i"}, workflow.WorkflowAction{Model: "org/v1", Prompt: "-x"})
	if err != nil || !slices.Equal(args, []string{"--model", "org/v1", "-i"}) {
		t.Fatalf("model separated the prompt from its flag: %q, %v", args, err)
	}
}

func TestWorkflowModelValidationOnSave(t *testing.T) {
	var s index.Store
	root := t.TempDir()
	for _, model := range []string{"my model", " ", "-m", strings.Repeat("x", 129)} {
		raw := strings.Replace(disabledAgentSchedule, "agent: claude", fmt.Sprintf("agent: claude, model: %q", model), 1)
		if _, err := s.SaveWorkflows(root, index.WorkflowSave{YAML: raw}); !errors.Is(err, index.ErrInvalidEdit) || !strings.Contains(err.Error(), "model") {
			t.Errorf("expected invalid model %q to fail config validation, got %v", model, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, index.WorkflowsFilename)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid config reached disk: %v", err)
	}
}

func TestWorkflowModelArgs(t *testing.T) {
	for _, tc := range []struct {
		base, model string
		args, want  []string
	}{
		{"agy", "gemini-4-neon-high", nil, []string{"--model", "gemini-4-neon-high"}},
		{"codex", "gpt-5.4", nil, []string{"--model", "gpt-5.4"}},
		{"claude", "sonnet", []string{"--model", "opus"}, []string{"--model", "opus"}},
		{"codex", "gpt-5.4", []string{"-m", "o3"}, []string{"-m", "o3"}},
		{"custom", "new", []string{"--model=old", "--"}, []string{"--model=old", "--"}},
		{"custom", "org/model:v1@x+y_z", []string{"arg", "--", "--model", "payload"}, []string{"arg", "--model", "org/model:v1@x+y_z", "--", "--model", "payload"}},
		{"codex", "next", []string{"--", "-m"}, []string{"--model", "next", "--", "-m"}},
		{"agy", "", []string{"--"}, []string{"--"}},
	} {
		if got, err := applyModelArgs(tc.base, tc.model, tc.args); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("model %q: got %q, %v, want %q", tc.model, got, err, tc.want)
		}
	}
	for _, model := range []string{"-x", "a b", "x\ny", "a;echo", "模型", strings.Repeat("a", 129)} {
		for _, args := range [][]string{nil, {"--model=old"}} {
			if _, err := applyModelArgs("codex", model, args); !errors.Is(err, index.ErrInvalidEdit) {
				t.Errorf("accepted model %q with args %q: %v", model, args, err)
			}
		}
	}
}

func TestWorkflowSkipNextOnRunError(t *testing.T) {
	store, err := index.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	a := &application{ctx: t.Context(), root: t.TempDir(), store: store}
	raw := strings.Replace(disabledAgentSchedule, "enabled: false", "enabled: true", 1)
	view, err := store.SaveWorkflows(a.root, index.WorkflowSave{YAML: raw})
	if err != nil || len(view.Scheduled) != 1 || view.Scheduled[0].NextRun == "" {
		t.Fatal(view.Scheduled, err)
	}
	// The schedule is readable, but RunWorkflowNow cannot load the graph.
	reader, _ := store.Databases()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	req := WorkflowRunRequest{Root: a.root, WorkflowID: "check", SkipNext: true}
	if _, err := runScheduledWorkflow(a, t.Context(), req); err == nil {
		t.Fatal("expected a graph read error")
	}
	var peer index.Store
	if view, err := peer.Workflows(a.root); err != nil || len(view.Scheduled) != 1 || view.Scheduled[0].SkippedRun != "" {
		t.Fatalf("failed run persisted a skip: %+v, %v", view.Scheduled, err)
	}
}

func TestWorkflowSkipPersistenceErrors(t *testing.T) {
	for _, stage := range []string{"reserve", "commit"} {
		t.Run(stage, func(t *testing.T) {
			a := testLibrary(t, nil, "", false).current
			raw := strings.Replace(disabledAgentSchedule, "enabled: false", "enabled: true", 1)
			view, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: raw})
			if err != nil || len(view.Scheduled) != 1 {
				t.Fatal(view, err)
			}
			job := view.Scheduled[0]
			at, err := time.Parse(time.RFC3339, job.NextRun)
			if err != nil {
				t.Fatal(err)
			}
			lock := filepath.Join(a.root, ".wuwei", ".workflow-state.lock")
			blockWrites := func() {
				if err := os.Remove(lock); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				if err := os.Mkdir(lock, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "reserve" {
				blockWrites()
			}
			called := false
			a.store.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
				called = true
				blockWrites()
				return index.WorkflowAgentResult{}, nil
			})
			plan, err := runScheduledWorkflow(a, t.Context(), WorkflowRunRequest{WorkflowID: job.WorkflowID, SkipNext: true})
			if err == nil || called != (stage == "commit") || called != (len(plan.Actions) == 1) {
				t.Fatalf("stage=%s, called=%t, plan=%+v, err=%v", stage, called, plan, err)
			}
			if err := os.Remove(lock); err != nil {
				t.Fatal(err)
			}
			var peer index.Store
			if peer.ClaimScheduledRun(a.root, job.WorkflowID, job.Cron, at.Unix()) == called {
				t.Fatalf("wrong peer claim after %s failure", stage)
			}
		})
	}
}

func TestWorkflowSkipNextRequiresSuccessfulDispatch(t *testing.T) {
	h := testLibrary(t, nil, "", false)
	a := h.current
	raw := strings.Replace(disabledAgentSchedule, "enabled: false", "enabled: true", 1)
	if _, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: raw}); err != nil {
		t.Fatal(err)
	}
	req := WorkflowRunRequest{Root: a.root, WorkflowID: "check", SkipNext: true}
	for _, outcome := range []string{"failed", "cancelled", "success"} {
		ctx, cancel := context.WithCancel(t.Context())
		a.store.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
			switch outcome {
			case "failed":
				return index.WorkflowAgentResult{}, errors.New("dispatch failed")
			case "cancelled":
				cancel()
				return index.WorkflowAgentResult{}, ctx.Err()
			}
			return index.WorkflowAgentResult{}, nil
		})
		plan, err := runScheduledWorkflow(a, ctx, req)
		cancel()
		if err != nil || len(plan.Actions) != 1 || (plan.Actions[0].Status == "failed") != (outcome != "success") {
			t.Fatalf("%s: %+v, %v", outcome, plan, err)
		}
		var reopened index.Store
		for _, store := range []*index.Store{a.store, &reopened} {
			view, err := store.Workflows(a.root)
			if err != nil || len(view.Scheduled) != 1 || (view.Scheduled[0].SkippedRun != "") != (outcome == "success") {
				t.Fatalf("%s: unexpected skip state %+v, %v", outcome, view.Scheduled, err)
			}
		}
	}
}

func TestWorkflowSkipNextHTTPDispatch(t *testing.T) {
	for _, outcome := range []string{"already claimed", "cancelled after dispatch", "uncertain delivery"} {
		t.Run(outcome, func(t *testing.T) {
			h := testLibrary(t, nil, "", false)
			a := h.current
			at := time.Now().Truncate(time.Minute).Add(5 * time.Minute)
			cron := fmt.Sprintf("%d %d * * *", at.Minute(), at.Hour())
			raw := strings.NewReplacer("enabled: false", "enabled: true", "0 10 * * *", cron).Replace(disabledAgentSchedule)
			if _, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: raw}); err != nil {
				t.Fatal(err)
			}
			var peer index.Store
			if outcome == "already claimed" && !peer.ClaimScheduledRun(a.root, "check", cron, at.Unix()) {
				t.Fatal("peer did not claim the selected minute")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			a.store.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
				calls++
				if outcome == "uncertain delivery" {
					cancel()
					return index.WorkflowAgentResult{}, errors.Join(ctx.Err(), acp.ErrWorkflowDispatchUncertain)
				}
				return index.WorkflowAgentResult{
					Terminal:     "workspace/manual",
					TrackContext: a.ctx,
					// Tracking starts after the runner succeeds, just before the initial trace save.
					Track: func(func(string, string, string, bool)) { cancel() },
				}, nil
			})
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:4317/api/workflows/run",
				strings.NewReader(`{"workflow_id":"check","skip_next":true}`))
			req.Header.Set("X-Wuwei-Request", "1")
			w := httptest.NewRecorder()
			h.handler("4317", "").ServeHTTP(w, req)
			if outcome == "already claimed" {
				if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "already claimed") || calls != 0 {
					t.Fatalf("late manual dispatch: HTTP %d, calls=%d, body=%s", w.Code, calls, w.Body)
				}
				return
			}
			var plan workflow.WorkflowPlan
			if w.Code != http.StatusOK || ctx.Err() == nil || json.Unmarshal(w.Body.Bytes(), &plan) != nil ||
				len(plan.Actions) != 1 || !workflowMayHaveDispatched(plan, nil) {
				t.Fatalf("lost dispatch on cancellation: HTTP %d, body=%s", w.Code, w.Body)
			}
			data, err := os.ReadFile(filepath.Join(a.root, index.WorkflowRunsFilename))
			if err != nil {
				t.Fatal(err)
			}
			var state struct {
				Skipped map[string][]time.Time `json:"skipped"`
				Pending map[string][]time.Time `json:"pending_skips"`
			}
			if err := json.Unmarshal(data, &state); err != nil || len(state.Pending) != 0 ||
				len(state.Skipped["check"]) != 1 || !state.Skipped["check"][0].Equal(at) {
				t.Fatalf("skip was not committed: %+v, %v", state, err)
			}
			a.tickWorkflowSchedules(at, map[string]int64{})
			if calls != 1 || peer.ClaimScheduledRun(a.root, "check", cron, at.Unix()) {
				t.Fatalf("tick replayed the manual dispatch or left the slot unclaimed: calls=%d", calls)
			}
		})
	}
}

func TestWorkflowSkipNextAtMinuteBoundary(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%t", fail), func(t *testing.T) {
			a := testLibrary(t, nil, "", false).current
			at := time.Now().Truncate(time.Minute).Add(5 * time.Minute)
			raw := strings.NewReplacer("enabled: false", "enabled: true", "0 10 * * *", fmt.Sprintf("%d %d * * *", at.Minute(), at.Hour())).Replace(disabledAgentSchedule)
			if _, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: raw}); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			started, release := make(chan struct{}), make(chan struct{})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			a.store.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
				if calls.Add(1) == 1 {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
						return index.WorkflowAgentResult{}, ctx.Err()
					}
					if fail {
						return index.WorkflowAgentResult{}, errors.New("manual dispatch failed")
					}
				}
				return index.WorkflowAgentResult{}, nil
			})
			manual := make(chan error, 1)
			go func() {
				_, err := runScheduledWorkflow(a, ctx, WorkflowRunRequest{WorkflowID: "check", SkipNext: true})
				manual <- err
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("manual dispatch never started")
			}
			ticked := make(chan struct{})
			go func() {
				a.tickWorkflowSchedules(at, map[string]int64{})
				close(ticked)
			}()
			select {
			case <-ticked:
				t.Error("tick did not wait for the manual dispatch")
			case <-time.After(50 * time.Millisecond):
			}
			close(release)
			if err := <-manual; err != nil {
				t.Fatal(err)
			}
			select {
			case <-ticked:
			case <-ctx.Done():
				t.Fatal("tick remained blocked after dispatch")
			}
			// A fresh in-memory scheduler cache must honor the durable claim.
			a.tickWorkflowSchedules(at.Add(10*time.Second), map[string]int64{})
			want := int32(1)
			if fail {
				want++
			}
			if got := calls.Load(); got != want {
				t.Fatalf("got %d dispatches, want %d", got, want)
			}
		})
	}
}

const simultaneousSchedules = `workflows:
  - id: first
    trigger: {type: schedule, cron: "* * * * *"}
    actions: [{type: agent_prompt, agent: codex, prompt: first}]
  - id: second
    trigger: {type: schedule, cron: "* * * * *"}
    actions: [{type: agent_prompt, agent: codex, prompt: second}]
`

func TestCancelledWorkflowSchedulerClaims(t *testing.T) {
	for _, stage := range []string{"before tick", "dispatch cancelled", "first dispatched", "uncertain delivery", "uncertain action"} {
		t.Run(stage, func(t *testing.T) {
			a := testLibrary(t, nil, "", false).current
			if _, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: simultaneousSchedules}); err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local)
			var calls []string
			a.store.SetWorkflowAgentRunner(func(ctx context.Context, _ string, e workflow.EntityChange, _ workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
				calls = append(calls, e.WorkflowID)
				a.cancel()
				switch stage {
				case "dispatch cancelled":
					return index.WorkflowAgentResult{}, ctx.Err()
				case "uncertain delivery":
					return index.WorkflowAgentResult{}, errors.Join(ctx.Err(), acp.ErrWorkflowDispatchUncertain)
				case "uncertain action":
					return index.WorkflowAgentResult{}, fmt.Errorf("%w: %s", ctx.Err(), acp.ErrWorkflowDispatchUncertain)
				}
				return index.WorkflowAgentResult{}, nil
			})
			if stage == "before tick" {
				a.cancel()
			}
			cache := map[string]int64{}
			a.tickWorkflowSchedules(at, cache)
			if (stage == "before tick" && len(calls) != 0) || (stage != "before tick" && !slices.Equal(calls, []string{"first"})) {
				t.Fatalf("unexpected dispatches: %v", calls)
			}
			var reopened index.Store
			for _, id := range []string{"first", "second"} {
				wantClaimed := id == "first" && (stage == "first dispatched" || stage == "uncertain delivery" || stage == "uncertain action")
				_, cached := cache[id+"\x00* * * * *"]
				if cached != wantClaimed || reopened.ClaimScheduledRun(a.root, id, "* * * * *", at.Unix()) == wantClaimed {
					t.Fatalf("wrong durable or local claim for %q after %s: %v", id, stage, cache)
				}
			}
		})
	}
}

func TestWorkflowTickRevalidatesCronBeforeDispatch(t *testing.T) {
	for _, edit := range []string{"cron", "disable"} {
		t.Run(edit, func(t *testing.T) {
			a := testLibrary(t, nil, "", false).current
			save := func(raw string) {
				t.Helper()
				if _, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: raw}); err != nil {
					t.Fatal(err)
				}
			}
			save(simultaneousSchedules)
			var calls []string
			a.store.SetWorkflowAgentRunner(func(_ context.Context, _ string, e workflow.EntityChange, action workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
				calls = append(calls, action.Prompt)
				if e.WorkflowID == "first" {
					// The tick read both rules, but has not dispatched the second.
					raw := strings.Replace(simultaneousSchedules, "prompt: second", "prompt: changed", 1)
					if edit == "cron" {
						raw = strings.Replace(raw, "id: second\n    trigger: {type: schedule, cron: \"* * * * *\"}", "id: second\n    trigger: {type: schedule, cron: \"1 * * * *\"}", 1)
					} else {
						raw = strings.Replace(raw, "id: second", "id: second\n    enabled: false", 1)
					}
					save(raw)
				}
				return index.WorkflowAgentResult{}, nil
			})
			at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local)
			cache := map[string]int64{}
			a.tickWorkflowSchedules(at, cache)
			if !slices.Equal(calls, []string{"first"}) {
				t.Fatalf("stale tick executed edited actions: %v", calls)
			}
			save(simultaneousSchedules)
			a.tickWorkflowSchedules(at.Add(15*time.Second), cache)
			if !slices.Equal(calls, []string{"first", "second"}) {
				t.Fatalf("aborted dispatch retained the original claim: %v", calls)
			}
		})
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

func TestWorkflowScheduleAndRunPauseAreIndependent(t *testing.T) {
	h := testLibrary(t, map[string]string{"A.md": "# A\n"}, "", false)
	a := h.current
	ctx := t.Context()
	const raw = disabledAgentSchedule
	var calls int
	var update func(string, string, string, bool)
	a.store.SetWorkflowAgentRunner(func(context.Context, string, workflow.EntityChange, workflow.WorkflowAction) (index.WorkflowAgentResult, error) {
		calls++
		return index.WorkflowAgentResult{
			Terminal: "workspace/test",
			Track:    func(fn func(string, string, string, bool)) { update = fn },
			SetPaused: func(_ context.Context, paused bool) error {
				if paused {
					update("paused", "", "", false)
				} else {
					update("running", "", "", false)
				}
				return nil
			},
		}, nil
	})
	view, err := a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: raw})
	if err != nil || len(view.Scheduled) != 1 || view.Scheduled[0].NextRun != "" {
		t.Fatalf("paused schedule: %+v, %v", view.Scheduled, err)
	}
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	a.tickWorkflowSchedules(at, map[string]int64{})
	if calls != 0 {
		t.Fatal("paused schedule fired")
	}
	plan, err := runScheduledWorkflow(a, ctx, WorkflowRunRequest{Root: a.root, WorkflowID: "check", SkipNext: true})
	if err != nil || calls != 1 || len(plan.Actions) != 1 || plan.Actions[0].Trigger != "manual: check" {
		t.Fatalf("manual run: %+v, %v, calls=%d", plan, err, calls)
	}
	rec := plan.Actions[0]
	req := WorkflowPauseRequest{Root: a.root, WorkflowID: "check", CausationID: rec.CausationID, RecordID: rec.ID, Paused: true}
	view, err = setWorkflowPaused(a, ctx, req)
	if err != nil || view.Scheduled[0].Enabled || view.Recent[0].Status != "paused" {
		t.Fatalf("pause run: %+v, %v", view, err)
	}
	view, err = a.store.SaveWorkflows(a.root, index.WorkflowSave{YAML: strings.Replace(raw, "enabled: false", "enabled: true", 1)})
	if err != nil || view.Scheduled[0].NextRun == "" || view.Scheduled[0].SkippedRun != "" || view.Recent[0].Status != "paused" || calls != 1 {
		t.Fatalf("start schedule: %+v, %v", view, err)
	}
	req.Paused = false
	view, err = setWorkflowPaused(a, ctx, req)
	if err != nil || !view.Scheduled[0].Enabled || view.Recent[0].Status != "running" || calls != 1 {
		t.Fatalf("resume run: %+v, %v", view, err)
	}
	update("applied", "complete", "", true)
	if _, err := setWorkflowPaused(a, ctx, req); err == nil {
		t.Fatal("completed run still accepted controls")
	}
	a.tickWorkflowSchedules(at.AddDate(0, 0, 1), map[string]int64{})
	if calls != 2 {
		t.Fatal("schedule did not resume")
	}
}
