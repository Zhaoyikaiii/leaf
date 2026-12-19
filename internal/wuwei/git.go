package wuwei

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GitFileStatus describes one modified, staged, or untracked path in the vault repository.
type GitFileStatus struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Staged bool   `json:"staged"`
}

// GitStatus summarizes repository state for the active vault root.
type GitStatus struct {
	Available bool            `json:"available"`
	IsRepo    bool            `json:"is_repo"`
	RepoRoot  string          `json:"repo_root,omitempty"`
	Branch    string          `json:"branch,omitempty"`
	Upstream  string          `json:"upstream,omitempty"`
	Ahead     int             `json:"ahead"`
	Behind    int             `json:"behind"`
	Files     []GitFileStatus `json:"files,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// GitActionResult reports the outcome of a git pull, commit, or push operation.
type GitActionResult struct {
	OK      bool   `json:"ok"`
	Action  string `json:"action"` // "pull" | "commit" | "push"
	Branch  string `json:"branch,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Summary string `json:"summary"`
	Output  string `json:"output,omitempty"`
	Error   string `json:"error,omitempty"`
}

// GitDiffFile holds the unified diff patch and line stats for a single changed path.
type GitDiffFile struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Patch     string `json:"patch"`
}

// GitDiffResult aggregates unified diffs for all working-tree and staged changes.
type GitDiffResult struct {
	Available  bool          `json:"available"`
	IsRepo     bool          `json:"is_repo"`
	RepoName   string        `json:"repo_name,omitempty"`
	Branch     string        `json:"branch,omitempty"`
	HeadCommit string        `json:"head_commit,omitempty"`
	Files      []GitDiffFile `json:"files,omitempty"`
	Error      string        `json:"error,omitempty"`
}

func runGitCommand(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return "", errors.New("未检测到 git 可执行文件")
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(tctx, gitBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	hideGitWindow(cmd)

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err = cmd.Run()
	out := strings.TrimSpace(buf.String())
	if err != nil {
		if tctx.Err() == context.DeadlineExceeded {
			return out, errors.New("git 命令执行超时")
		}
		if out != "" {
			return out, errors.New(out)
		}
		return out, err
	}
	return out, nil
}

func parseGitPorcelainStatus(raw string) (branch, upstream string, ahead, behind int, files []GitFileStatus) {
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			header := strings.TrimPrefix(line, "## ")
			// Strip optional bracketed tracking info: "main...origin/main [ahead 2, behind 1]"
			if idx := strings.Index(header, " ["); idx != -1 && strings.HasSuffix(header, "]") {
				track := header[idx+2 : len(header)-1]
				header = header[:idx]
				for _, part := range strings.Split(track, ",") {
					part = strings.TrimSpace(part)
					if n, ok := strings.CutPrefix(part, "ahead "); ok {
						ahead, _ = strconv.Atoi(strings.TrimSpace(n))
					} else if n, ok := strings.CutPrefix(part, "behind "); ok {
						behind, _ = strconv.Atoi(strings.TrimSpace(n))
					}
				}
			}
			header = strings.TrimPrefix(header, "No commits yet on ")
			header = strings.TrimPrefix(header, "Initial commit on ")
			if b, u, ok := strings.Cut(header, "..."); ok {
				branch = strings.TrimSpace(b)
				upstream = strings.TrimSpace(u)
			} else {
				branch = strings.TrimSpace(header)
			}
			continue
		}
		if len(line) < 4 {
			continue
		}
		xy := line[:2]
		path := strings.TrimSpace(line[3:])
		// Handle quoted or renamed paths ("old -> new").
		if _, renamed, ok := strings.Cut(path, " -> "); ok {
			path = strings.TrimSpace(renamed)
		}
		path = strings.Trim(path, `"`)
		staged := xy[0] != ' ' && xy[0] != '?'
		code := strings.TrimSpace(xy)
		if code == "" {
			code = "M"
		}
		files = append(files, GitFileStatus{
			Path:   filepath.ToSlash(path),
			Status: code,
			Staged: staged,
		})
	}
	return branch, upstream, ahead, behind, files
}

