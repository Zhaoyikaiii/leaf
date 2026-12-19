package wuwei

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestParseGitPorcelainStatus(t *testing.T) {
	raw := "## main...origin/main [ahead 2, behind 1]\nM  notes/a.md\n M notes/b.md\n?? notes/new.md\nR  old.md -> moved/new.md\n"
	branch, upstream, ahead, behind, files := parseGitPorcelainStatus(raw)
	if branch != "main" || upstream != "origin/main" || ahead != 2 || behind != 1 {
		t.Fatalf("unexpected branch header: branch=%q upstream=%q ahead=%d behind=%d", branch, upstream, ahead, behind)
	}
	if len(files) != 4 {
		t.Fatalf("expected 4 files, got %d", len(files))
	}
	if files[0].Path != "notes/a.md" || !files[0].Staged || files[0].Status != "M" {
		t.Fatalf("unexpected file[0]: %+v", files[0])
	}
	if files[1].Path != "notes/b.md" || files[1].Staged {
		t.Fatalf("unexpected file[1]: %+v", files[1])
	}
	if files[2].Path != "notes/new.md" || files[2].Status != "??" || files[2].Staged {
		t.Fatalf("unexpected file[2]: %+v", files[2])
	}
	if files[3].Path != "moved/new.md" || !files[3].Staged {
		t.Fatalf("unexpected file[3]: %+v", files[3])
	}
}

func TestGitStatusCommitPushPullRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	tmp := t.TempDir()
	remote := filepath.Join(tmp, "remote.git")
	repo := filepath.Join(tmp, "vault")

	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}

	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(remote, "init", "--bare", "-b", "main")
	run(repo, "init", "-b", "main")
	run(repo, "config", "user.email", "test@wuwei.local")
	run(repo, "config", "user.name", "Wuwei Test")
	run(repo, "remote", "add", "origin", remote)

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Vault\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".obsidian"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".obsidian", "workspace.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(repo, "add", "README.md", ".obsidian/workspace.json")
	run(repo, "commit", "-m", "initial")
	run(repo, "push", "-u", "origin", "main")

	// Add .obsidian/ to .gitignore AFTER it was tracked: Wuwei should filter it from status/diff.
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".obsidian/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".obsidian", "workspace.json"), []byte("{\"changed\":true}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "note.md"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Vault Updated\nnew line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := InspectGitStatus(ctx, repo)
	if !st.Available || !st.IsRepo || st.Branch != "main" {
		t.Fatalf("unexpected git status: %+v", st)
	}
	for _, f := range st.Files {
		if f.Path == ".obsidian/workspace.json" {
			t.Fatalf("expected gitignored tracked file to be filtered out, got: %+v", st.Files)
		}
	}
	if len(st.Files) < 2 || st.Files[0].Path != "README.md" {
		t.Fatalf("expected markdown notes sorted first, got: %+v", st.Files)
	}

	diffRes := InspectGitDiff(ctx, repo)
	if !diffRes.IsRepo || len(diffRes.Files) < 2 || diffRes.HeadCommit == "" || diffRes.RepoName != "vault" {
		t.Fatalf("unexpected git diff: %+v", diffRes)
	}
	var sawReadme, sawNote bool
	for _, df := range diffRes.Files {
		if df.Path == "README.md" && df.Additions >= 2 && df.Deletions >= 1 && df.Patch != "" {
			sawReadme = true
		}
		if df.Path == "note.md" && df.Status == "??" && df.Additions == 2 {
			sawNote = true
		}
	}
	if !sawReadme || !sawNote {
		t.Fatalf("expected tracked and untracked diffs, got: %+v", diffRes.Files)
	}

	commitRes := RunGitCommit(ctx, repo, "add note", nil)
	if !commitRes.OK || commitRes.Commit == "" {
		t.Fatalf("commit failed: %+v", commitRes)
	}

	pushRes := RunGitPush(ctx, repo)
	if !pushRes.OK {
		t.Fatalf("push failed: %+v", pushRes)
	}

	pullRes := RunGitPull(ctx, repo)
	if !pullRes.OK {
		t.Fatalf("pull failed: %+v", pullRes)
	}
}
