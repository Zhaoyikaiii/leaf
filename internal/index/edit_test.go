package index

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCreateAndArchiveNeverOverwrite(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "ignore: {paths: ['private']}")
	content := "# Created"
	for _, path := range []string{"../outside.md", "private/new.md", "note.txt"} {
		if _, err := s.CreateNote(ctx, root, CreateRequest{Path: path, Content: &content}); !errors.Is(err, ErrInvalidEdit) {
			t.Fatalf("created invalid path %q: %v", path, err)
		}
	}
	result, err := s.CreateNote(ctx, root, CreateRequest{Path: "inbox/new.md", Content: &content})
	if err != nil || !result.Updated {
		t.Fatal(result, err)
	}
	other := "different"
	if _, err := s.CreateNote(ctx, root, CreateRequest{Path: result.Path, Content: &other}); !errors.Is(err, ErrNoteExists) {
		t.Fatal(err)
	}
	write(t, root, "archive/existing.md", other)
	syncNow(t, s, root)
	archive := ArchiveRequest{Path: result.Path, ExpectedHash: result.ContentHash, Destination: "archive/existing.md"}
	if _, err := s.ArchiveNote(ctx, root, archive); !errors.Is(err, ErrNoteExists) {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "archive", "existing.md")); err != nil || string(raw) != other {
		t.Fatal(string(raw), err)
	}
	archive.Destination = "archive/new.md"
	archive.ExpectedHash = digest([]byte(other))
	var conflict *HashConflict
	if _, err := s.ArchiveNote(ctx, root, archive); !errors.As(err, &conflict) || conflict.ContentHash != result.ContentHash {
		t.Fatal(err)
	}
	archive.ExpectedHash = result.ContentHash
	moved, err := s.ArchiveNote(ctx, root, archive)
	if err != nil || moved.Path != archive.Destination || moved.SourcePath != archive.Path {
		t.Fatal(moved, err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(archive.Path))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(moved.Path))); err != nil || string(raw) != content {
		t.Fatal(string(raw), err)
	}
}

func TestConcurrentCreatePublishesOneCompleteNote(t *testing.T) {
	s, root := fixture(t)
	type outcome struct {
		content string
		result  EditResult
		err     error
	}
	start, done := make(chan struct{}), make(chan outcome, 2)
	for _, content := range []string{"# First", "# Second"} {
		go func() {
			<-start
			got, err := s.CreateNote(t.Context(), root, CreateRequest{Path: "inbox/draft.md", Content: &content})
			done <- outcome{content, got, err}
		}()
	}
	close(start)
	first, second := <-done, <-done
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !first.result.Updated || !errors.Is(second.err, ErrNoteExists) {
		t.Fatal(first, second)
	}
	raw, err := os.ReadFile(filepath.Join(root, "inbox", "draft.md"))
	if err != nil || string(raw) != first.content {
		t.Fatal(string(raw), err)
	}
}

func TestCreateFallbackRequiresAnUnsupportedLink(t *testing.T) {
	s, root := fixture(t)
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	linkErr := &os.LinkError{Op: "link", Old: "staged.tmp", New: "note.md", Err: syscall.ENOTSUP}
	const path, content = "note.md", "# 笔记"
	if err := s.createOnLinkError(t.Context(), dir, path, content, fs.ErrPermission, false); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.createOnLinkError(ctx, dir, path, content, linkErr, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := dir.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := s.createOnLinkError(t.Context(), dir, path, content, linkErr, false); err != nil {
		t.Fatal(err)
	}
	if err := s.createOnLinkError(t.Context(), dir, path, "overwritten", linkErr, false); !errors.Is(err, ErrNoteExists) {
		t.Fatal(err)
	}
	if raw, err := dir.ReadFile(path); err != nil || string(raw) != content {
		t.Fatal(string(raw), err)
	}
}

func TestPatchRejectsAmbiguousTextAndPreservesLineEndings(t *testing.T) {
	s, root := fixture(t)
	original := "# Note\r\nbanana\r\nunique\r\n"
	write(t, root, "note.md", original)
	syncNow(t, s, root)
	newText := "changed"
	for _, old := range []string{"ana", "missing"} {
		edit := EditRequest{Path: "note.md", ExpectedHash: digest([]byte(original)), OldText: &old, NewText: &newText}
		if _, err := s.EditNote(t.Context(), root, edit); !errors.Is(err, ErrInvalidEdit) {
			t.Fatal(err)
		}
	}
	old := "unique"
	edit := EditRequest{Path: "note.md", ExpectedHash: digest([]byte(original)), OldText: &old, NewText: &newText}
	result, err := s.EditNote(t.Context(), root, edit)
	if err != nil || !result.Updated {
		t.Fatal(result, err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "note.md")); err != nil || string(raw) != "# Note\r\nbanana\r\nchanged\r\n" {
		t.Fatal(string(raw), err)
	}
	var conflict *HashConflict
	if _, err := s.EditNote(t.Context(), root, edit); !errors.As(err, &conflict) || conflict.ContentHash != result.ContentHash {
		t.Fatal(err)
	}
}

func TestEditSerializesAcrossStoresSharingCache(t *testing.T) {
	root, cache := t.TempDir(), filepath.Join(t.TempDir(), "notes.sqlite")
	a, err := Open(cache)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	write(t, root, "note.md", "# Initial")
	syncNow(t, a, root)
	b, err := Open(cache)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	type outcome struct {
		result EditResult
		err    error
	}
	done := make(chan outcome, 2)
	for i, store := range []*Store{a, b} {
		go func() {
			text := []string{"# Edit from A", "# Edit from B"}[i]
			result, err := store.EditNote(t.Context(), root, EditRequest{
				Path: "note.md", ExpectedHash: digest([]byte("# Initial")), Content: &text,
			})
			done <- outcome{result, err}
		}()
	}
	first, second := <-done, <-done
	if first.err != nil {
		first, second = second, first
	}
	var conflict *EditConflict
	if first.err != nil || !first.result.Updated || !errors.As(second.err, &conflict) || conflict.ContentHash != first.result.ContentHash {
		t.Fatal(first, second)
	}
	files, err := os.ReadDir(root)
	if err != nil || len(files) != 1 || files[0].Name() != "note.md" {
		t.Fatal(files, err)
	}
}
