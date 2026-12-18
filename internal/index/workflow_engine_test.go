package index

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wuwei.local/app/internal/workflow"
)

const flowSchema = `lint: {enforce: true}
properties:
  priority: {type: integer, min: 1, max: 5}
entities:
  - entity: idea
    properties:
      status: {type: enum, values: [new, draft, done], transitions: {new: [draft], draft: [done], done: []}}
  - entity: task
    required_keys: [status, belongs_to]
    properties:
      status: {type: enum, values: [todo, done], default: todo}
relations:
  - {name: belongs_to, from: task, to: idea, is_hierarchy: true}
`

const flows = `max_depth: 5
workflows:
  - id: start
    name: Kickoff
    trigger: {entity: idea, from: new, to: draft}
    actions:
      - {id: create, type: scaffold, entity: task, relation: belongs_to, title: "Plan {{title}}", folder: tasks, properties: {priority: "4"}}
      - {id: review, type: agent_prompt, prompt: "Review {{path}}"}
    ui:
      positions: {trigger: {x: -2, y: 14.5}, create: {x: 210, y: 20}}
      edges: [{from: trigger, to: create}, {from: create, to: review}]
  - id: created
    trigger: {type: created, entity: task}
    actions: [{type: agent_prompt, prompt: "New {{title}}"}]
  - id: finish
    trigger: {entity: task, to: done}
    guard: {type: all_siblings, relation: belongs_to, value: done}
    actions: [{type: set_property, via: belongs_to, field: status, value: done}]
  - id: notify
    trigger: {entity: idea, to: done}
    actions: [{type: agent_prompt, prompt: "Completed {{title}}"}]
`

func TestWorkflowFile(t *testing.T) {
	s, root := fixture(t)
	v, err := s.Workflows(root)
	if err != nil || v.Error != "" || len(v.Workflows) != 0 {
		t.Fatal(v, err)
	}
	write(t, root, schemaFilename, flowSchema)
	v, err = s.SaveWorkflows(root, WorkflowSave{YAML: flows, ExpectedHash: v.ContentHash})
	if err != nil || v.Error != "" || v.YAML != flows || len(v.Workflows) != 4 {
		t.Fatal(v, err)
	}
	if _, err := s.SaveWorkflows(root, WorkflowSave{ExpectedHash: "stale", YAML: flows}); err == nil {
		t.Fatal("overwrote concurrent edit")
	}
	next, err := s.SaveWorkflows(root, WorkflowSave{MaxDepth: v.MaxDepth, Workflows: v.Workflows})
	if err != nil || !reflect.DeepEqual(next.Workflows, v.Workflows) {
		t.Fatal(next, err)
	}
	for _, bad := range []string{"workflows: null", "{}", "workflows: [", "workflow: []", "workflows: []\n---\nworkflows: []", strings.Replace(flows, "to: draft", "to: bogus", 1), strings.Replace(flows, "to: review", "to: create", 1), strings.Replace(flows, "folder: tasks", "folder: ../escape", 1), strings.Replace(flows, "via: belongs_to", "via: nope", 1), strings.Replace(flows, "id: finish", "id: start", 1)} {
		if _, err := s.SaveWorkflows(root, WorkflowSave{YAML: bad}); !errors.Is(err, ErrInvalidEdit) {
			t.Fatal(bad, err)
		}
	}
	got, _ := s.Workflows(root)
	if got.YAML != next.YAML {
		t.Fatal("invalid save changed disk")
	}
	write(t, root, WorkflowsFilename, "workflows: [")
	if v, _ := s.Workflows(root); v.Error == "" || v.YAML == "" {
		t.Fatal(v)
	}
	syncNow(t, s, root)
	if v, err := s.Workflows("../../examples/Workspace"); err != nil || v.Error != "" || len(v.Workflows) != 3 {
		t.Fatal(v, err)
	}
}

func TestWorkflowPropertyFields(t *testing.T) {
	s, err := compileSchema([]byte(`properties:
  status: {type: enum, values: [active]}
entities:
  - entity: task
    properties:
      status: {type: enum, values: [todo, done]}
relations:
  - {name: related, from: task}
`))
	if err != nil {
		t.Fatal(err)
	}
	const rule = `workflows:
  - id: check
    trigger: {entity: task, field: status, to: done}
    guard: {type: all_related, relation: related, value: active}
    actions: [{type: set_property, via: related, field: status, value: todo}]
`
	if _, err := s.parseWorkflows([]byte(rule)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(rule, "to: done", "to: active", 1),
		strings.Replace(rule, "value: active", "value: bogus", 1),
		strings.Replace(rule, "value: todo", "value: bogus", 1),
		strings.Replace(rule, "field: status", "field: related", 1),
		strings.Replace(rule, "field: status", "field: kind", 1),
		strings.Replace(rule, "via: related, field: status", "via: related, field: related", 1),
		strings.Replace(rule, "via: related, field: status", "via: related, field: kind", 1),
	} {
		if _, err := s.parseWorkflows([]byte(bad)); err == nil {
			t.Errorf("accepted invalid workflow:\n%s", bad)
		}
	}
}

