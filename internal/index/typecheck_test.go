package index

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestStructuredMachineFixableDiagnostics(t *testing.T) {
	_, root := fixture(t)
	write(t, root, schemaFilename, `lint: {enforce: true}
supersession_relation: supersedes
properties:
  status:
    type: enum
    values: [draft, active, completed]
  priority:
    type: integer
    min: 1
    max: 5
entities:
  - entity: experiment
    match: {path: "experiments/*.md"}
    required_keys: [owner]
    required_headings: [Findings]
    protected_blocks:
      boundary: Keep scope tight.
  - entity: project
    match: {path: "projects/*.md"}
  - entity: topic
    match: {path: "topics/*.md"}
relations:
  - name: part_of
    from: experiment
    to: project
  - name: about
    from: experiment
    to: topic
  - name: supersedes
    from: [experiment, project, topic, note]
    to: [experiment, project, topic, note]
`)
	write(t, root, "topics/Caching.md", "# Caching\n\n## Overview\n")
	write(t, root, "topics/Old.md", "# Old\n")
	write(t, root, "topics/New.md", "---\nsupersedes: '[[/topics/Old.md]]'\n---\n# New\n")
	write(t, root, "experiments/Probe.md", `---
status: activ
priority: 9
statuz: typo
part_of: "[[/topics/Caching.md]]"
---
# Probe

See [[/topics/Caching.md#Overvew]] and [[/topics/Old.md]].
`)

	issues, err := Lint(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	byCode := map[string]LintIssue{}
	for _, iss := range issues {
		if iss.Severity != "error" && iss.Severity != "warning" {
			t.Fatalf("missing severity on %+v", iss)
		}
		key := iss.Code
		if iss.Field != "" {
			key += ":" + iss.Field
		}
		byCode[key] = iss
	}

	// Enum typo -> closest value suggestion + column + rule_source
	if iss, ok := byCode["property_value:status"]; !ok || iss.Column == 0 || iss.Actual != "activ" || iss.RuleSource != schemaFilename ||
		len(iss.Suggestions) == 0 || iss.Suggestions[0].Action != "replace" || iss.Suggestions[0].Value != "active" {
		t.Fatalf("unexpected status diagnostic: %+v", iss)
	}
	// Numeric max -> clamp suggestion
	if iss, ok := byCode["property_value:priority"]; !ok || len(iss.Suggestions) == 0 || iss.Suggestions[0].Value != int64(5) {
		t.Fatalf("unexpected priority diagnostic: %+v", iss)
	}
	// Unknown key -> closest allowed key suggestion
	if iss, ok := byCode["unknown_key:statuz"]; !ok || len(iss.Suggestions) == 0 || iss.Suggestions[0].Action != "replace_key" || iss.Suggestions[0].Value != "status" {
		t.Fatalf("unexpected unknown_key diagnostic: %+v", iss)
	}
	// Relation endpoint -> allowed relation suggestion
	if iss, ok := byCode["relation_endpoint:part_of"]; !ok || iss.Actual != "topic" || len(iss.Suggestions) == 0 || iss.Suggestions[0].Value != "about" {
		t.Fatalf("unexpected relation_endpoint diagnostic: %+v", iss)
	}
	// Required key, required heading, protected block
	if iss, ok := byCode["required_key:owner"]; !ok || len(iss.Suggestions) == 0 || iss.Suggestions[0].Action != "add_field" {
		t.Fatalf("unexpected required_key diagnostic: %+v", iss)
	}
	if iss, ok := byCode["required_heading"]; !ok || iss.Expected != "Findings" || len(iss.Suggestions) == 0 || iss.Suggestions[0].Value != "## Findings" {
		t.Fatalf("unexpected required_heading diagnostic: %+v", iss)
	}
	if iss, ok := byCode["protected_block:boundary"]; !ok || len(iss.Suggestions) == 0 || iss.Suggestions[0].Action != "restore_block" {
		t.Fatalf("unexpected protected_block diagnostic: %+v", iss)
	}
	// Fragment typo -> closest heading suggestion
	if iss, ok := byCode["fragment"]; !ok || iss.Actual != "Overvew" || len(iss.Suggestions) == 0 || iss.Suggestions[0].Value != "#Overview" {
		t.Fatalf("unexpected fragment diagnostic: %+v", iss)
	}
	// Stale link warning -> update_link suggestion to replacement
	if iss, ok := byCode["stale_link"]; !ok || !iss.Warning || iss.Severity != "warning" || iss.Expected != "topics/New.md" ||
		len(iss.Suggestions) == 0 || iss.Suggestions[0].Value != "[[topics/New.md]]" {
		t.Fatalf("unexpected stale_link diagnostic: %+v", iss)
	}
}

func TestIncrementalDiagnosticsIgnoreUnrelatedErrors(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "lint: {enforce: true}\n")
	write(t, root, "Legacy.md", "# Legacy\n\n[[BrokenMissing]]\n")
	write(t, root, "Plan.md", "# Plan\n\n## Scope\n")
	write(t, root, "Reader.md", "# Reader\n\nSee [[Plan#Scope]].\n")
	// Reconcile fails in strict mode because Legacy.md has a broken link, so populate index without strict first,
	// or test CreateNote/EditNote directly:
	write(t, root, schemaFilename, "lint: {enforce: false}\n")
	syncNow(t, s, root)
	write(t, root, schemaFilename, "lint: {enforce: true}\n")

	// 1. Creating an unrelated valid note must SUCCEED despite Legacy.md's pre-existing broken link!
	fresh := "# Fresh\n\nLinks to [[Plan]].\n"
	if _, err := s.CreateNote(ctx, root, CreateRequest{Path: "Fresh.md", Content: &fresh}); err != nil {
		t.Fatalf("unrelated pre-existing error blocked CreateNote: %v", err)
	}

	// 2. Editing Plan.md to break Reader.md's heading fragment MUST STILL BE REJECTED!
	planHash := digest([]byte("# Plan\n\n## Scope\n"))
	brokenPlan := "# Plan\n\n## Boundaries\n"
	var lintErr *LintError
	_, err := s.EditNote(ctx, root, EditRequest{Path: "Plan.md", ExpectedHash: planHash, Content: &brokenPlan})
	if !errors.As(err, &lintErr) {
		t.Fatalf("expected LintError for broken cross-file fragment, got: %v", err)
	}
	if len(lintErr.Issues) != 1 || lintErr.Issues[0].Path != "Reader.md" || lintErr.Issues[0].Code != "fragment" {
		t.Fatalf("expected only Reader.md fragment regression, got: %+v", lintErr.Issues)
	}

	// 3. LintVault with Incremental=true returns only the new regression, not Legacy.md.
	delta, err := LintVault(ctx, root, LintRequest{Path: "Plan.md", Content: &brokenPlan, Incremental: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(delta) != 1 || delta[0].Path != "Reader.md" || delta[0].Code != "fragment" {
		t.Fatalf("expected only incremental regression, got: %+v", delta)
	}
}

func TestConditionalConstraintsStateTransitionsAndUniqueness(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, `lint: {enforce: true}
properties:
  project_code:
    type: string
    unique: true
  status:
    type: enum
    values: [draft, active, completed]
    transitions:
      draft: [active]
      active: [completed]
      completed: []
  completed_at:
    type: date
  draft_note:
    type: string
entities:
  - entity: task
    match: {path: "tasks/*.md"}
    constraints:
      - when: {status: completed}
        require: [completed_at]
        forbid: [draft_note]
        message: "completed tasks must set completed_at and remove draft_note"
`)
	t1 := "---\nproject_code: PRJ-1\nstatus: draft\ndraft_note: wip\n---\n# Task 1\n"
	write(t, root, "tasks/T1.md", t1)
	syncNow(t, s, root)

	// 1. Describe schema mentions unique, transitions, and constraints
	prompt, err := SchemaPrompt(root, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"unique", "transitions=", "when {status=completed} require [completed_at] forbid [draft_note]"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("SchemaPrompt missing %q:\n%s", want, prompt)
		}
	}

	// 2. Uniqueness violation on CreateNote
	dup := "---\nproject_code: PRJ-1\nstatus: draft\n---\n# Task 2\n"
	var lintErr *LintError
	if _, err := s.CreateNote(ctx, root, CreateRequest{Path: "tasks/T2.md", Content: &dup}); !errors.As(err, &lintErr) ||
		!slices.ContainsFunc(lintErr.Issues, func(i LintIssue) bool { return i.Code == "unique_property" && i.Field == "project_code" }) {
		t.Fatalf("expected unique_property error, got: %v", err)
	}

	// 3. Invalid transition: draft -> completed (must go through active)
	skipActive := "---\nproject_code: PRJ-1\nstatus: completed\ncompleted_at: 2026-12-14\n---\n# Task 1\n"
	if _, err := s.EditNote(ctx, root, EditRequest{Path: "tasks/T1.md", ExpectedHash: digest([]byte(t1)), Content: &skipActive}); !errors.As(err, &lintErr) ||
		!slices.ContainsFunc(lintErr.Issues, func(i LintIssue) bool { return i.Code == "invalid_transition" && i.Field == "status" }) {
		t.Fatalf("expected invalid_transition error, got: %v", err)
	}

	// 4. Valid transition: draft -> active
	active := "---\nproject_code: PRJ-1\nstatus: active\ndraft_note: still-here\n---\n# Task 1\n"
	res, err := s.EditNote(ctx, root, EditRequest{Path: "tasks/T1.md", ExpectedHash: digest([]byte(t1)), Content: &active})
	if err != nil {
		t.Fatalf("valid transition failed: %v", err)
	}

	// 5. Conditional constraint violation: active -> completed without completed_at and with draft_note
	badComplete := "---\nproject_code: PRJ-1\nstatus: completed\ndraft_note: still-here\n---\n# Task 1\n"
	if _, err := s.EditNote(ctx, root, EditRequest{Path: "tasks/T1.md", ExpectedHash: res.ContentHash, Content: &badComplete}); !errors.As(err, &lintErr) {
		t.Fatalf("expected conditional constraint LintError, got: %v", err)
	}
	if !slices.ContainsFunc(lintErr.Issues, func(i LintIssue) bool { return i.Code == "conditional_required" && i.Field == "completed_at" }) ||
		!slices.ContainsFunc(lintErr.Issues, func(i LintIssue) bool { return i.Code == "conditional_forbidden" && i.Field == "draft_note" }) {
		t.Fatalf("missing expected conditional errors: %+v", lintErr.Issues)
	}

	// 6. Satisfy conditional constraint: active -> completed with completed_at and no draft_note
	goodComplete := "---\nproject_code: PRJ-1\nstatus: completed\ncompleted_at: 2026-12-14\n---\n# Task 1\n"
	res, err = s.EditNote(ctx, root, EditRequest{Path: "tasks/T1.md", ExpectedHash: res.ContentHash, Content: &goodComplete})
	if err != nil {
		t.Fatalf("valid completion failed: %v", err)
	}

	// 7. Terminal state transition: completed -> draft rejected
	backToDraft := "---\nproject_code: PRJ-1\nstatus: draft\n---\n# Task 1\n"
	if _, err := s.EditNote(ctx, root, EditRequest{Path: "tasks/T1.md", ExpectedHash: res.ContentHash, Content: &backToDraft}); !errors.As(err, &lintErr) ||
		!slices.ContainsFunc(lintErr.Issues, func(i LintIssue) bool { return i.Code == "invalid_transition" && i.Actual == "draft" }) {
		t.Fatalf("expected terminal transition rejection, got: %v", err)
	}
}

