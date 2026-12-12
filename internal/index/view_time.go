package index

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func recentViewPaths(ctx context.Context, root string, paths []string, days int, now time.Time) ([]string, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	since := today.AddDate(0, 0, 1-days)
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var committed map[string]bool
	if _, err := dir.Lstat(".git"); err == nil {
		committed = recentCommits(ctx, root, since, now)
	}
	matches := paths[:0]
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		recent, clean := committed[path]
		if !clean {
			info, err := dir.Stat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			recent = !info.ModTime().Before(since) && !info.ModTime().After(now)
		}
		if recent {
			matches = append(matches, path)
		}
	}
	return matches, nil
}

// A checkout resets mtimes. For clean files in a Git vault, use local history
// instead. Missing entries (including uncommitted edits) use filesystem time.
func recentCommits(ctx context.Context, root string, since, now time.Time) map[string]bool {
	git := func(args ...string) ([]string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)...)
		cmd.Dir = root
		cmd.Env = append(cmd.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
		out, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
	}
	tracked, err := git("ls-files", "--cached", "-z")
	if err != nil {
		return nil
	}
	changes, err := git("log", "--reverse", "--format=", "--name-status", "-z", "--find-renames=100%",
		"--diff-filter=AMRT", fmt.Sprintf("--since=@%d", since.Unix()), fmt.Sprintf("--until=@%d", now.Unix()), "HEAD", "--", ".")
	if err != nil {
		return nil
	}
	dirty, err := git("diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", "HEAD", "--", ".")
	if err != nil {
		return nil
	}
	// Replay exact renames in order so a move preserves a previous edit's age.
	recent := make(map[string]bool)
	for len(changes) >= 2 {
		status, path := changes[0], changes[1]
		changes = changes[2:]
		if status == "R100" && len(changes) > 0 {
			recent[changes[0]] = recent[path]
			delete(recent, path)
			changes = changes[1:]
		} else {
			recent[path] = true
		}
	}
	clean := make(map[string]bool, len(tracked))
	for _, path := range tracked {
		clean[path] = recent[path]
	}
	for _, path := range dirty {
		delete(clean, path)
	}
	return clean
}