func filterGitIgnored(ctx context.Context, repoRoot string, files []GitFileStatus) []GitFileStatus {
	if len(files) == 0 {
		return files
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return files
	}
	tctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	var stdin bytes.Buffer
	for _, f := range files {
		stdin.WriteString(f.Path)
		stdin.WriteByte('\n')
	}
	cmd := exec.CommandContext(tctx, gitBin, "check-ignore", "--no-index", "--stdin")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	cmd.Stdin = &stdin
	hideGitWindow(cmd)

	out, _ := cmd.Output()
	if len(out) == 0 {
		return files
	}
	ignored := make(map[string]struct{})
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		p := strings.Trim(strings.TrimSpace(line), `"`)
		if p != "" {
			ignored[filepath.ToSlash(p)] = struct{}{}
		}
	}
	if len(ignored) == 0 {
		return files
	}
	filtered := make([]GitFileStatus, 0, len(files))
	for _, f := range files {
		if _, skip := ignored[f.Path]; skip {
			continue
		}
		filtered = append(filtered, f)
	}
	return filtered
}

func sortGitFiles(files []GitFileStatus) {
	rank := func(p string) int {
		isDot := strings.HasPrefix(p, ".") || strings.Contains(p, "/.")
		isMD := strings.HasSuffix(strings.ToLower(p), ".md")
		switch {
		case !isDot && isMD:
			return 0
		case !isDot:
			return 1
		default:
			return 2
		}
	}
	slices.SortStableFunc(files, func(a, b GitFileStatus) int {
		ra, rb := rank(a.Path), rank(b.Path)
		if ra != rb {
			return ra - rb
		}
		return strings.Compare(a.Path, b.Path)
	})
}

// InspectGitStatus returns branch, upstream tracking, and changed files for a vault root.
func InspectGitStatus(ctx context.Context, root string) GitStatus {
	root = strings.TrimSpace(root)
	if root == "" {
		return GitStatus{Error: "尚未打开知识库"}
	}
	if _, err := exec.LookPath("git"); err != nil {
		return GitStatus{Available: false, Error: "未检测到 git 可执行文件"}
	}
	top, err := runGitCommand(ctx, root, 6*time.Second, "rev-parse", "--show-toplevel")
	if err != nil {
		return GitStatus{Available: true, IsRepo: false, Error: "当前知识库目录不是 Git 仓库"}
	}
	raw, err := runGitCommand(ctx, top, 8*time.Second, "status", "--porcelain=v1", "-b", "-uall")
	if err != nil {
		return GitStatus{Available: true, IsRepo: true, RepoRoot: top, Error: err.Error()}
	}
	branch, upstream, ahead, behind, files := parseGitPorcelainStatus(raw)
	files = filterGitIgnored(ctx, top, files)
	sortGitFiles(files)
	return GitStatus{
		Available: true,
		IsRepo:    true,
		RepoRoot:  top,
		Branch:    branch,
		Upstream:  upstream,
		Ahead:     ahead,
		Behind:    behind,
		Files:     files,
	}
}

// RunGitPull executes `git pull` in the vault's git repository.
func RunGitPull(ctx context.Context, root string) GitActionResult {
	st := InspectGitStatus(ctx, root)
	if !st.IsRepo {
		return GitActionResult{OK: false, Action: "pull", Error: st.Error}
	}
	out, err := runGitCommand(ctx, st.RepoRoot, 30*time.Second, "pull")
	if err != nil {
		return GitActionResult{OK: false, Action: "pull", Branch: st.Branch, Output: out, Error: err.Error()}
	}
	summary := "已拉取最新变更"
	if strings.Contains(out, "Already up to date") || strings.Contains(out, "Already up-to-date") {
		summary = "已是最新（无需拉取）"
	} else if st.Branch != "" {
		summary = fmt.Sprintf("已从远端拉取到 %s", st.Branch)
	}
	return GitActionResult{OK: true, Action: "pull", Branch: st.Branch, Summary: summary, Output: out}
}

// RunGitCommit stages the specified files (or all changes when files is empty) and commits them.
func RunGitCommit(ctx context.Context, root, message string, files []string) GitActionResult {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return GitActionResult{OK: false, Action: "commit", Error: "提交说明不能为空"}
	}
	st := InspectGitStatus(ctx, root)
	if !st.IsRepo {
		return GitActionResult{OK: false, Action: "commit", Error: st.Error}
	}
	if len(files) == 0 {
		if out, err := runGitCommand(ctx, st.RepoRoot, 15*time.Second, "add", "-A"); err != nil {
			return GitActionResult{OK: false, Action: "commit", Branch: st.Branch, Output: out, Error: err.Error()}
		}
	} else {
		args := append([]string{"add", "--"}, files...)
		if out, err := runGitCommand(ctx, st.RepoRoot, 15*time.Second, args...); err != nil {
			return GitActionResult{OK: false, Action: "commit", Branch: st.Branch, Output: out, Error: err.Error()}
		}
	}
	out, err := runGitCommand(ctx, st.RepoRoot, 20*time.Second, "commit", "-m", msg)
	if err != nil {
		return GitActionResult{OK: false, Action: "commit", Branch: st.Branch, Output: out, Error: err.Error()}
	}
	hash, _ := runGitCommand(ctx, st.RepoRoot, 5*time.Second, "rev-parse", "--short", "HEAD")
	summary := "已提交变更"
	if hash != "" {
		summary = fmt.Sprintf("已提交 %s", hash)
	}
	return GitActionResult{OK: true, Action: "commit", Branch: st.Branch, Commit: hash, Summary: summary, Output: out}
}

