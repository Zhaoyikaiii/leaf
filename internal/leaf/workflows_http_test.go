package leaf

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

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
