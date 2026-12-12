package index

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWatchReleasesFilesOnSchemaReload(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault")
	write(t, root, "notes/live.md", "unchanged")
	note := filepath.Join(root, "notes", "live.md")
	// 先登记检查，让 startTestWatch 的清理函数先关闭监听器。
	t.Cleanup(func() {
		if n := openFileCount(t, note); n != 0 {
			t.Errorf("after shutdown: %d note descriptors still open", n)
		}
	})
	w := startTestWatch(t, root)
	if err := <-w.status; err != nil {
		t.Fatal(err)
	}
	before := openFileCount(t, note)
	for i := range 3 {
		write(t, root, "notes/schema.yaml", "guidelines: revision "+strconv.Itoa(i))
		w.wait(t, "")
	}
	if n := openFileCount(t, note); n > before {
		t.Errorf("after three schema reloads: note descriptors grew from %d to %d", before, n)
	}
}

// kqueue 会为目录中的文件分别打开描述符。只统计目标文件，排除其他测试的影响。
func openFileCount(t *testing.T, path string) int {
	t.Helper()
	var target unix.Stat_t
	if err := unix.Stat(path, &target); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		fd, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		var s unix.Stat_t
		if unix.Fstat(fd, &s) == nil && s.Dev == target.Dev && s.Ino == target.Ino {
			count++
		}
	}
	return count
}
