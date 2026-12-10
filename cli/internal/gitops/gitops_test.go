package gitops

import (
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func isolateGit(t *testing.T) {
	t.Helper()
	// A test can itself run inside a Git hook with these variables set.
	for _, key := range []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE",
		"GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_ALLOW_PROTOCOL",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(home))
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_ATTR_NOSYSTEM", "1")
	t.Setenv("GIT_TEMPLATE_DIR", t.TempDir())
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("GIT_AUTHOR_NAME", "Forest Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Forest Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.invalid")
}

func gitCommand(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, root, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, root, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func fileRemoteURL(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // A drive-qualified path becomes file:///C:/...
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func wantString(t *testing.T, label string, got *string, want string) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s is nil, want %q", label, want)
	}
	if *got != want {
		t.Errorf("%s = %q, want %q", label, *got, want)
	}
}

func TestEnsureRepo(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	for _, tc := range []struct {
		branch  string
		created bool
	}{
		{"vault-main", true},
		{"different-branch", false},
	} {
		created, err := EnsureRepo(root, tc.branch)
		if err != nil || created != tc.created {
			t.Fatalf("EnsureRepo(%q) = %t, %v; want %t, nil", tc.branch, created, err, tc.created)
		}
		if branch := gitCommand(t, root, "symbolic-ref", "--short", "HEAD"); branch != "vault-main" {
			t.Fatalf("current branch = %q, want vault-main", branch)
		}
	}
}

func TestConfigureRemote(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	gitCommand(t, root, "init", "-b", "notes")
	if got, err := RemoteURL(root, "upstream"); got != nil || err != nil {
		t.Fatalf("absent RemoteURL = %v, %v; want nil, nil", got, err)
	}
	for _, target := range []string{"first remote.git", "replacement.git"} {
		address := fileRemoteURL(filepath.Join(t.TempDir(), target))
		if err := ConfigureRemote(root, "upstream", address); err != nil {
			t.Fatal(err)
		}
		got, err := RemoteURL(root, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		wantString(t, "RemoteURL", got, address)
		if actual := gitCommand(t, root, "remote", "get-url", "upstream"); actual != address {
			t.Errorf("configured URL = %q, want %q", actual, address)
		}
	}
	for _, tc := range []struct{ name, root, remote, url string }{
		{"empty name", root, "", "repo.git"},
		{"empty URL", root, "upstream", ""},
		{"outside repository", t.TempDir(), "upstream", "repo.git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ConfigureRemote(tc.root, tc.remote, tc.url); err == nil {
				t.Fatal("ConfigureRemote succeeded, want an error")
			}
		})
	}
}

func TestStatus(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	status, err := Status(root, "vault")
	if err != nil || status.IsRepo || status.Branch != nil || status.RemoteURL != nil || status.HeadCommit != nil || len(status.DirtyFiles) != 0 {
		t.Fatalf("outside repository: Status = %+v, %v", status, err)
	}
	broken := t.TempDir()
	writeTestFile(t, broken, ".git", "gitdir: missing-directory\n")
	if _, err := Status(broken, "vault"); err == nil {
		t.Fatal("Status ignored a broken worktree link")
	}
	gitCommand(t, root, "init", "-b", "notes")
	status, err = Status(root, "vault")
	if err != nil || !status.IsRepo || status.HeadCommit != nil || status.RemoteURL != nil || len(status.DirtyFiles) != 0 {
		t.Fatalf("unborn repository: Status = %+v, %v", status, err)
	}
	wantString(t, "unborn branch", status.Branch, "notes")

	for _, tc := range []struct {
		name     string
		edit     func(t *testing.T, root string)
		dirty    []string
		detached bool
	}{
		{name: "clean"},
		{name: "modified", edit: func(t *testing.T, root string) {
			writeTestFile(t, root, "tracked.md", "edited\n")
		}, dirty: []string{"tracked.md"}},
		{name: "untracked", edit: func(t *testing.T, root string) {
			writeTestFile(t, root, " draft α.md", "new\n")
		}, dirty: []string{" draft α.md"}},
		{name: "staged rename and another file", edit: func(t *testing.T, root string) {
			gitCommand(t, root, "mv", "tracked.md", "renamed note.md")
			writeTestFile(t, root, "untracked.md", "new\n")
		}, dirty: []string{"renamed note.md", "untracked.md"}},
		{name: "detached", edit: func(t *testing.T, root string) {
			gitCommand(t, root, "checkout", "--detach")
		}, detached: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			gitCommand(t, root, "init", "-b", "notes")
			address := fileRemoteURL(filepath.Join(root, "remote.git"))
			gitCommand(t, root, "remote", "add", "vault", address)
			writeTestFile(t, root, "tracked.md", "initial\n")
			gitCommand(t, root, "add", "tracked.md")
			gitCommand(t, root, "commit", "-m", "initial")
			if tc.edit != nil {
				tc.edit(t, root)
			}
			status, err := Status(root, "vault")
			if err != nil || !status.IsRepo {
				t.Fatalf("Status = %+v, %v", status, err)
			}
			if tc.detached {
				if status.Branch != nil {
					t.Errorf("detached branch = %q, want nil", *status.Branch)
				}
			} else {
				wantString(t, "branch", status.Branch, "notes")
			}
			wantString(t, "remote URL", status.RemoteURL, address)
			wantString(t, "HEAD", status.HeadCommit, gitCommand(t, root, "rev-parse", "HEAD"))
			dirty := slices.Clone(status.DirtyFiles)
			slices.Sort(dirty)
			if !slices.Equal(dirty, tc.dirty) {
				t.Errorf("dirty files = %q, want %q", dirty, tc.dirty)
			}
		})
	}
}

