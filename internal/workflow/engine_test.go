package workflow

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

type testGraph map[string]State

func (g testGraph) Lookup(p string) (State, bool) { n, ok := g[p]; return n, ok }
func (g testGraph) Incoming(target, rel string) []string {
	var paths []string
	for p, n := range g {
		if slices.Contains(n.Relations[rel], target) {
			paths = append(paths, p)
		}
	}
	return paths
}
func change(from, to string) EntityChange {
	return EntityChange{State: State{Path: "A", Entity: "task", Properties: map[string]string{"phase": to}}, Previous: map[string]string{"phase": from}}
}
func TestMatchingAndGuards(t *testing.T) {
	r := WorkflowRule{ID: "watch", Trigger: WorkflowTrigger{Entity: "task", Field: "phase", From: "open", To: "done"}, Actions: []WorkflowAction{{Type: "agent_prompt", Prompt: "done"}}}
	e := change("open", "done")
	g := testGraph{"A": e.State}
	match := func(e EntityChange) bool {
		return len(Run(t.Context(), WorkflowConfig{Workflows: []WorkflowRule{r}}, e, g, nil).Matched) > 0
	}
	if !match(e) || match(change("done", "done")) || match(change("other", "done")) || match(change("open", "waiting")) {
		t.Fatal("wrong transition")
	}
	e.Created = true
	if match(e) {
		t.Fatal("creation is not a transition")
	}
	r.Trigger = WorkflowTrigger{Type: "created", Entity: "task"}
	r.Enabled = new(false)
	if match(e) {
		t.Fatal("disabled rule matched")
	}
	r.Enabled = nil
	r.Guard = &WorkflowGuard{Type: "property", Field: "phase", Value: "done"}
	if !match(e) {
		t.Fatal("property match")
	}
	r.Guard = &WorkflowGuard{Type: "all_related", Field: "phase", Relation: "requires", Value: "done"}
	if match(e) {
		t.Fatal("empty relation matched")
	}
	e.Relations = map[string][]string{"requires": {"B", "C"}}
	g["B"] = change("open", "done").State
	g["C"] = change("open", "waiting").State
	if match(e) {
		t.Fatal("unfinished dependency")
	}
	g["C"] = g["B"]
	if !match(e) {
		t.Fatal("all dependencies complete")
	}
}

func TestAgentActionCarriesMatchedWorkflowID(t *testing.T) {
	cfg := WorkflowConfig{Workflows: []WorkflowRule{{ID: "review", Trigger: WorkflowTrigger{Entity: "task", Field: "phase", To: "done"}, Actions: []WorkflowAction{{ID: "check", Type: "agent_prompt", Agent: "codex", Prompt: "Review"}}}}}
	var flow, node string
	Run(t.Context(), cfg, change("", "done"), nil, func(_ context.Context, event EntityChange, a WorkflowAction, _ string) ([]EntityChange, error) {
		flow, node = event.WorkflowID, a.ID
		return nil, nil
	})
	if flow != "review" || node != "check" {
		t.Fatalf("dispatched %q/%q", flow, node)
	}
}

func TestWorkflowSpans(t *testing.T) {
	cfg := WorkflowConfig{Workflows: []WorkflowRule{
		{ID: "start", Trigger: WorkflowTrigger{Entity: "task", Field: "phase", To: "done"},
			Actions: []WorkflowAction{
				{ID: "a1", Type: "scaffold", Entity: "note", Relation: "task", Title: "B"},
				{ID: "a2", Type: "agent_prompt", Prompt: "Review"},
			},
			UI: &WorkflowLayout{Edges: []WorkflowEdge{{"trigger", "a1"}, {"a1", "a2"}}}},
		{ID: "child", Trigger: WorkflowTrigger{Entity: "note", Type: "created"},
			Actions: []WorkflowAction{{ID: "a1", Type: "agent_prompt", Prompt: "New note"}}},
	}}
	root := change("", "done")
	apply := func(context.Context, EntityChange, WorkflowAction, string) ([]EntityChange, error) {
		time.Sleep(2 * time.Millisecond)
		return []EntityChange{{State: State{Path: "B.md", Entity: "note"}, Created: true}}, nil
	}
	records := Run(t.Context(), cfg, root, nil, apply).Actions
	if len(records) != 3 {
		t.Fatal(records)
	}
	first, chained, child := records[0], records[1], records[2]
	if first.ID != "s1" || first.ParentID != "" || first.Trigger != "phase: ∅ → done" || first.DurationMS < 1 {
		t.Fatal(first)
	}
	if chained.ID != "s2" || chained.ParentID != first.ID || chained.Depth != 0 || chained.Trigger != first.Trigger {
		t.Fatal(chained)
	}
	if child.ID != "s3" || child.ParentID != first.ID || child.Depth != 1 || child.Trigger != "created" ||
		first.CausationID == "" || child.CausationID != first.CausationID || chained.CausationID != first.CausationID {
		t.Fatal(records)
	}
	preview := Run(t.Context(), cfg, root, nil, nil).Actions
	if len(preview) != 2 || preview[0].ID != "s1" || preview[0].DurationMS != 0 || preview[1].ParentID != preview[0].ID {
		t.Fatal(preview)
	}
}