func TestWorkflowActivityRetainsWholeTraces(t *testing.T) {
	var s Store
	s.activity.add("", 1, "A.md", "hash", []workflow.WorkflowRecord{{CausationID: "old"}})
	long := make([]workflow.WorkflowRecord, 101)
	for i := range long {
		long[i] = workflow.WorkflowRecord{CausationID: "long", ID: "s" + strconv.Itoa(i+1)}
	}
	s.activity.add("", 2, "A.md", "hash", long)
	if got := s.WorkflowResults(0, "A.md", "hash"); !reflect.DeepEqual(got, long) {
		t.Fatal("expected only the latest matching trace", len(got))
	}
	if s.WorkflowResults(2, "A.md", "hash") != nil || s.WorkflowResults(0, "A.md", "other") != nil {
		t.Fatal("returned an unrelated revision or hash")
	}
	for i := 3; i <= 51; i++ {
		s.activity.add("", int64(i), "B.md", "other", []workflow.WorkflowRecord{{CausationID: strconv.Itoa(i)}})
	}
	if got := s.activity.recent(); len(got) != len(long)+49 || !reflect.DeepEqual(got[:len(long)], long) || got[len(got)-1].CausationID != "51" {
		t.Fatal("expected all 101 spans followed by 49 newer traces", len(got))
	}
	s.activity.add("", 52, "B.md", "other", []workflow.WorkflowRecord{{CausationID: "52"}})
	if got := s.activity.recent(); len(got) != 50 || got[0].CausationID != "3" || s.WorkflowResults(0, "A.md", "hash") != nil {
		t.Fatal("oldest trace was not evicted in full")
	}
}

func TestWorkflowRunsPersistAndArchiveToEntity(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, `properties:
  status: {type: string}
  workflow_id: {type: string}
  execution_status: {type: string}
  created: {type: date}
entities:
  - entity: project
    match: {frontmatter: {key: kind, equals: project}}
relations:
  - {name: belongs_to, is_hierarchy: true}
`)
	write(t, root, "projects/alpha/README.md", "---\nkind: project\nstatus: active\n---\n\n# Alpha\n")
	write(t, root, WorkflowsFilename, `workflows:
  - id: alpha-check
    name: Alpha Check
    trigger:
      type: schedule
      cron: "0 */4 * * *"
    record:
      note: projects/alpha/README.md
      relation: belongs_to
    actions:
      - id: run-agent
        type: agent_prompt
        agent: agy
        prompt: "Inspect Alpha"
`)
	if err := s.Sync(ctx, root); err != nil {
		t.Fatal(err)
	}
	s.SetWorkflowAgentRunner(func(_ context.Context, _ string, _ workflow.EntityChange, _ workflow.WorkflowAction) (WorkflowAgentResult, error) {
		return WorkflowAgentResult{
			Terminal: "local/wf-alpha",
			Output:   "○ Thought for 2.0s\n● Ran 1 command (git status)\n\n结论：Alpha 巡检正常。",
		}, nil
	})
	if _, err := s.RunScheduledWorkflow(ctx, root, "alpha-check", time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	view, err := s.Workflows(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Recent) != 1 {
		t.Fatalf("expected 1 recent record, got %d", len(view.Recent))
	}
	notePath := view.Recent[0].NotePath
	if !strings.HasPrefix(notePath, "projects/alpha/runs/") || !strings.HasSuffix(notePath, "-alpha-check.md") {
		t.Fatalf("unexpected archived note path: %q", notePath)
	}
	rawNote, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(notePath)))
	if err != nil {
		t.Fatalf("expected archived run note on disk: %v", err)
	}
	if !strings.Contains(string(rawNote), "belongs_to:") || !strings.Contains(string(rawNote), "[[projects/alpha/README]]") || !strings.Contains(string(rawNote), "Alpha 巡检正常") {
		t.Fatalf("unexpected archived note contents:\n%s", string(rawNote))
	}

	// Mark next scheduled slot as skipped, then simulate app restart with a brand new Store.
	nextSlot := time.Now().Add(2 * time.Hour).Truncate(time.Minute)
	s.SkipScheduledRun("alpha-check", nextSlot)

	s2, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	view2, err := s2.Workflows(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(view2.Recent) != 1 || view2.Recent[0].WorkflowID != "alpha-check" || view2.Recent[0].NotePath != notePath {
		t.Fatalf("expected persisted run history after restart, got %+v", view2.Recent)
	}
	if !s2.ConsumeSkippedSchedule("alpha-check", nextSlot.Unix()) {
		t.Fatalf("expected skipped schedule %v to persist across restart", nextSlot)
	}
}

