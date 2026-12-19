package wuwei

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveVaultRevealTarget(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "projects", "wuwei")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(sub, "README.md")
	if err := os.WriteFile(note, []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, isDir, err := resolveVaultRevealTarget(root, "projects/wuwei/README.md")
	if err != nil || isDir || got != note {
		t.Fatalf("expected file %q, got %q (isDir=%v, err=%v)", note, got, isDir, err)
	}

	gotDir, isDir, err := resolveVaultRevealTarget(root, "projects/wuwei/")
	if err != nil || !isDir || gotDir != sub {
		t.Fatalf("expected dir %q, got %q (isDir=%v, err=%v)", sub, gotDir, isDir, err)
	}

	gotRoot, isDir, err := resolveVaultRevealTarget(root, "")
	if err != nil || !isDir || gotRoot != root {
		t.Fatalf("expected root %q, got %q (isDir=%v, err=%v)", root, gotRoot, isDir, err)
	}

	if _, _, err := resolveVaultRevealTarget(root, "../../etc/passwd"); err == nil {
		t.Fatalf("expected traversal rejection")
	}
}
