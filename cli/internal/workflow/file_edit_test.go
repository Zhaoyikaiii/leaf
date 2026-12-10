package workflow

import (
	"os"
	"path/filepath"
	"testing"
)

// Even a path that returns to the same test directory must never leave the
// root during resolution. Exercise reads, both edit modes and their rollback.
func TestWorkflowFilesStayRooted(t *testing.T) {
	vault := t.TempDir()
	root, err := os.OpenRoot(vault)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "note.md"
	before := "original"
	if err := root.WriteFile(name, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	rel := "../" + filepath.Base(vault) + "/"
	if _, err := readVaultFile(vault, rel+name); err == nil {
		t.Fatal("read accepted a path crossing the vault boundary")
	}
	for _, edit := range []fileEdit{
		{relPath: rel + name, before: &before, after: "changed"},
		{relPath: rel + "new.md", after: "created"},
	} {
		if err := edit.apply(root); err == nil {
			t.Fatal("apply accepted a path crossing the vault boundary")
		}
	}
	for _, edit := range []fileEdit{
		{relPath: rel + name, before: new(string), after: before},
		{relPath: rel + name, after: before},
	} {
		if err := edit.restore(root); err == nil {
			t.Fatal("rollback accepted a path crossing the vault boundary")
		}
	}
	if got, err := root.ReadFile(name); err != nil || string(got) != before {
		t.Fatalf("original note changed: %q, %v", got, err)
	}
}