func TestCommittedWorkflowCascade(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, flowSchema)
	write(t, root, WorkflowsFilename, flows)
	idea := "\uFEFF---\r\nkind: idea\r\nstatus: new # keep\r\n---\r\n# Atlas\r\n"
	task := "---\nkind: task\nstatus: todo\nbelongs_to: '[[I]]'\n---\n# Other\n"
	write(t, root, "I.md", idea)
	write(t, root, "T.md", task)
	syncNow(t, s, root)
	records := func() []workflow.WorkflowRecord {
		t.Helper()
		v, err := s.Workflows(root)
		if err != nil || v.Error != "" {
			t.Fatal(v, err)
		}
		return v.Recent
	}
	draft := strings.Replace(idea, "new", "draft", 1)
	if issues, err := s.LintVault(ctx, root, LintRequest{Path: "I.md", Content: &draft}); err != nil || lintErrors(issues) != nil {
		t.Fatal(issues, err)
	}
	plan, err := s.SimulateWorkflow(ctx, root, WorkflowSimulation{Path: "I.md", To: "draft"})
	if err != nil || !slices.Equal(plan.Matched, []string{"start"}) || len(plan.Actions) != 2 || plan.Actions[0].Target != "tasks/Plan Atlas.md" {
		t.Fatal(plan, err)
	}
	if _, err := os.Stat(filepath.Join(root, "tasks")); !os.IsNotExist(err) || len(records()) != 0 {
		t.Fatal("import/lint/simulation triggered actions")
	}
	write(t, root, "I.md", strings.Replace(idea, "new", "done", 1))
	if err := s.Sync(ctx, root); err == nil || len(records()) != 0 {
		t.Fatal("rejected scan emitted events", err)
	}
	write(t, root, "I.md", draft)
	res, err := s.Reconcile(ctx, root, nil)
	if err != nil || !slices.Contains(res.Paths, "tasks/Plan Atlas.md") {
		t.Fatal(res, err, records())
	}
	r := records()
	if len(r) != 3 || r[0].Status != "applied" || r[1].Action.Prompt != "Review I.md" || r[2].Depth != 1 || r[2].CausationID != r[0].CausationID {
		t.Fatal(r)
	}
	create, review, created := r[0], r[1], r[2]
	if create.ID != "s1" || create.ParentID != "" || create.Trigger != "status: new → draft" ||
		review.ID != "s2" || review.ParentID != create.ID || review.Trigger != create.Trigger || review.Depth != 0 ||
		created.ID != "s3" || created.ParentID != create.ID || created.Trigger != "created" {
		t.Fatal(r)
	}
	n, err := s.Note(ctx, "tasks/Plan Atlas.md")
	if err != nil || !strings.Contains(n.Content, "[[/I.md]]") || n.Properties["status"] != "todo" || !strings.Contains(n.Content, "priority: 4") {
		t.Fatal(n, err)
	}
	write(t, root, "I.md", draft+"updated body")
	syncNow(t, s, root)
	if len(records()) != 3 {
		t.Fatal("body-only edit fired", records())
	}
	write(t, root, "T.md", strings.Replace(task, "todo", "done", 1))
	syncNow(t, s, root)
	if len(records()) != 3 {
		t.Fatal("other task is incomplete", records())
	}
	plan, err = s.SimulateWorkflow(ctx, root, WorkflowSimulation{Path: n.Path, To: "done"})
	if err != nil || !slices.Equal(plan.Matched, []string{"finish"}) || len(records()) != 3 {
		t.Fatal(plan, err)
	}
	body := strings.Replace(n.Content, "todo", "done", 1)
	if _, err := s.EditNote(ctx, root, EditRequest{Path: n.Path, ExpectedHash: n.ContentHash, Content: &body}); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	syncNow(t, s, root)
	r = records()
	if len(r) != 5 || r[3].Target != "I.md" || r[4].Action.Prompt != "Completed Atlas" || r[4].Depth != 1 || r[4].CausationID != r[3].CausationID {
		t.Fatal(r)
	}
	finish, notify := r[3], r[4]
	if finish.ID != "s1" || finish.ParentID != "" || finish.Trigger != "status: todo → done" || finish.CausationID == create.CausationID ||
		notify.ID != "s2" || notify.ParentID != finish.ID || notify.Trigger != "status: draft → done" {
		t.Fatal(r)
	}
	got, _ := s.Note(ctx, "I.md")
	if got.Content != strings.Replace(draft, "draft", "done", 1)+"updated body" {
		t.Fatalf("%q", got.Content)
	}
}

