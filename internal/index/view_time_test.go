package index

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestViewCalendarDays(t *testing.T) {
	root := t.TempDir()
	midnight := time.Date(2026, 1, 2, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	now := midnight.Add(13 * time.Hour)
	for path, stamp := range map[string]time.Time{
		"today.md":  now,
		"three.md":  midnight.AddDate(0, 0, -2),
		"four.md":   midnight.AddDate(0, 0, -2).Add(-time.Second),
		"week.md":   midnight.AddDate(0, 0, -6),
		"old.md":    midnight.AddDate(0, 0, -6).Add(-time.Second),
		"future.md": now.Add(time.Hour),
	} {
		write(t, root, path, "# Note")
		if err := os.Chtimes(filepath.Join(root, path), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	for days, want := range map[int][]string{
		3: {"today.md", "three.md"},
		7: {"today.md", "three.md", "four.md", "week.md"},
	} {
		paths := []string{"today.md", "three.md", "four.md", "week.md", "old.md", "future.md", "gone.md"}
		got, err := recentViewPaths(t.Context(), root, paths, days, now)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%d days: %v, %v", days, got, err)
		}
	}
}

func TestViewTimeAfterClone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	now := time.Now()
	commit := func(age int) {
		t.Helper()
		date := now.AddDate(0, 0, -age).Format(time.RFC3339)
		t.Setenv("GIT_AUTHOR_DATE", date)
		t.Setenv("GIT_COMMITTER_DATE", date)
		git("add", ".")
		git("-c", "user.name=Wuwei", "-c", "user.email=wuwei@example.org", "commit", "-qm", "notes")
	}
	git("init", "-q")
	for _, path := range []string{"old.md", "move.md", "local.md", "staged.md"} {
		write(t, root, path, path)
	}
	commit(10)
	write(t, root, "week.md", "four days ago")
	commit(4)
	write(t, root, "new.md", "today")
	commit(1)
	git("mv", "move.md", "旧笔记.md")
	git("mv", "new.md", "新 笔记.md")
	commit(0)

	clone := t.TempDir()
	git("clone", "-q", ".", clone)
	root = clone
	write(t, root, "local.md", "uncommitted change")
	write(t, root, "staged.md", "staged change")
	git("add", "staged.md")
	write(t, root, "untracked.md", "new file")
	for days, want := range map[int][]string{
		3: {"新 笔记.md", "local.md", "staged.md", "untracked.md"},
		7: {"week.md", "新 笔记.md", "local.md", "staged.md", "untracked.md"},
	} {
		paths := []string{"old.md", "旧笔记.md", "week.md", "新 笔记.md", "local.md", "staged.md", "untracked.md"}
		got, err := recentViewPaths(t.Context(), root, paths, days, time.Now())
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%d days after clone: %v, %v", days, got, err)
		}
	}
}
