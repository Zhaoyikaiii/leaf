// Package gitops manages a vault's Git repository through the Git CLI.
package gitops

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type GitStatus struct {
	IsRepo     bool     `json:"is_repo"`
	Branch     *string  `json:"branch"`
	RemoteURL  *string  `json:"remote_url"`
	DirtyFiles []string `json:"dirty_files"`
	HeadCommit *string  `json:"head_commit"`
}

type PullReport struct {
	Pulled         bool    `json:"pulled"`
	Remote         string  `json:"remote"`
	Branch         string  `json:"branch"`
	PreviousCommit *string `json:"previous_commit"`
	CurrentCommit  *string `json:"current_commit"`
	Message        string  `json:"message"`
}

func git(root string, args ...string) (string, error) {
	return gitWithEnv(root, nil, args...)
}

func gitWithEnv(root string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	// Repository discovery has the same exit code for several unrelated errors.
	// Use a stable diagnostic to distinguish a missing repository from those errors.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.Output()
	if err == nil {
		return string(out), nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return "", fmt.Errorf("Git was not found on PATH: %w", err)
	}
	var failure *exec.ExitError
	if errors.As(err, &failure) && len(failure.Stderr) > 0 {
		return "", fmt.Errorf("in %q, git %s failed: %s (%w)", root, args[0], strings.TrimSpace(string(failure.Stderr)), err)
	}
	return "", fmt.Errorf("in %q, git %s failed: %w", root, args[0], err)
}

func exitedWith(err error, code int) bool {
	var failure *exec.ExitError
	return errors.As(err, &failure) && failure.ExitCode() == code
}

// gitLine removes only the output terminator, preserving spaces in paths and URLs.
func gitLine(output string) string {
	return strings.TrimSuffix(strings.TrimSuffix(output, "\n"), "\r")
}

// EnsureRepo initializes the vault unless it already has a .git directory or file.
func EnsureRepo(vaultRoot string, branch string) (bool, error) {
	path := filepath.Join(vaultRoot, ".git")
	_, err := os.Lstat(path)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("cannot inspect %q: %w", path, err)
	}
	if _, err := git(vaultRoot, "init", "-b", branch); err != nil {
		return false, fmt.Errorf("cannot initialize repository with branch %q: %w", branch, err)
	}
	return true, nil
}

// ConfigureRemote adds a named remote or updates its fetch URL.
func ConfigureRemote(vaultRoot string, remote string, url string) error {
	if strings.TrimSpace(remote) == "" || strings.TrimSpace(url) == "" {
		return errors.New("Git remote name and URL must be nonempty")
	}
	current, err := RemoteURL(vaultRoot, remote)
	if err != nil {
		return err
	}
	action := "add"
	if current != nil {
		action = "set-url"
	}
	_, err = git(vaultRoot, "remote", action, "--", remote, url)
	if err != nil {
		return fmt.Errorf("cannot configure remote %q: %w", remote, err)
	}
	return nil
}

// RemoteURL returns nil if the named remote does not exist.
func RemoteURL(vaultRoot string, remote string) (*string, error) {
	out, err := git(vaultRoot, "remote", "get-url", "--", remote)
	if exitedWith(err, 2) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read remote %q (check git remote -v): %w", remote, err)
	}
	url := gitLine(out)
	return &url, nil
}

func headCommit(root string) (*string, error) {
	out, err := git(root, "rev-parse", "--verify", "--quiet", "HEAD")
	if exitedWith(err, 1) { // An unborn branch has no commit yet.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	commit := gitLine(out)
	return &commit, nil
}

// Status reports worktree-relative paths from the repository root. Renames
// and copies report their destination. A detached HEAD has no Branch.
func Status(vaultRoot string, remote string) (GitStatus, error) {
	status := GitStatus{DirtyFiles: []string{}}
	inside, err := git(vaultRoot, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) && strings.HasPrefix(string(failure.Stderr), "fatal: not a git repository (or any") {
			return status, nil
		}
		return GitStatus{}, fmt.Errorf("cannot inspect the working tree: %w", err)
	}
	if gitLine(inside) != "true" {
		return status, nil
	}
	status.IsRepo = true
	ref, err := git(vaultRoot, "symbolic-ref", "--quiet", "HEAD")
	if err == nil {
		branch := strings.TrimPrefix(gitLine(ref), "refs/heads/")
		status.Branch = &branch
	} else if !exitedWith(err, 1) {
		return GitStatus{}, err
	}
	status.RemoteURL, err = RemoteURL(vaultRoot, remote)
	if err != nil {
		return GitStatus{}, err
	}
	out, err := git(vaultRoot, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return GitStatus{}, err
	}
	for out != "" {
		entry, rest, ok := strings.Cut(out, "\x00")
		if !ok || len(entry) < 4 || entry[2] != ' ' {
			return GitStatus{}, errors.New("cannot parse working tree status (check git status)")
		}
		status.DirtyFiles = append(status.DirtyFiles, entry[3:])
		out = rest
		if strings.ContainsAny(entry[:2], "RC") {
			// In -z format the source is a separate NUL-terminated field.
			_, out, ok = strings.Cut(out, "\x00")
			if !ok {
				return GitStatus{}, errors.New("original path missing from Git status")
			}
		}
	}
	status.HeadCommit, err = headCommit(vaultRoot)
	if err != nil {
		return GitStatus{}, err
	}
	return status, nil
}