func TestBatchEditAtomicCrossFileRefactor(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "lint: {enforce: true}\n")
	planOrig := "# Plan\n\n## Scope\n"
	readerOrig := "# Reader\n\nSee [[Plan#Scope]].\n"
	write(t, root, "Plan.md", planOrig)
	write(t, root, "Reader.md", readerOrig)
	syncNow(t, s, root)

	// 1. Failing batch writes nothing to disk
	badSummary := "# Summary\n\nBroken [[NoSuchNote]].\n"
	newPlan := "# Plan\n\n## Boundaries\n"
	newReader := "# Reader\n\nSee [[Plan#Boundaries]].\n"
	var lintErr *LintError
	_, err := s.BatchEdit(ctx, root, BatchEditRequest{
		Operations: []BatchEditOp{
			{Action: "edit", Path: "Plan.md", ExpectedHash: digest([]byte(planOrig)), Content: &newPlan},
			{Action: "edit", Path: "Reader.md", ExpectedHash: digest([]byte(readerOrig)), Content: &newReader},
			{Action: "create", Path: "Summary.md", Content: &badSummary},
		},
	})
	if !errors.As(err, &lintErr) || len(lintErr.Issues) != 1 || lintErr.Issues[0].Path != "Summary.md" {
		t.Fatalf("expected Summary.md lint failure, got: %v", err)
	}
	if readTestNote(t, root, "Plan.md") != planOrig || readTestNote(t, root, "Reader.md") != readerOrig {
		t.Fatalf("failed batch modified disk!")
	}

	// 2. Valid multi-file refactor succeeds atomically
	goodSummary := "# Summary\n\nRefers to [[Plan#Boundaries]].\n"
	res, err := s.BatchEdit(ctx, root, BatchEditRequest{
		Operations: []BatchEditOp{
			{Action: "edit", Path: "Plan.md", ExpectedHash: digest([]byte(planOrig)), Content: &newPlan},
			{Action: "edit", Path: "Reader.md", ExpectedHash: digest([]byte(readerOrig)), Content: &newReader},
			{Action: "create", Path: "Summary.md", Content: &goodSummary},
		},
	})
	if err != nil {
		t.Fatalf("valid BatchEdit failed: %v", err)
	}
	if len(res.Results) != 3 || !res.Results[0].Updated || !res.Results[1].Updated || !res.Results[2].Updated {
		t.Fatalf("unexpected batch result: %+v", res)
	}
	if readTestNote(t, root, "Plan.md") != newPlan || readTestNote(t, root, "Reader.md") != newReader || readTestNote(t, root, "Summary.md") != goodSummary {
		t.Fatalf("disk contents do not match committed batch")
	}
}
