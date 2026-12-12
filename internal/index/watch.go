package index

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watch attempts registration before returning so callers can immediately start
// their initial index. If registration or event delivery fails, report carries
// the error while Watch retries. After coverage is restored, changed(nil)
// reconciles files that may have changed during the gap.
func Watch(ctx context.Context, root string, changed func([]string), report func(error)) (<-chan struct{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	ready, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		first := true
		finishSetup := func() {
			if first {
				close(ready)
				first = false
			}
		}
		defer finishSetup()
		const initialDelay = 500 * time.Millisecond
		delay := initialDelay
		for ctx.Err() == nil {
			err := watchTree(ctx, root, changed, func() {
				delay = initialDelay
				report(nil)
				if !first {
					changed(nil)
				}
				finishSetup()
			})
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, errWatchMoved) {
				// The Windows backend retains watches across directory renames.
				// Reopen them against the current names before reconciling.
				continue
			}
			report(err)
			finishSetup()
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
				delay = min(30*time.Second, delay*2)
			}
		}
	}()
	<-ready
	return done, nil
}

var errWatchMoved = errors.New("watched directory moved or removed")

func watchTree(ctx context.Context, root string, changed func([]string), ready func()) error {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	rules, initialHash, configErr := loadSchema(dir)
	dir.Close()
	if configErr != nil {
		// Continue observing the root so a corrected schema can resume indexing.
		rules, _ = compileSchema(nil)
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	batches := make(chan watchBatch)
	recursiveEvents := make(chan treeEvent)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		collectEvents(ctx, root, rules, w, recursiveEvents, batches)
	}()
	defer func() {
		cancel()
		w.Close()
		<-drained
	}()
	// Watching the parent detects a root rename/replacement on Windows, where
	// a watch on the root itself follows the old directory handle.
	if parent := filepath.Dir(root); parent != root {
		if err := w.Add(parent); err != nil {
			return fmt.Errorf("watch parent directory %s: %w", parent, err)
		}
	}
	recursiveDone, err := watchSubtree(ctx, root, recursiveEvents)
	if err != nil {
		return err
	}
	if recursiveDone != nil {
		defer func() {
			cancel()
			<-recursiveDone
		}()
	}
	watched := make(map[string]bool)
	register := func(subtree string) error {
		return filepath.WalkDir(subtree, func(p string, d fs.DirEntry, err error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err != nil {
				if p != root && errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if !d.IsDir() {
				if p == root {
					return fmt.Errorf("watch root %s is not a directory", root)
				}
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			if p != root && watchKey(rel) != ".leaf" && rules.IsIgnored(filepath.ToSlash(rel)) {
				return fs.SkipDir
			}
			key := watchKey(p)
			if watched[key] {
				return fs.SkipDir
			}
			if recursiveDone == nil {
				if err := w.Add(p); err != nil {
					if p != root && errors.Is(err, fs.ErrNotExist) {
						return fs.SkipDir
					}
					return fmt.Errorf("watch directory %s: %w", p, err)
				}
			}
			watched[key] = true
			return nil
		})
	}
	if err := register(root); err != nil {
		return err
	}
	// The rules may have changed between reading schema.yaml and arming the
	// root watch. Re-register before accepting events with a stale filter.
	current, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	_, latestHash, latestErr := loadSchema(current)
	current.Close()
	if initialHash != latestHash || (configErr == nil) != (latestErr == nil) {
		return errWatchMoved
	}
	ready()
	for batch := range batches {
		if err := ctx.Err(); err != nil {
			return err
		}
		if batch.err != nil {
			return batch.err
		}
		full := false
		var paths []string
		directories := make(map[string][]os.DirEntry)
		for p, op := range batch.paths {
			if watched[watchKey(p)] && op&(fsnotify.Remove|fsnotify.Rename) != 0 {
				return errWatchMoved
			}
			rel, err := filepath.Rel(root, p)
			if err != nil || !filepath.IsLocal(rel) || rel == "." {
				continue
			}
			if op.Has(fsnotify.Create) {
				info, err := os.Lstat(p)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
				if err == nil && info.IsDir() {
					if err := register(p); err != nil {
						return err
					}
					if watchKey(rel) == ".leaf" {
						paths = append(paths, ViewsFilename)
					} else {
						full = true // A moved-in subtree may already contain Markdown.
					}
					continue
				}
			}
			if watchKey(filepath.ToSlash(rel)) == ViewsFilename {
				paths = append(paths, ViewsFilename)
			} else if isSchemaFile(rel) {
				return errWatchMoved
			} else if markdownPath(rel) {
				if !full && op&(fsnotify.Remove|fsnotify.Rename) != 0 {
					changedSpelling, err := watchPathSpellingChanged(p, directories)
					if err != nil {
						return err
					}
					full = changedSpelling
				}
				paths = append(paths, filepath.ToSlash(rel))
			}
		}
		if full {
			changed(nil)
		} else if len(paths) > 0 {
			changed(paths)
		}
	}
	return errors.New("filesystem watcher closed")
}

// A case-only rename may leave the old spelling openable. An atomic
// replacement also leaves the path openable, with the same directory entry.
func watchPathSpellingChanged(path string, directories map[string][]os.DirEntry) (bool, error) {
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	found, err := exactName(directories, filepath.Dir(path), filepath.Base(path), os.ReadDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return !found, err
}

type watchBatch struct {
	paths map[string]fsnotify.Op
	err   error
}

type treeEvent struct {
	event fsnotify.Event
	err   error
}

func watchKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func inWatchRoot(root, path string, rules *Schema) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	name := watchKey(filepath.ToSlash(rel))
	if name == ".leaf" || name == ViewsFilename {
		return true
	}
	return isSchemaFile(rel) || !rules.IsIgnored(filepath.ToSlash(rel))
}

func isSchemaFile(rel string) bool {
	base := filepath.Base(rel)
	return base == schemaFilename || runtime.GOOS == "windows" && strings.EqualFold(base, schemaFilename)
}

// Keep draining the OS channels while the worker registers directories. On
// Windows Add and Close can wait for pending event delivery.
func collectEvents(ctx context.Context, root string, rules *Schema, w *fsnotify.Watcher, recursiveEvents <-chan treeEvent, batches chan<- watchBatch) {
	defer func() {
		close(batches)
		events, errs := w.Events, w.Errors
		for events != nil || errs != nil {
			select {
			case _, ok := <-events:
				if !ok {
					events = nil
				}
			case _, ok := <-errs:
				if !ok {
					errs = nil
				}
			}
		}
	}()
	var batch watchBatch
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	var tick <-chan time.Time
	var send chan<- watchBatch
	for {
		var ev fsnotify.Event
		select {
		case <-ctx.Done():
			return
		case next, ok := <-w.Events:
			if !ok {
				return
			}
			ev = next
		case next := <-recursiveEvents:
			ev = next.event
			if next.err != nil {
				batch = watchBatch{err: next.err}
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			batch = watchBatch{err: err}
		case <-tick:
			send, tick = batches, nil
		case send <- batch:
			send, batch = nil, watchBatch{}
		}
		if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) != 0 && batch.err == nil && inWatchRoot(root, ev.Name, rules) {
			if batch.paths == nil {
				batch.paths = make(map[string]fsnotify.Op)
			}
			batch.paths[ev.Name] |= ev.Op
			if len(batch.paths) >= 4096 {
				batch = watchBatch{err: fsnotify.ErrEventOverflow}
			}
		}
		if send == nil && tick == nil && (batch.err != nil || len(batch.paths) > 0) {
			if timer == nil {
				timer = time.NewTimer(150 * time.Millisecond)
			} else {
				timer.Reset(150 * time.Millisecond)
			}
			tick = timer.C
		}
	}
}