func TestCascadeLimitsAndPreview(t *testing.T) {
	cfg := WorkflowConfig{Workflows: []WorkflowRule{{ID: "loop", Trigger: WorkflowTrigger{Entity: "task", Field: "phase"}, Actions: []WorkflowAction{{Type: "set_property", Field: "phase", Value: "open"}}}}}
	e := change("open", "done")
	count := 0
	apply := func(_ context.Context, e EntityChange, _ WorkflowAction, _ string) ([]EntityChange, error) {
		count++
		if count > 3 {
			t.Fatal("loop")
		}
		return []EntityChange{change(e.Properties["phase"], e.Previous["phase"])}, nil
	}
	plan := Run(t.Context(), cfg, e, nil, apply)
	if count != 2 || len(plan.Actions) != 2 || plan.Actions[0].CausationID == "" || plan.Actions[1].CausationID != plan.Actions[0].CausationID {
		t.Fatal(plan)
	}
	cfg.MaxDepth = 1
	count = 0
	plan = Run(t.Context(), cfg, e, nil, apply)
	if count != 1 || len(plan.Actions) != 2 || plan.Actions[1].Status != "blocked" {
		t.Fatal(plan)
	}
	cfg.Workflows[0].Mode = "preview"
	plan = Run(t.Context(), cfg, e, nil, apply)
	if count != 1 || len(plan.Actions) != 1 || plan.Actions[0].Status != "planned" {
		t.Fatal(plan)
	}
}
func TestBranchFailureIsolated(t *testing.T) {
	r := WorkflowRule{ID: "branch", Trigger: WorkflowTrigger{Entity: "task", Field: "phase"}, Actions: []WorkflowAction{
		{ID: "child", Type: "agent_prompt", Prompt: "after write"},
		{ID: "write", Type: "set_property", Field: "phase", Value: "done"},
		{ID: "independent", Type: "agent_prompt", Prompt: "always"},
	}, UI: &WorkflowLayout{Edges: []WorkflowEdge{{"trigger", "write"}, {"write", "child"}, {"trigger", "independent"}}}}
	cfg := WorkflowConfig{Workflows: []WorkflowRule{r}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	plan := Run(t.Context(), cfg, change("open", "done"), nil, func(context.Context, EntityChange, WorkflowAction, string) ([]EntityChange, error) {
		return nil, errors.New("rejected")
	})
	if len(plan.Actions) != 2 || plan.Actions[0].Status != "failed" || plan.Actions[1].Action.ID != "independent" {
		t.Fatal(plan)
	}
}

func TestCronSundayRanges(t *testing.T) {
	sunday := time.Date(2026, 12, 13, 9, 30, 0, 0, time.UTC)
	for _, weekday := range []string{"0", "7", "7-7", "7/2", "07-07"} {
		sched, err := ParseCron("30 9 * * " + weekday)
		if err != nil {
			t.Fatal(err)
		}
		if !sched.Matches(sunday) || !sched.Next(sunday).Equal(sunday.AddDate(0, 0, 7)) {
			t.Errorf("%s should match Sundays only", weekday)
		}
	}
	if _, err := ParseCron("30 9 * * 7-1"); err == nil {
		t.Error("descending weekday range accepted")
	}
}

func TestCronScheduleAndAgentDispatch(t *testing.T) {
	sched, err := ParseCron("30 9 * * 1-5")
	if err != nil {
		t.Fatal(err)
	}
	mon := time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local) // Monday
	sun := time.Date(2026, 12, 13, 9, 30, 0, 0, time.Local) // Sunday
	if !sched.Matches(mon) || sched.Matches(sun) || sched.Matches(mon.Add(time.Minute)) {
		t.Fatal("unexpected cron match")
	}
	next := sched.Next(sun)
	if !next.Equal(mon) {
		t.Fatalf("expected next=%v got=%v", mon, next)
	}
	if _, err := ParseCron("bad cron"); err == nil {
		t.Fatal("expected invalid cron error")
	}
	cfg := WorkflowConfig{Workflows: []WorkflowRule{
		{
			ID:      "daily-brief",
			Name:    "每日汇报",
			Trigger: WorkflowTrigger{Type: "schedule", Cron: "30 9 * * 1-5"},
			Actions: []WorkflowAction{{Type: "agent_prompt", Prompt: "整理 {{date}} {{time}} 日报", Machine: "workspace", Agent: "claude", Cwd: "/data/work"}},
		},
	}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	badCfg := WorkflowConfig{Workflows: []WorkflowRule{
		{ID: "bad-agent", Trigger: WorkflowTrigger{Type: "schedule", Cron: "0 9 * * *"}, Actions: []WorkflowAction{{Type: "agent_prompt", Prompt: "hi", Machine: "workspace"}}},
	}}
	if err := badCfg.Validate(); err == nil {
		t.Fatal("expected machine without agent to fail validation")
	}
	var dispatched WorkflowAction
	ev := EntityChange{
		State:      State{Path: ".wuwei/workflows.yaml", Title: "每日汇报", Properties: map[string]string{"date": "2026-12-15", "time": "09:30"}},
		Scheduled:  true,
		WorkflowID: "daily-brief",
	}
	plan := Run(t.Context(), cfg, ev, nil, func(_ context.Context, _ EntityChange, a WorkflowAction, _ string) ([]EntityChange, error) {
		dispatched = a
		return nil, nil
	})
	if len(plan.Matched) != 1 || len(plan.Actions) != 1 {
		t.Fatal(plan)
	}
	rec := plan.Actions[0]
	if rec.Status != "applied" || rec.Target != "workspace · claude" || rec.Trigger != "schedule: 30 9 * * 1-5" {
		t.Fatalf("unexpected record: %+v", rec)
	}
	if dispatched.Prompt != "整理 2026-12-15 09:30 日报" || dispatched.Machine != "workspace" || dispatched.Agent != "claude" {
		t.Fatalf("unexpected dispatched action: %+v", dispatched)
	}
}
