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
		return "", fmt.Errorf("找不到 Git，请安装 Git 并将 git 加入 PATH：%w", err)
	}
	var failure *exec.ExitError
	if errors.As(err, &failure) && len(failure.Stderr) > 0 {
		return "", fmt.Errorf("在 %q 执行 git %s 失败：%s（%w）", root, args[0], strings.TrimSpace(string(failure.Stderr)), err)
	}
	return "", fmt.Errorf("在 %q 执行 git %s 失败，请检查目录与 Git 配置：%w", root, args[0], err)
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
		return false, fmt.Errorf("无法检查 %q，请确认目录可访问：%w", path, err)
	}
	if _, err := git(vaultRoot, "init", "-b", branch); err != nil {
		return false, fmt.Errorf("无法初始化仓库，请检查目录写权限和分支名 %q：%w", branch, err)
	}
	return true, nil
}

// ConfigureRemote adds a named remote or updates its fetch URL.
func ConfigureRemote(vaultRoot string, remote string, url string) error {
	if strings.TrimSpace(remote) == "" || strings.TrimSpace(url) == "" {
		return errors.New("请提供非空的 Git 远端名称和地址")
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
		return fmt.Errorf("无法配置远端 %q，请检查远端名称和 .git/config 写权限：%w", remote, err)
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
		return nil, fmt.Errorf("无法读取远端 %q，请用 git remote -v 检查仓库配置：%w", remote, err)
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
		return GitStatus{}, fmt.Errorf("无法检查工作区，请确认目录和 .git 可访问：%w", err)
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
			return GitStatus{}, errors.New("无法解析 Git 状态，请运行 git status 检查工作区")
		}
		status.DirtyFiles = append(status.DirtyFiles, entry[3:])
		out = rest
		if strings.ContainsAny(entry[:2], "RC") {
			// In -z format the source is a separate NUL-terminated field.
			_, out, ok = strings.Cut(out, "\x00")
			if !ok {
				return GitStatus{}, errors.New("Git 状态缺少原路径，请运行 git status 检查工作区")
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
		return report, errors.New("拉取前请提供非空的 Git 远端名称和分支名")
	}
	url, err := RemoteURL(vaultRoot, remote)
	if err != nil {
		return report, err
	}
	if url == nil {
		return report, fmt.Errorf("未配置 Git 远端 %q，请先使用 git remote add 添加远端", remote)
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
		return report, fmt.Errorf("拉取 %q 的分支 %q 失败，请检查远端和 git status：%w", remote, branch, err)
	}
	report.Pulled = true
	report.Message = strings.TrimSpace(out)
	if report.Message == "" {
		report.Message = fmt.Sprintf("已从远端 %q 拉取分支 %q", remote, branch)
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
		return "", fmt.Errorf("无法创建 Git 钩子目录 %q，请检查目录权限：%w", dir, err)
	}
	path := filepath.Join(dir, "post-merge")
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("无法读取已有钩子 %q，请检查文件权限：%w", path, err)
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
			return "", fmt.Errorf("无法安装钩子 %q，请检查目录权限：%w", path, err)
		}
	} else if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o755); err != nil {
			return "", fmt.Errorf("无法为钩子 %q 设置执行权限：%w", path, err)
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
