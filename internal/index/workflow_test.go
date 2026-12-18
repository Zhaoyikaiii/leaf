package index

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLintSourceLocationsAndGraph(t *testing.T) {
	_, root := fixture(t)
	write(t, root, schemaFilename, `lint: {enforce: true}
entities:
  - entity: Task
    match: {frontmatter: {key: entity, equals: task}}
relations:
  - name: depends_on
    from: [TASK, note]
    to: task
    acyclic: true
    exclusive_group: input
  - name: reads
    from: task
    to: note
    exclusive_group: input
  - name: parent
    is_hierarchy: true
`)
	write(t, root, "A.md", "\uFEFF---\r\nentity: task\r\nneeds: '[[B]]'\r\nreads: '[[C]]'\r\n---\r\n# A\r\n\r\n- depends_on:: [[B]]\r\nreads:: [[Missing|label]]\r\n\r\n~~~md\r\nno_such_key:: [[Ignored]]\r\n~~~\r\n")
	write(t, root, "B.md", "---\nparent: '[[C]]'\n---\n# B\n\n[depends_on:: [[A]]]\nreads:: [[C]]\n")
	write(t, root, "C.md", "---\nparent: '[[B]]'\n---\n# C\n")
	issues, err := Lint(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"ERROR A.md:3: unknown property key \"needs\".",
		"ERROR A.md:8: conflicting relations in exclusive_group \"input\": reads, depends_on",
		"ERROR A.md:8: depends_on cycle A.md -> B.md -> A.md.",
		"ERROR A.md:8: relation \"depends_on\" cannot target entity \"note\"",
		"ERROR A.md:9: wikilink [[Missing]] is missing.",
		"ERROR B.md:2: parent cycle B.md -> C.md -> B.md.",
		"ERROR B.md:7: conflicting relations in exclusive_group \"input\": depends_on, reads",
		"ERROR B.md:7: relation \"reads\" cannot originate from entity \"note\"",
	}
	if len(issues) != len(want) {
		t.Fatalf("findings: %v", issues)
	}
	for i, prefix := range want {
		if !strings.HasPrefix(issues[i].String(), prefix) {
			t.Errorf("got %q, want prefix %q", issues[i], prefix)
		}
	}
}

func TestStrictSyncRejectsDriftAndKeepsAcceptedGrep(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	const old = "---\nchecks: '[[Rules]]'\n---\n# Work\n\naccepted text\n"
	write(t, root, "Work.md", old)
	write(t, root, "Rules.md", "# Rules")
	syncNow(t, s, root)
	write(t, root, schemaFilename, "relations:\n  - name: checks\n    exclusive_group: source\nlint: {enforce: true}\n")
	syncNow(t, s, root)
	rev := s.GraphRevision()
	write(t, root, "Work.md", old+"\nchecks:: [[Rules]]\n\nunaccepted text\n")
	var rejected *LintError
	if err := s.SyncPaths(ctx, root, []string{"Work.md"}); !errors.As(err, &rejected) || !strings.Contains(err.Error(), "conflicting relations in exclusive_group") {
		t.Fatalf("got %v, expected rejection", err)
	}
	if s.GraphRevision() != rev {
		t.Fatal("failed gate advanced the graph")
	}
	note, err := s.Note(ctx, "Work.md")
	if err != nil || note.Content != old {
		t.Fatal(note, err)
	}
	for _, tc := range []struct {
		q string
		n int
	}{{"accepted text", 1}, {"unaccepted text", 0}} {
		r, err := s.PackContext(ctx, root, ContextRequest{Query: QueryRequest{Mode: "grep", Q: tc.q}}, nil)
		if err != nil || strings.Contains(r.Context, tc.q) != (tc.n == 1) {
			t.Fatal(r, err)
		}
	}
	write(t, root, "Work.md", strings.ReplaceAll(old, "accepted text", "recovered text"))
	if err := os.Remove(filepath.Join(root, "Rules.md")); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncPaths(ctx, root, []string{"Rules.md"}); !errors.As(err, &rejected) || !strings.Contains(err.Error(), "wikilink [[Rules]] is missing") {
		t.Fatalf("expected deletion to be rejected: %v", err)
	}
	write(t, root, "Rules.md", "# Recovered rules")
	// A later single-path event also retries changes rejected in a prior batch.
	if err := s.SyncPaths(ctx, root, []string{"Rules.md"}); err != nil {
		t.Fatal(err)
	}
	note, err = s.Note(ctx, "Work.md")
	if err != nil || !strings.Contains(note.Content, "recovered text") || note.Links[0].Relation != "checks" {
		t.Fatal(note, err)
	}
}