func TestWorkflowMutationRejectsIllegalTransition(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, flowSchema)
	write(t, root, WorkflowsFilename, `workflows:
  - id: illegal
    trigger: {type: created, entity: idea}
    actions: [{type: set_property, field: status, value: done}]
`)
	syncNow(t, s, root)
	write(t, root, "I.md", "---\nkind: idea\nstatus: new\n---\n# Idea")
	syncNow(t, s, root)
	n, _ := s.Note(t.Context(), "I.md")
	v, _ := s.Workflows(root)
	if n.Properties["status"] != "new" || len(v.Recent) != 1 || v.Recent[0].Status != "failed" || !strings.Contains(v.Recent[0].Error, "cannot transition") {
		t.Fatal(n, v)
	}
}

func TestWorkflowDepthStopsCommittedCycle(t *testing.T) {
	s, root := fixture(t)
	write(t, root, schemaFilename, "properties: {priority: {type: integer}}")
	write(t, root, WorkflowsFilename, `max_depth: 1
workflows:
  - id: up
    trigger: {entity: note, field: priority, to: "2"}
    actions: [{type: set_property, field: priority, value: "3"}]
  - id: down
    trigger: {entity: note, field: priority, to: "3"}
    actions: [{type: set_property, field: priority, value: "2"}]
`)
	write(t, root, "A.md", "---\npriority: 1\n---\n# A")
	syncNow(t, s, root)
	write(t, root, "A.md", "---\npriority: 2\n---\n# A")
	if err := s.SyncPaths(t.Context(), root, []string{"A.md"}); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	n, err := s.Note(t.Context(), "A.md")
	if err != nil || !strings.Contains(n.Content, "priority: 3") {
		t.Fatal(n, err)
	}
	v, err := s.Workflows(root)
	if err != nil || len(v.Recent) != 2 || v.Recent[1].Status != "blocked" || v.Recent[1].Depth != 1 {
		t.Fatal(v, err)
	}
}

func TestWorkflowExecRequiresExactOptIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test helper uses a POSIX shebang")
	}
	s, root := fixture(t)
	dir := t.TempDir()
	command := filepath.Join(dir, "event")
	output := filepath.Join(dir, "payload")
	write(t, dir, "event", "#!/bin/sh\ncat > \"$WUWEI_TEST_PAYLOAD\"\n")
	if err := os.Chmod(command, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WUWEI_TEST_PAYLOAD", output)
	t.Setenv("WUWEI_WORKFLOW_EXEC", command+"-other")
	_, err := s.SaveWorkflows(root, WorkflowSave{Workflows: []workflow.WorkflowRule{{ID: "hook", Trigger: workflow.WorkflowTrigger{Type: "created", Entity: "note"}, Actions: []workflow.WorkflowAction{{Type: "exec", Command: command}}}}})
	if err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	write(t, root, "A.md", "# A")
	syncNow(t, s, root)
	if v, _ := s.Workflows(root); len(v.Recent) != 1 || v.Recent[0].Status != "failed" {
		t.Fatal(v)
	}
	t.Setenv("WUWEI_WORKFLOW_EXEC", command)
	if _, err := s.SimulateWorkflow(t.Context(), root, WorkflowSimulation{Entity: "note", Type: "created"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("disabled or simulated hook executed")
	}
	write(t, root, "B.md", "# B")
	syncNow(t, s, root)
	payload, err := os.ReadFile(output)
	var e workflow.EntityChange
	if err != nil || json.Unmarshal(payload, &e) != nil || e.CausationID == "" || e.Path != "B.md" || !e.Created || e.Entity != "note" {
		t.Fatal(string(payload), err)
	}
}