type PullOption int

// CallerWillSync defers leaf's post-merge sync to the enclosing vault workflow.
const CallerWillSync PullOption = 1

// PullRebase pulls the named branch onto the current branch. Pulled indicates
// a successful pull, including when the branch was already up to date.
func PullRebase(vaultRoot string, remote string, branch string, autoStash bool, opts ...PullOption) (PullReport, error) {
	report := PullReport{Remote: remote, Branch: branch}
	if strings.TrimSpace(branch) == "" || strings.TrimSpace(remote) == "" {
		return report, errors.New("Git remote and branch names are required for pull")
	}
	url, err := RemoteURL(vaultRoot, remote)
	if err != nil {
		return report, err
	}
	if url == nil {
		return report, fmt.Errorf("Git remote %q is missing (add it with git remote add)", remote)
	}
	report.PreviousCommit, err = headCommit(vaultRoot)
	if err != nil {
		return report, err
	}
	args := []string{"pull", "--rebase"}
	if autoStash {
		args = append(args, "--autostash")
	}
	var env []string
	if slices.Contains(opts, CallerWillSync) {
		root, err := filepath.Abs(vaultRoot)
		if err != nil {
			return report, err
		}
		env = []string{pullingVaultEnv + "=" + root}
	}
	out, err := gitWithEnv(vaultRoot, env, append(args, "--", remote, branch)...)
	if err != nil {
		return report, fmt.Errorf("cannot pull from remote %q, branch %q: %w", remote, branch, err)
	}
	report.Pulled = true
	report.Message = strings.TrimSpace(out)
	if report.Message == "" {
		report.Message = fmt.Sprintf("pulled from remote %q, branch %q", remote, branch)
	}
	report.CurrentCommit, err = headCommit(vaultRoot)
	return report, err
}

const pullingVaultEnv = "LEAF_PULLING_VAULT"

// InSyncPull identifies a leaf sync launched by the same vault's Git hook.
// Its parent already holds the file lock and will index after Git returns.
func InSyncPull(root string) bool {
	parent := os.Getenv(pullingVaultEnv)
	if parent == "" {
		return false
	}
	a, err := os.Stat(parent)
	if err != nil {
		return false
	}
	b, err := os.Stat(root)
	return err == nil && os.SameFile(a, b)
}

const hookMarker = "# leaf-auto-sync"
const hookBlock = hookMarker + "\n" + `if command -v leaf >/dev/null 2>&1; then
    leaf sync --no-pull
fi
`

// InstallPostMergeHook installs the sync hook in the shared Git directory so
// that linked worktrees use the same hook.
func InstallPostMergeHook(vaultRoot string) (string, error) {
	out, err := git(vaultRoot, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := gitLine(out)
	if !filepath.IsAbs(common) {
		common = filepath.Join(vaultRoot, common)
	}
	dir := filepath.Join(common, "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("cannot create Git hooks directory %q: %w", dir, err)
	}
	path := filepath.Join(dir, "post-merge")
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("cannot read existing Git hook %q: %w", path, err)
	}
	body := strings.ReplaceAll(string(old), "\r\n", "\n")
	if body == "" {
		body = "#!/bin/sh\n"
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if !strings.Contains("\n"+body, "\n"+hookMarker+"\n") {
		body += hookBlock
	}
	if body != string(old) {
		if err := writeHook(path, body); err != nil {
			return "", fmt.Errorf("cannot install Git hook %q: %w", path, err)
		}
	} else if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o755); err != nil {
			return "", fmt.Errorf("cannot set executable permissions on Git hook %q: %w", path, err)
		}
	}
	return path, nil
}

// Replace the hook only after its contents and permissions are ready.
func writeHook(path, body string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".post-merge-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(body)
	if err == nil && runtime.GOOS != "windows" {
		err = file.Chmod(0o755)
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
