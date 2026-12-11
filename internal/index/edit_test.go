package index

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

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
