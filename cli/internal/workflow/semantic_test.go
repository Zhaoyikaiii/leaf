package workflow_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"theforest/cli/internal/embedding"
	"theforest/cli/internal/model"
	"theforest/cli/internal/testutil"
	"theforest/cli/internal/workflow"
)

func TestTaskSemanticRecommendations(t *testing.T) {
	v := newVault(t, false, false)
	v.cfg.Schema.Frontmatter.ResultKey = "outcome"
	fake := &testutil.StubEmbedder{ID: "workflow", Vector: func(text string) []float32 {
		switch {
		case strings.Contains(text, "match-token"):
			return []float32{1, 0}
		case strings.Contains(text, "middling"):
			return []float32{3, 4}
		case strings.Contains(text, "noise"):
			return []float32{1, 9}
		default:
			return []float32{0, 1}
		}
	}}
	v.st.SetEmbedder(fake)
	write := func(path, fields, body string) { v.write(t, path, "---\n"+fields+"\n---\n"+body) }
	write("p/spec.md", "kind: task\nid: T\nrelated: [OUT]", "## Goal\nmatch-token")
	write("a.md", "kind: note\nid: N", "## Wrong\nother\n### Right\nmatch-token")
	write("b.md", "kind: evidence\noutcome: FAILED\nid: E", "## Failure\nmatch-token")
	write("c.md", "kind: evidence", "## Trace\nmiddling\n\n- 结果：error")
	write("d.md", "kind: evidence\noutcome: fail", "middling")
	write("pass.md", "kind: evidence\noutcome: passed", "match-token\n\n- 结果：failed")
	write("out.md", "kind: note\nid: OUT", "match-token")
	write("in.md", "kind: note\nrelated: [T]", "match-token")
	write("own.md", "kind: evidence\ntask: T\noutcome: failed", "match-token")
	write("noise.md", "kind: note", "noise")
	write("sprint.md", "kind: sprint", "match-token")
	if _, err := v.st.SyncVault(t.Context(), v.root, v.cfg, false); err != nil {
		t.Fatal(err)
	}
	fake.Texts = nil
	bundle := func(id string) workflow.TaskContextBundle {
		t.Helper()
		b, err := workflow.BuildTaskContext(t.Context(), v.st, id)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := bundle("T")
	if len(b.RecommendedNotes) != 3 {
		t.Fatal(b.RecommendedNotes)
	}
	for i, path := range []string{"a.md", "b.md", "c.md"} {
		rec := b.RecommendedNotes[i]
		if rec.Note.RelPath != path || rec.Score < 0.35 {
			t.Fatalf("rank %d: %+v", i, rec)
		}
	}
	if b.RecommendedNotes[0].MatchedHeading != "Wrong / Right" || b.RecommendedNotes[0].Score != 1 || b.RecommendedNotes[2].MatchedHeading != "Trace" || len(fake.Texts) != 0 {
		t.Fatalf("cached recommendations: %+v, inferred: %v", b.RecommendedNotes, fake.Texts)
	}
	if recs := bundle("sprint").RecommendedNotes; len(recs) != 0 {
		t.Fatal(recs)
	}
	// The latest spec is indexed but has no vector yet if inference was unavailable.
	fake.Err = embedding.ErrModelUnavailable
	write("p/spec.md", "kind: task\nid: T\nrelated: [OUT]", "## Revised\nmatch-token again")
	if _, err := v.st.SyncVault(t.Context(), v.root, v.cfg, false); err != nil {
		t.Fatal(err)
	}
	if recs := bundle("T").RecommendedNotes; len(recs) != 0 {
		t.Fatal(recs)
	}
	fake.Err = nil
	if recs := bundle("T").RecommendedNotes; len(recs) != 3 || len(fake.Texts) != 1 || !strings.Contains(fake.Texts[0], "Revised") {
		t.Fatalf("on-demand recommendations: %v, %v", recs, fake.Texts)
	}
	// Without stronger matches, fail is still eligible and the noise floor applies.
	for _, p := range []string{"a.md", "b.md", "c.md"} {
		write(p, "kind: evidence\noutcome: passed", "match-token")
	}
	if _, err := v.st.SyncVault(t.Context(), v.root, v.cfg, false); err != nil {
		t.Fatal(err)
	}
	if recs := bundle("T").RecommendedNotes; len(recs) != 1 || recs[0].Note.RelPath != "d.md" {
		t.Fatal(recs)
	}
}

func TestVaultSemanticSuggestions(t *testing.T) {
	v := newVault(t, false, false)
	fake := &testutil.StubEmbedder{ID: "links", Vector: func(text string) []float32 {
		if strings.Contains(text, "noise") {
			return []float32{1, 1}
		}
		return []float32{3, 0}
	}}
	v.st.SetEmbedder(fake)
	paths := []string{"inbox/a.md", "knowledge/b.md", "knowledge/c.md", "life/d.md", "life/e.md", "misc/f.md"}
	for i, p := range paths {
		fields := fmt.Sprintf("kind: note\nid: doc%v\ntitle: Doc %v", i, i)
		if i == 5 {
			fields += "\nrelated: [doc0]"
		}
		v.write(t, p, "---\n"+fields+"\n---\n## Topics\ncommon")
	}
	v.write(t, "noise.md", "# noise")
	v.write(t, "rule.md", "---\nkind: rule\n---\ncommon")
	if implicit, err := workflow.SyncVault(t.Context(), v.root, v.cfg, v.st, workflow.SyncOptions{}); err != nil || len(implicit.SemanticSuggestions) != 0 {
		t.Fatalf("implicit refresh returned suggestions: %+v, %v", implicit.SemanticSuggestions, err)
	}
	run := func() []model.LinkSuggestion {
		t.Helper()
		r, err := workflow.SyncVault(t.Context(), v.root, v.cfg, v.st, workflow.SyncOptions{SuggestLinks: true})
		if err != nil {
			t.Fatal(err)
		}
		return r.SemanticSuggestions
	}
	got := run()
	var want []string
	for i, from := range paths {
		for j := i + 1; j < len(paths); j++ {
			if i != 0 || j != 5 {
				want = append(want, from+" "+paths[j])
			}
		}
	}
	want = want[:10]
	var actual []string
	for _, s := range got {
		if s.Score != 1 || s.ToNoteID == "" || s.FromNoteID == "" || s.ToTitle == "" || filepath.Ext(s.ToRelPath) != ".md" {
			t.Fatal(s)
		}
		actual = append(actual, s.FromRelPath+" "+s.ToRelPath)
	}
	if !slices.Equal(actual, want) {
		t.Fatalf("pairs: %v, want %v", actual, want)
	}
	fake.Texts = nil
	if !slices.Equal(got, run()) || len(fake.Texts) != 0 {
		t.Fatalf("unstable ranking/re-embedding: %v", fake.Texts)
	}
	fake.Err = embedding.ErrModelUnavailable
	if got := run(); len(got) != 0 {
		t.Fatal(got)
	}
	fake.Err = nil
	v.cfg.Embedding.Enabled = false
	if got := run(); len(got) != 0 {
		t.Fatal(got)
	}
}
