package index

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBatchRollbackPreservesConcurrentSave(t *testing.T) {
	_, root := fixture(t)
	const original, batch, external = "# original\n", "# from batch\n", "# saved externally\n"
	write(t, root, "Edit.md", original)
	write(t, root, "Restore.md", original)
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	writes := []noteWrite{
		{path: "Edit.md", expected: digest([]byte(original)), content: batch},
		{path: "Create.md", content: batch},
		{path: "Restore.md", expected: digest([]byte(original)), content: batch},
		{path: "Remove.md", content: batch},
	}
	err = publishWrites(t.Context(), dir, writes, func() error {
		// Mimic a save in place and an editor that replaces the file by rename.
		if err := os.WriteFile(filepath.Join(root, "Edit.md"), []byte(external), 0600); err != nil {
			return err
		}
		write(t, root, "replacement.tmp", batch)
		if err := dir.Rename("replacement.tmp", "Create.md"); err != nil {
			return err
		}
		return ErrNoteExists
	})
	if !errors.Is(err, ErrNoteExists) || !strings.Contains(err.Error(), "Edit.md") || !strings.Contains(err.Error(), "Create.md") {
		t.Fatalf("missing rollback conflicts: %v", err)
	}
	for name, want := range map[string]string{"Edit.md": external, "Create.md": batch, "Restore.md": original} {
		if got, err := dir.ReadFile(name); err != nil || string(got) != want {
			t.Fatalf("%s after rollback: %q, %v", name, got, err)
		}
	}
	if _, err := dir.Stat("Remove.md"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created file left behind: %v", err)
	}
	backups, err := filepath.Glob(filepath.Join(root, ".wuwei-*.tmp"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected only the original backup: %v %v", backups, err)
	}
	if raw, err := os.ReadFile(backups[0]); err != nil || string(raw) != original {
		t.Fatalf("original backup: %q %v", raw, err)
	}
}