func TestStrictCreatesSerializeCrossNoteValidation(t *testing.T) {
	root, db := t.TempDir(), filepath.Join(t.TempDir(), "graph.db")
	write(t, root, schemaFilename, "lint: {enforce: true}\n")
	write(t, root, "reader.md", "[[Target]]\n")
	write(t, root, "previous.md", "# Target\n")
	open := func() *Store {
		t.Helper()
		store, err := Open(db)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		return store
	}
	first := open()
	syncNow(t, first, root)
	second := open()
	start, results := make(chan struct{}), make(chan error, 2)
	paths := []string{"a/Target.md", "b/Target.md"}
	for i, store := range []*Store{first, second} {
		go func() {
			<-start
			_, err := store.CreateNote(t.Context(), root, CreateRequest{Path: paths[i], Content: new("# Target\n")})
			results <- err
		}()
	}
	close(start)
	accepted := 0
	for range paths {
		err := <-results
		if err == nil {
			accepted++
			continue
		}
		var lint *LintError
		if !errors.As(err, &lint) || len(lint.Issues) != 1 || lint.Issues[0].Path != "reader.md" ||
			!strings.Contains(lint.Issues[0].Message, "ambiguous") {
			t.Fatalf("unexpected rejection: %v", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d writes, expected one", accepted)
	}
	if issues, err := Lint(t.Context(), root); err != nil || len(issues) != 0 {
		t.Fatal(issues, err)
	}
}

func TestScaffoldPromptAndProtectedBlocks(t *testing.T) {
	s, root := fixture(t)
	const config = `entities:
  - entity: experiment
    description: A record of an experiment
    match: {frontmatter: {key: entity, equals: experiment}}
    required_keys: [owner]
    protected_blocks:
      boundary: Keep the task scoped.
relations:
  - name: within
    from: experiment
    to: note
    description: Points to the project note
    is_hierarchy: true
    acyclic: true
    exclusive_group: container
  - name: references
`
	write(t, root, schemaFilename, config)
	write(t, root, "Controller.md", "# Controller")
	prompt, err := SchemaPrompt(root, " Experiment ", []string{"WITHIN"})
	if err != nil || !strings.Contains(prompt, "required: [owner]") || !strings.Contains(prompt, "boundary") ||
		!strings.Contains(prompt, "frontmatter entity equals \"experiment\"") ||
		!strings.Contains(prompt, "within (experiment -> note) [hierarchy, acyclic, exclusive:container]") ||
		!strings.Contains(prompt, "Points to the project note") || strings.Contains(prompt, "- references (") {
		t.Fatal(prompt, err)
	}
	req := ScaffoldRequest{Path: "sessions/sub.md", Entity: "experiment", Parent: "[[Controller]]"}
	if _, err := s.Scaffold(t.Context(), root, req); err == nil || !strings.Contains(err.Error(), "requires a nonempty frontmatter key") {
		t.Fatal(err)
	}
	req.Properties = map[string]string{"owner": "Agent"}
	if _, err := s.Scaffold(t.Context(), root, req); err != nil {
		t.Fatal(err)
	}
	got, err := Lint(t.Context(), root)
	if err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	raw := readTestNote(t, root, req.Path)
	write(t, root, req.Path, strings.Replace(raw, "<!-- wuwei:boundary -->", "~~~\n<!-- wuwei:boundary -->", 1)+"~~~\n")
	got, err = Lint(t.Context(), root)
	if err != nil || len(got) != 1 || got[0].Code != "protected_block" {
		t.Fatal(got, err)
	}
}

func TestDoctorReportsOnlyIsolatedNotes(t *testing.T) {
	_, root := fixture(t)
	write(t, root, "Old.md", "---\ncreated_at: 2025-01-01\ncontradicts: '[[Other]]'\n---")
	write(t, root, "Other.md", "# Other")
	write(t, root, "Only.md", "# Only\n\n[[Only]]")
	report, err := Doctor(t.Context(), root)
	if err != nil || len(report) != 1 || report[0].Code != "isolated" || report[0].Path != "Only.md" {
		t.Fatal(report, err)
	}
}

func readTestNote(t *testing.T, root, name string) string {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestTightenedLinterRules(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, `lint: {enforce: true}
entities:
  - entity: experiment
    match: {path: "experiments/**"}
    required_headings: [Hypothesis, Conclusion]
relations:
  - name: supersedes
supersession_relation: supersedes
`)
	write(t, root, "Target.md", "# Target\n\n## Real Heading\n")
	write(t, root, "Old.md", "# Old\n")
	write(t, root, "New.md", "---\nsupersedes: \"[[/Old.md]]\"\n---\n# New\n")
	write(t, root, "SelfSup.md", "---\nsupersedes: \"[[/SelfSup.md]]\"\n---\n# SelfSup\n")
	write(t, root, "Broken.md", "# Broken\n\n[[/Target.md#Missing]] [md](./NoSuch.md) [[/Old.md]] [ext](https://example.com/a.md)\n")
	write(t, root, "experiments/Bad.md", "# Bad\n\n## Hypothesis\n")

	issues, err := Lint(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"Broken.md:fragment:false":                  false,
		"Broken.md:link:false":                      false,
		"Broken.md:stale_link:true":                 false,
		"SelfSup.md:self_relation:false":            false,
		"experiments/Bad.md:required_heading:false": false,
	}
	for _, issue := range issues {
		key := fmt.Sprintf("%s:%s:%v", issue.Path, issue.Code, issue.Warning)
		if _, ok := want[key]; ok {
			want[key] = true
		} else {
			t.Fatalf("unexpected lint issue: %+v", issue)
		}
	}
	for key, seen := range want {
		if !seen {
			t.Fatalf("missing expected lint issue %s; got %+v", key, issues)
		}
	}

	// Scaffold automatically inserts required_headings and passes lint.
	write(t, root, "SelfSup.md", "# SelfSup\n")
	write(t, root, "Broken.md", "# Broken\n\n[[/Target.md#Real Heading]] [ext](https://example.com/a.md)\n")
	write(t, root, "experiments/Bad.md", "# Bad\n\n## Hypothesis\n## Conclusion\n")
	syncNow(t, s, root)
	if _, err := s.Scaffold(ctx, root, ScaffoldRequest{Path: "experiments/Good.md", Entity: "experiment"}); err != nil {
		t.Fatal(err)
	}
	got := readTestNote(t, root, "experiments/Good.md")
	if !strings.Contains(got, "## Hypothesis") || !strings.Contains(got, "## Conclusion") {
		t.Fatalf("scaffold missing required headings:\n%s", got)
	}
	prompt, err := SchemaPrompt(root, "experiment", nil)
	if err != nil || !strings.Contains(prompt, "required headings: [Hypothesis, Conclusion]") {
		t.Fatalf("SchemaPrompt missing required headings: %v\n%s", err, prompt)
	}
}
