package index

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSharedConstraintMessageKeepsEachRequiredField(t *testing.T) {
	_, root := fixture(t)
	write(t, root, schemaFilename, "lint: {enforce: true}\nconstraints:\n  - when: {status: completed}\n    require: [owner, finished_at]\n    message: both required\n")
	write(t, root, "Task.md", "---\nstatus: completed\n---\n")
	issues, err := Lint(t.Context(), root)
	if err != nil || len(issues) != 2 || issues[0].Field != "finished_at" || issues[1].Field != "owner" {
		t.Fatalf("expected both missing fields: %+v, %v", issues, err)
	}
}

func TestNonfiniteDiagnosticIsJSONSafe(t *testing.T) {
	_, root := fixture(t)
	write(t, root, schemaFilename, "lint: {enforce: true}\nproperties:\n  score: {type: number}\n")
	for _, value := range []string{".nan", ".inf", "-.Inf"} {
		write(t, root, "A.md", "---\nscore: "+value+"\n---\n")
		issues, err := Lint(t.Context(), root)
		if err != nil || len(issues) != 1 || issues[0].Actual != value {
			t.Fatalf("%q: %+v %v", value, issues, err)
		}
		if _, err = json.Marshal(issues); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScopedConstraintsAndPrompt(t *testing.T) {
	_, root := fixture(t)
	write(t, root, schemaFilename, "lint: {enforce: true}\nkeys: [status]\n")
	write(t, root, "nested/schema.yaml", "constraints:\n  - when: {Status: completed}\n    require: [Owner]\n")
	for _, p := range []string{"nested/sub/Task.md", "nested-other/Task.md", "Task.md"} {
		write(t, root, p, "---\nstatus: completed\n---\n")
	}
	issues, err := Lint(t.Context(), root)
	if err != nil || len(issues) != 1 || issues[0].Path != "nested/sub/Task.md" || issues[0].Field != "owner" || issues[0].RuleSource != "nested/schema.yaml" {
		t.Fatalf("wrong constraint scope: %+v %v", issues, err)
	}
	prompt, err := SchemaPrompt(root, "", nil)
	if err != nil || !strings.Contains(prompt, "Constraints under nested/") || !strings.Contains(prompt, "owner") {
		t.Fatalf("missing local constraint in prompt: %v", err)
	}
	write(t, root, "Other.md", "---\nowner: Pat\n---\n")
	issues, err = LintVault(t.Context(), root, LintRequest{Path: "Other.md"})
	if err != nil || len(issues) != 1 || issues[0].Code != "unknown_key" {
		t.Fatalf("local field allowed outside directory: %+v, %v", issues, err)
	}
	write(t, root, "nested/schema.yaml", "constraints: [{require: [owner]}]\n")
	if _, err = Lint(t.Context(), root); err == nil || !strings.Contains(err.Error(), "nested/schema.yaml") {
		t.Fatalf("invalid constraint ignored: %v", err)
	}
}

func TestTransitionValidationUsesAcceptedSnapshot(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "lint: {enforce: true}\nproperties:\n  status: {type: enum, values: [draft, active, done], transitions: {draft: [active], active: [done], done: []}}\n")
	draft := "---\nstatus: draft\n---\n"
	active := strings.Replace(draft, "draft", "active", 1)
	done := strings.Replace(draft, "draft", "done", 1)
	write(t, root, "Task.md", draft)
	syncNow(t, s, root)
	edit := func(from, to string) error {
		_, err := s.EditNote(ctx, root, EditRequest{Path: "Task.md", Content: &to, ExpectedHash: digest([]byte(from))})
		return err
	}
	if err := edit(draft, active); err != nil {
		t.Fatal(err)
	}
	if err := edit(active, done); err != nil {
		t.Fatal(err)
	}
	// Watchers can see the two approved edits as one change.
	syncNow(t, s, root)
	checkRejected := func(err error) {
		t.Helper()
		var lint *LintError
		if !errors.As(err, &lint) || len(lint.Issues) != 1 || lint.Issues[0].Code != "invalid_transition" {
			t.Fatalf("expected transition rejection: %v", err)
		}
	}
	checkRejected(edit(done, draft))
	write(t, root, "Task.md", draft)
	checkRejected(s.SyncPaths(ctx, root, []string{"Task.md"}))
	n, err := s.Note(ctx, "Task.md")
	if err != nil || n.Content != done {
		t.Fatalf("illegal transition published: %+v, %v", n, err)
	}
	issues, err := s.LintVault(ctx, root, LintRequest{Path: "Task.md"})
	if err != nil || len(issues) != 1 || issues[0].Code != "invalid_transition" {
		t.Fatalf("missing live diagnostic: %+v %v", issues, err)
	}
	checkRejected(edit(draft, active))
	if err := edit(draft, done); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
}

func TestRejectedScanDoesNotPublishUncheckedChanges(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "lint: {enforce: true}\n")
	write(t, root, "Target.md", "# Target\n")
	write(t, root, "Reader.md", "[[Target]]")
	syncNow(t, s, root)
	write(t, root, "Reader.md", "[[Missing]]")
	body := "# Clean\n"
	if _, err := s.CreateNote(ctx, root, CreateRequest{Path: "Clean.md", Content: &body}); err != nil {
		t.Fatal(err)
	}
	write(t, root, "Clean.md", "# Unverified replacement\n")
	var rejected *LintError
	res, err := s.Reconcile(ctx, root, nil)
	if !errors.As(err, &rejected) || len(res.Paths) != 0 {
		t.Fatalf("unexpected partial publish: %+v %v", res, err)
	}
	if _, err = s.Note(ctx, "Clean.md"); err == nil {
		t.Fatal("published external replacement")
	}
}

func TestDraftCannotDependOnRejectedHeading(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "lint: {enforce: true}\n")
	write(t, root, "Plan.md", "# Plan\n")
	syncNow(t, s, root)
	write(t, root, "Plan.md", "# Plan\n## New\n[[Missing]]\n")
	body := "[[Plan#New]]"
	_, err := s.CreateNote(ctx, root, CreateRequest{Path: "Reader.md", Content: &body})
	var rejected *LintError
	if !errors.As(err, &rejected) || len(rejected.Issues) != 1 || rejected.Issues[0].Path != "Reader.md" || rejected.Issues[0].Code != "fragment" {
		t.Fatalf("accepted dependency on rejected heading: %v", err)
	}
}

func TestScanStartedBeforeCheckedCreateMustRetry(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "lint: {enforce: true}\n")
	write(t, root, "Legacy.md", "# Legacy\n")
	syncNow(t, s, root)
	abs, plan := prepareFullScan(t, ctx, s, root)
	write(t, root, "Legacy.md", "[[Missing]]")
	body := "# Clean\n"
	if _, err := s.CreateNote(ctx, root, CreateRequest{Path: "Clean.md", Content: &body}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.commitScan(ctx, abs, plan, s.db.BeginTx); !errors.Is(err, errScanBaselineChanged) {
		t.Fatalf("stale plan consumed the pending create: %v", err)
	}
	res, err := s.Reconcile(ctx, root, nil)
	var rejected *LintError
	if !errors.As(err, &rejected) || len(res.Paths) != 1 || res.Paths[0] != "Clean.md" {
		t.Fatalf("pending write lost: %+v %v", res, err)
	}
}