// RunGitPush executes `git push` in the vault's git repository.
func RunGitPush(ctx context.Context, root string) GitActionResult {
	st := InspectGitStatus(ctx, root)
	if !st.IsRepo {
		return GitActionResult{OK: false, Action: "push", Error: st.Error}
	}
	out, err := runGitCommand(ctx, st.RepoRoot, 30*time.Second, "push")
	if err != nil {
		return GitActionResult{OK: false, Action: "push", Branch: st.Branch, Output: out, Error: err.Error()}
	}
	summary := "已推送到远端"
	if strings.Contains(out, "Everything up-to-date") {
		summary = "远端已是最新（无需推送）"
	} else if st.Branch != "" {
		summary = fmt.Sprintf("已推送 %s 到远端", st.Branch)
	}
	return GitActionResult{OK: true, Action: "push", Branch: st.Branch, Summary: summary, Output: out}
}

func countPatchLines(patch string) (additions, deletions int) {
	for _, line := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			additions++
		} else if strings.HasPrefix(line, "-") {
			deletions++
		}
	}
	return additions, deletions
}

func buildUntrackedPatch(repoRoot, relPath string) (string, int) {
	full := filepath.Join(repoRoot, filepath.FromSlash(relPath))
	raw, err := os.ReadFile(full)
	if err != nil {
		return "", 0
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return fmt.Sprintf("--- /dev/null\n+++ b/%s\nBinary file (%d bytes)", relPath, len(raw)), 0
	}
	const maxBytes = 64 * 1024
	truncated := false
	if len(raw) > maxBytes {
		raw = raw[:maxBytes]
		truncated = true
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	const maxLines = 400
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", relPath, len(lines))
	for _, l := range lines {
		b.WriteByte('+')
		b.WriteString(l)
		b.WriteByte('\n')
	}
	if truncated {
		b.WriteString("... (truncated)\n")
	}
	return strings.TrimRight(b.String(), "\n"), len(lines)
}

// InspectGitDiff collects unified diffs for tracked and untracked changes in the active vault repo.
func InspectGitDiff(ctx context.Context, root string) GitDiffResult {
	st := InspectGitStatus(ctx, root)
	if !st.IsRepo {
		return GitDiffResult{Available: st.Available, IsRepo: false, Error: st.Error}
	}
	headHash, headErr := runGitCommand(ctx, st.RepoRoot, 4*time.Second, "rev-parse", "--short", "HEAD")
	hasHead := headErr == nil && headHash != ""

	const maxFiles = 150
	limit := min(len(st.Files), maxFiles)
	out := make([]GitDiffFile, 0, limit)
	for i := 0; i < limit; i++ {
		f := st.Files[i]
		if f.Status == "??" {
			patch, adds := buildUntrackedPatch(st.RepoRoot, f.Path)
			out = append(out, GitDiffFile{
				Path:      f.Path,
				Status:    f.Status,
				Additions: adds,
				Deletions: 0,
				Patch:     patch,
			})
			continue
		}
		var patch string
		if hasHead {
			patch, _ = runGitCommand(ctx, st.RepoRoot, 10*time.Second, "diff", "HEAD", "-U6", "--no-color", "--", f.Path)
		} else {
			patch, _ = runGitCommand(ctx, st.RepoRoot, 10*time.Second, "diff", "--cached", "-U6", "--no-color", "--", f.Path)
			if patch == "" {
				patch, _ = runGitCommand(ctx, st.RepoRoot, 10*time.Second, "diff", "-U6", "--no-color", "--", f.Path)
			}
		}
		adds, dels := countPatchLines(patch)
		out = append(out, GitDiffFile{
			Path:      f.Path,
			Status:    f.Status,
			Additions: adds,
			Deletions: dels,
			Patch:     patch,
		})
	}
	return GitDiffResult{
		Available:  true,
		IsRepo:     true,
		RepoName:   filepath.Base(st.RepoRoot),
		Branch:     st.Branch,
		HeadCommit: headHash,
		Files:      out,
	}
}
