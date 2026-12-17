package index

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

type watchResults struct {
	changes chan []string
	status  chan error
}

func startTestWatch(t *testing.T, root string) watchResults {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w := watchResults{make(chan []string, 64), make(chan error, 64)}
	done, err := Watch(ctx, root, func(p []string) { w.changes <- p }, func(err error) { w.status <- err })
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("watcher did not close")
		}
	})
	return w
}

func (w watchResults) wait(t *testing.T, path string) {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case p := <-w.changes:
			if path == "" && p == nil || slices.Contains(p, path) {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for filesystem change %q", path)
		}
	}
}

func TestWatchDirectorySchemaAndReplacement(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "notes")
	write(t, root, "live.md", "old")
	w := startTestWatch(t, root)
	if err := <-w.status; err != nil {
		t.Fatal(err)
	}
	write(t, parent, "incoming/nested/before.md", "before watch registration")
	if err := os.Rename(filepath.Join(parent, "incoming"), filepath.Join(root, "inserted")); err != nil {
		t.Fatal(err)
	}
	w.wait(t, "") // Reconcile the pre-existing files inside the moved-in tree.
	write(t, root, "inserted/nested/after.md", "under the new watch")
	w.wait(t, "inserted/nested/after.md")
	select {
	case err := <-w.status:
		t.Fatalf("directory creation restarted existing watches: %v", err)
	default:
	}
	// 元数据目录监听共享查询和工作流，新增与修改都应通知工作区。
	write(t, root, WorkflowsFilename, "workflows: []")
	w.wait(t, WorkflowsFilename)
	write(t, root, WorkflowsFilename, "max_depth: 2\nworkflows: []")
	w.wait(t, WorkflowsFilename)
	write(t, root, ViewsFilename, "views: []")
	w.wait(t, ViewsFilename)
	write(t, root, ViewsFilename, "views: [{name: test, entity: note}]")
	w.wait(t, ViewsFilename)
	write(t, root, "schema.yaml", "version: 1")
	w.wait(t, "")
	if err := os.Remove(filepath.Join(root, "schema.yaml")); err != nil {
		t.Fatal(err)
	}
	w.wait(t, "")
	// Editors and users must be able to move directories containing notes,
	// including ones whose children were already being watched.
	if err := os.Rename(filepath.Join(root, "inserted"), filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	w.wait(t, "")
	write(t, root, "moved/nested/after.md", "after move")
	w.wait(t, "moved/nested/after.md")
	if runtime.GOOS == "windows" {
		if err := os.Rename(filepath.Join(root, "live.md"), filepath.Join(root, "Live.md")); err != nil {
			t.Fatal(err)
		}
		w.wait(t, "") // The old spelling can still be opened on Windows.
	}
	// Replace the watched root itself, including its monitored descendants.
	if err := os.Rename(root, filepath.Join(parent, "old")); err != nil {
		t.Fatal(err)
	}
	write(t, root, "replacement.md", "replacement directory")
	w.wait(t, "")
	write(t, root, "replacement.md", "new bytes")
	w.wait(t, "replacement.md")
}

func TestWatchAtomicEditRequestsOnlyChangedPath(t *testing.T) {
	s, root := fixture(t)
	const path = "inbox/note.md"
	const original = "# Original"
	write(t, root, path, original)
	syncNow(t, s, root)
	w := startTestWatch(t, root)
	if err := <-w.status; err != nil {
		t.Fatal(err)
	}
	hash := digest([]byte(original))
	for _, content := range []string{"# First replacement", "# Second replacement"} {
		result, err := s.EditNote(t.Context(), root, EditRequest{Path: path, ExpectedHash: hash, Content: &content})
		if err != nil || !result.Updated {
			t.Fatal(result, err)
		}
		select {
		case paths := <-w.changes:
			if !slices.Equal(paths, []string{path}) {
				t.Fatalf("atomic edit requested full=%t, paths=%v", paths == nil, paths)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("watcher did not report the edit")
		}
		hash = result.ContentHash
	}
}

func TestWatchRecoversFromRegistrationFailure(t *testing.T) {
	root := filepath.Join(t.TempDir(), "temporarily-missing")
	w := startTestWatch(t, root)
	if err := <-w.status; !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("expected initial registration failure", err)
	}
	write(t, root, "appeared.md", "created during retry")
	w.wait(t, "")
	if err := <-w.status; err != nil {
		t.Fatal("watchError not cleared on recovery", err)
	}
	write(t, root, "appeared.md", "after recovery")
	w.wait(t, "appeared.md")
}

func TestWatchIgnoresMetadataAndCancelsIdleRead(t *testing.T) {
	root := t.TempDir()
	w := startTestWatch(t, root)
	if err := <-w.status; err != nil {
		t.Fatal(err)
	}
	write(t, root, ".git/objects/nested/ignored.md", "inaccessible to index")
	write(t, root, ".obsidian/workspace.md", "also ignored")
	write(t, root, "marker.md", "visible")
	select {
	case paths := <-w.changes:
		if !slices.Equal(paths, []string{"marker.md"}) {
			t.Fatal("unexpected metadata or full scan", paths)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing marker")
	}
	// With no further events startTestWatch's cleanup cancels a pending read.
}

func TestWatchOverflowRequestsRecovery(t *testing.T) {
	root := t.TempDir()
	w := &fsnotify.Watcher{Events: make(chan fsnotify.Event), Errors: make(chan error, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	batches := make(chan watchBatch)
	done := make(chan struct{})
	go func() {
		defer close(done)
		rules, _ := compileSchema(nil)
		collectEvents(ctx, root, rules, w, nil, batches)
	}()
	defer func() {
		cancel()
		close(w.Events)
		close(w.Errors)
		<-done
	}()
	w.Errors <- fsnotify.ErrEventOverflow
	select {
	case b := <-batches:
		if !errors.Is(b.err, fsnotify.ErrEventOverflow) {
			t.Fatal(b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("overflow not reported")
	}
}
