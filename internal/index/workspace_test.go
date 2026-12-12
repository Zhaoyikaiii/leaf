package index

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMoveAndResolve(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, "book/sub/Old.md", "---\naliases: [旧称]\n---\n# Title\n## Here\n[ref](../../A.md)\n#工作/计划 `#no`")
	write(t, root, "A.md", "---\n相关: ['[[Old#Here|文字]]', '[[旧称]]']\n---\n[[sub/Old]] [[旧称]] ![[Old#Here]] [x](book/sub/Old.md#Here) `[[Old]]`\n\n~~~\n[[Old]]\n~~~")
	syncNow(t, s, root)
	a, _ := s.Note(ctx, "A.md")
	for _, l := range a.Links {
		if l.Target != "book/sub/Old.md" {
			t.Fatal(l)
		}
	}
	n, _ := s.Note(ctx, "book/sub/Old.md")
	if len(n.Tags) != 1 || n.Tags[0] != "工作/计划" {
		t.Fatal(n.Tags)
	}
	_, err := s.MoveNote(ctx, root, ArchiveRequest{Path: n.Path, Destination: "next/New name.md", ExpectedHash: n.ContentHash})
	if err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	a, _ = s.Note(ctx, "A.md")
	for _, text := range []string{"[[New name#Here|文字]]", "[[旧称]]", "[[next/New name]]", "(next/New%20name.md#Here)", "`[[Old]]`", "~~~\n[[Old]]"} {
		if !strings.Contains(a.Content, text) {
			t.Fatal(text, a.Content)
		}
	}
	n, _ = s.Note(ctx, "next/New name.md")
	if !strings.Contains(n.Content, "(../A.md)") {
		t.Fatal(n.Content)
	}
	if _, err := s.RenameFolder(ctx, root, "next", "hello/world"); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	a, _ = s.Note(ctx, "A.md")
	for _, l := range a.Links {
		if l.Target != "hello/world/New name.md" {
			t.Fatal(l, a.Content)
		}
	}
	n, _ = s.Note(ctx, "hello/world/New name.md")
	content := strings.Replace(n.Content, "旧称", "新称", 1)
	if _, err := s.EditNote(ctx, root, EditRequest{Path: n.Path, ExpectedHash: n.ContentHash, Content: &content}); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	a, _ = s.Note(ctx, "A.md")
	if a.Links[1].Status != "missing" {
		t.Fatal(a.Links)
	}
}
func TestReplaceTrashAndMedia(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, "A.md", "a a")
	write(t, root, "b.md", "a")
	syncNow(t, s, root)
	preview, err := s.Replace(ctx, root, "a", "d", "")
	if err != nil || len(preview.Matches) != 2 {
		t.Fatal(preview, err)
	}
	write(t, root, "b.md", "abc")
	if _, err := s.Replace(ctx, root, "a", "d", preview.Token); err == nil {
		t.Fatal("stale preview accepted")
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "A.md")); string(raw) != "a a" {
		t.Fatal(string(raw))
	}
	preview, _ = s.Replace(ctx, root, "a", "d", "")
	if _, err := s.Replace(ctx, root, "a", "d", preview.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TrashNote(ctx, root, "A.md", digest([]byte("a a"))); err == nil {
		t.Fatal("stale trash")
	}
	res, err := s.TrashNote(ctx, root, "A.md", digest([]byte("d d")))
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, res.Path)); string(raw) != "d d" {
		t.Fatal(res, string(raw))
	}
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n"))
	p, err := SaveAsset(root, "assets", "photo.png", png)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := ReadAsset(ctx, root, "b.md", filepath.Base(p), true); err != nil || value != "data:image/png;base64,"+png {
		t.Fatal(value, err)
	}
	if _, err := SaveAsset(root, "../bad", "photo.png", png); !errors.Is(err, ErrInvalidEdit) {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, p), filepath.Join(root, "link.png")); err == nil {
		if _, err := ReadAsset(ctx, root, "b.md", "link.png", true); err == nil {
			t.Fatal("read symlink")
		}
	}
}

func TestRefactorAmbiguityAndRollback(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	for _, p := range []string{"a/sub/X.md", "b/sub/X.md"} {
		write(t, root, p, "---\naliases: [Shared]\n---\n")
	}
	write(t, root, "source.md", "[[Shared]] [[sub/X]] [[a/sub/X|the first]]\n\n![a](a/sub/file.png)\n\n[other][ref]\n\n[ref]: a/sub/X.md \"Keep this\"\n")
	write(t, root, "a/sub/file.png", "photo")
	syncNow(t, s, root)
	n, err := s.Note(ctx, "source.md")
	if err != nil || len(n.Links) != 4 || n.Links[0].Status != "ambiguous" || n.Links[1].Status != "ambiguous" {
		t.Fatal(n.Links, err)
	}
	if _, err := s.RenameFolder(ctx, root, "a", "new dir"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "source.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[[Shared]] [[sub/X]] [[new dir/sub/X|the first]]", "![a](new%20dir/sub/file.png)", "[ref]: new%20dir/sub/X.md \"Keep this\""} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("missing %q in %s", want, raw)
		}
	}
	dir, rules, err := openVault(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	notes, err := readVaultNotes(ctx, dir, rules)
	if err != nil {
		t.Fatal(err)
	}
	err = publishChanges(ctx, dir, notes, map[string]string{"source.md": "changed", "b/sub/X.md": "changed"}, func() error { return ErrNoteExists })
	if !errors.Is(err, ErrNoteExists) {
		t.Fatal(err)
	}
	for _, p := range []string{"source.md", "b/sub/X.md"} {
		data, err := dir.ReadFile(p)
		if err != nil || string(data) != notes[p].note.Content {
			t.Fatal(p, string(data), err)
		}
	}
}

func TestWorkspaceSchemaGuards(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, "topics/Y.md", "# Y\n")
	write(t, root, "topics/X.md", "---\naliases: x-name\nparent: \"[[/topics/Y.md]]\"\n---\n#工作 #123 `#ignore`\n\ndepends_on:: [[/topics/Y.md]]")
	syncNow(t, s, root)
	w, err := s.Workspace(ctx, root)
	if err != nil || len(w.Tags) != 1 || w.Tags[0] != "工作" || len(w.Aliases["topics/X.md"]) != 1 {
		t.Fatal(w, err)
	}
	if !slices.Equal(w.Relations, []string{"depends_on", "parent"}) {
		t.Fatalf("expected observed relations [depends_on parent], got %v", w.Relations)
	}
	if err := CreateFolder(root, "../outside"); !errors.Is(err, ErrInvalidEdit) {
		t.Fatal(err)
	}
	if _, err := s.RenameFolder(ctx, root, "topics", "topics/nested"); !errors.Is(err, ErrInvalidEdit) {
		t.Fatal(err)
	}
	prompt, err := SchemaPrompt(root, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Vault Structure", "topics/ (2 notes", "keys: aliases", "Observed relations: depends_on (1), parent (1)", "Observed tags: 工作"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("SchemaPrompt missing %q:\n%s", want, prompt)
		}
	}
	summary, err := SchemaSummary(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Folders: topics/ (2)", "Observed relations: depends_on, parent"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("SchemaSummary missing %q:\n%s", want, summary)
		}
	}
}