// The first clone publishes changes and the second has its own local history.
func twoClones(t *testing.T) (writer, reader string) {
	t.Helper()
	root := t.TempDir()
	bare := filepath.Join(root, "shared vault.git")
	gitCommand(t, root, "init", "--bare", "-b", "notes", bare)
	address := fileRemoteURL(bare)
	var cloneOptions []string
	if runtime.GOOS == "windows" {
		// Git's ordinary local transport starts sh.exe on Windows. The ext
		// transport starts the same Git services directly in a restricted shell.
		escapedPath := strings.NewReplacer("%", "%%", " ", "% ").Replace(filepath.ToSlash(bare))
		address = "ext::git %s " + escapedPath
		cloneOptions = []string{"-c", "protocol.ext.allow=always"}
	}
	writer = filepath.Join(root, "writer")
	reader = filepath.Join(root, "reader")
	gitCommand(t, root, append(slices.Clone(cloneOptions), "clone", "--origin", "vault", address, writer)...)
	if runtime.GOOS == "windows" {
		gitCommand(t, writer, "config", "protocol.ext.allow", "always")
	}
	gitCommand(t, writer, "symbolic-ref", "HEAD", "refs/heads/notes")
	writeTestFile(t, writer, "draft.md", "initial\n")
	gitCommand(t, writer, "add", "draft.md")
	gitCommand(t, writer, "commit", "-m", "seed")
	gitCommand(t, writer, "push", "vault", "notes")
	gitCommand(t, root, append(slices.Clone(cloneOptions), "clone", "--origin", "vault", "--branch", "notes", address, reader)...)
	if runtime.GOOS == "windows" {
		gitCommand(t, reader, "config", "protocol.ext.allow", "always")
	}
	return writer, reader
}

func TestPullRebase(t *testing.T) {
	isolateGit(t)
	for _, tc := range []struct {
		name                      string
		dirty, autostash, success bool
	}{
		{"clean diverged branch", false, false, true},
		{"dirty with autostash", true, true, true},
		{"dirty without autostash", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer, reader := twoClones(t)
			writeTestFile(t, writer, "published.md", "remote change\n")
			gitCommand(t, writer, "add", "published.md")
			gitCommand(t, writer, "commit", "-m", "publish")
			gitCommand(t, writer, "push", "vault", "notes")
			upstream := gitCommand(t, writer, "rev-parse", "HEAD")

			writeTestFile(t, reader, "local.md", "local commit\n")
			gitCommand(t, reader, "add", "local.md")
			gitCommand(t, reader, "commit", "-m", "local work")
			before := gitCommand(t, reader, "rev-parse", "HEAD")
			if tc.dirty {
				writeTestFile(t, reader, "draft.md", "work in progress\n")
			}
			report, err := PullRebase(reader, "vault", "notes", tc.autostash)
			after := gitCommand(t, reader, "rev-parse", "HEAD")
			if tc.dirty && readTestFile(t, filepath.Join(reader, "draft.md")) != "work in progress\n" {
				t.Error("uncommitted work changed")
			}
			if !tc.success {
				if err == nil || report.Pulled || after != before {
					t.Errorf("dirty pull without autostash = %+v, %v; HEAD %s, want %s", report, err, after, before)
				}
				return
			}
			if err != nil || !report.Pulled || report.Remote != "vault" || report.Branch != "notes" || report.Message == "" {
				t.Fatalf("pull report = %+v, %v", report, err)
			}
			wantString(t, "previous commit", report.PreviousCommit, before)
			wantString(t, "current commit", report.CurrentCommit, after)
			if parent := gitCommand(t, reader, "rev-parse", "HEAD^"); parent != upstream {
				t.Errorf("rebased commit parent = %s, want %s", parent, upstream)
			}
			if local := readTestFile(t, filepath.Join(reader, "local.md")); local != "local commit\n" {
				t.Errorf("rebased local file = %q", local)
			}
			if stash := gitCommand(t, reader, "stash", "list"); stash != "" {
				t.Errorf("unexpected remaining stash: %s", stash)
			}
		})
	}
}

func TestPullRebaseRejectsInvalidTarget(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	gitCommand(t, root, "init", "-b", "notes")
	gitCommand(t, root, "remote", "add", "vault", fileRemoteURL(filepath.Join(root, "vault.git")))
	for _, tc := range []struct{ name, remote, branch, errorText string }{
		{"missing remote", "unconfigured", "notes", "unconfigured"},
		{"empty branch", "vault", "", "branch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracePath := filepath.Join(t.TempDir(), "git-trace.jsonl")
			t.Setenv("GIT_TRACE2_EVENT", tracePath)
			report, err := PullRebase(root, tc.remote, tc.branch, true)
			if err == nil || !strings.Contains(err.Error(), tc.errorText) || report.Pulled {
				t.Fatalf("PullRebase = %+v, %v; want error containing %q", report, err, tc.errorText)
			}
			checkNoGitPull(t, tracePath)
		})
	}
}

func checkNoGitPull(t *testing.T, tracePath string) {
	t.Helper()
	trace, err := os.ReadFile(tracePath)
	if os.IsNotExist(err) {
		return // A preflight check may return before executing any Git command.
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(trace)), "\n") {
		var event struct {
			Event string
			Argv  []string
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event.Event == "start" && slices.Contains(event.Argv, "pull") {
			t.Errorf("invalid target triggered git pull: %v", event.Argv)
		}
	}
}

func TestInstallPostMergeHook(t *testing.T) {
	isolateGit(t)
	for _, tc := range []struct {
		name, existing string
		linked         bool
	}{
		{name: "fresh"},
		{name: "append existing hook", existing: "#!/bin/sh\nprintf 'original\\n'"},
		{name: "normalize existing CRLF", existing: "#!/bin/sh\r\nprintf 'original\\n'\r\n"},
		{name: "linked worktree", linked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			gitCommand(t, root, "init", "-b", "notes")
			path := filepath.Join(root, ".git", "hooks", "post-merge")
			if tc.linked {
				gitCommand(t, root, "commit", "--allow-empty", "-m", "initial")
				linked := filepath.Join(t.TempDir(), "linked")
				gitCommand(t, root, "worktree", "add", "-b", "linked-notes", linked)
				root = linked
			}
			if tc.existing != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, filepath.Dir(path), filepath.Base(path), tc.existing)
			}
			gotPath, err := InstallPostMergeHook(root)
			if err != nil {
				t.Fatal(err)
			}
			// Git may expand Windows short directory names in its common-dir output.
			gotFile, err := os.Stat(gotPath)
			if err != nil {
				t.Fatal(err)
			}
			wantFile, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(gotFile, wantFile) {
				t.Fatalf("installed hook %q and expected hook %q refer to different files", gotPath, path)
			}
			hook := readTestFile(t, path)
			if !strings.HasPrefix(hook, "#!/bin/sh\n") || strings.Contains(hook, "\r") || !strings.HasSuffix(hook, "\n") {
				t.Errorf("unexpected shell header or line endings: %q", hook)
			}
			preserved := strings.TrimSuffix(strings.ReplaceAll(tc.existing, "\r\n", "\n"), "\n")
			if tc.existing != "" && !strings.HasPrefix(hook, preserved+"\n") {
				t.Errorf("existing hook was altered: %q", hook)
			}
			if !strings.Contains(hook, "command -v leaf") || strings.Count(hook, "leaf sync --no-pull") != 1 {
				t.Errorf("unexpected hook contents: %q", hook)
			}
			markers := 0
			for _, line := range strings.Split(hook, "\n") {
				if line == "# leaf-auto-sync" {
					markers++
				}
			}
			if markers != 1 {
				t.Errorf("found %d marker lines, want 1: %q", markers, hook)
			}
			if runtime.GOOS != "windows" {
				checkHookPermissions(t, path)
				if err := os.Chmod(path, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := InstallPostMergeHook(root); err != nil {
				t.Fatal(err)
			}
			if again := readTestFile(t, path); again != hook {
				t.Errorf("reinstall changed hook: %q", again)
			}
			if runtime.GOOS != "windows" {
				checkHookPermissions(t, path)
			}
		})
	}
}

func checkHookPermissions(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o755 {
		t.Errorf("hook mode = %04o, want 0755", mode)
	}
}
