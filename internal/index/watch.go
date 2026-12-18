package index

import (
	"context"
	"errors"
	"fmt"
	"github.com/fsnotify/fsnotify"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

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
		finish := func() {
			if first {
				close(ready)
				first = false
			}
		}
		defer finish()
		const initDelay = 500 * time.Millisecond
		delay := initDelay
		for ctx.Err() == nil {
			err := watchTree(ctx, root, changed, func() {
				delay = initDelay
				report(nil)
				if !first {
					changed(nil)
				}
				finish()
			})
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, errWatchMoved) {
				continue
			}
			report(err)
			finish()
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

type watchBatch struct {
	paths map[string]fsnotify.Op
	err   error
}
type treeEvent struct {
	event fsnotify.Event
	err   error
}

func watchKey(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}
func isSchemaFile(rel string) bool {
	base := filepath.Base(rel)
	return base == schemaFilename || (runtime.GOOS == "windows" && strings.EqualFold(base, schemaFilename))
}
func inWatchRoot(root, p string, rules *Schema) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	name := watchKey(filepath.ToSlash(rel))
	return name == ".wuwei" || name == ViewsFilename || name == WorkflowsFilename || isSchemaFile(rel) || !rules.IsIgnored(filepath.ToSlash(rel))
}
func watchTree(ctx context.Context, root string, changed func([]string), ready func()) error {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	rules, initialHash, cfgErr := loadSchema(dir)
	dir.Close()
	if cfgErr != nil {
		rules, _ = compileSchema(nil)
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	batches, recEvents, drained := make(chan watchBatch), make(chan treeEvent), make(chan struct{})
	go func() {
		defer close(drained)
		collectEvents(ctx, root, rules, w, recEvents, batches)
	}()
	defer func() { cancel(); _ = w.Close(); <-drained }()
	if parent := filepath.Dir(root); parent != root {
		if err := w.Add(parent); err != nil {
			return fmt.Errorf("watch parent directory %s: %w", parent, err)
		}
	}
	recDone, err := watchSubtree(ctx, root, recEvents)
	if err != nil {
		return err
	}
	if recDone != nil {
		defer func() { cancel(); <-recDone }()
	}
	watched := make(map[string]bool)
	register := func(sub string) error {
		return filepath.WalkDir(sub, func(p string, d fs.DirEntry, err error) error {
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
			if p != root && watchKey(rel) != ".wuwei" && rules.IsIgnored(filepath.ToSlash(rel)) {
				return fs.SkipDir
			}
			key := watchKey(p)
			if watched[key] {
				return fs.SkipDir
			}
			if recDone == nil {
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
	cur, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	_, latestHash, latestErr := loadSchema(cur)
	cur.Close()
	if initialHash != latestHash || (cfgErr == nil) != (latestErr == nil) {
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
		dirs := make(map[string][]os.DirEntry)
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
					if watchKey(rel) == ".wuwei" {
						paths = append(paths, ViewsFilename, WorkflowsFilename)
					} else {
						full = true
					}
					continue
				}
			}
			if name := watchKey(filepath.ToSlash(rel)); name == ViewsFilename || name == WorkflowsFilename {
				paths = append(paths, name)
			} else if isSchemaFile(rel) {
				return errWatchMoved
			} else if markdownPath(rel) {
				if !full && op&(fsnotify.Remove|fsnotify.Rename) != 0 {
					if _, err := os.Lstat(p); err == nil {
						found, err := exactName(dirs, filepath.Dir(p), filepath.Base(p), os.ReadDir)
						if err != nil && !errors.Is(err, fs.ErrNotExist) {
							return err
						}
						full = err == nil && !found
					} else if !errors.Is(err, fs.ErrNotExist) {
						return err
					}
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
func collectEvents(ctx context.Context, root string, rules *Schema, w *fsnotify.Watcher, recEvents <-chan treeEvent, batches chan<- watchBatch) {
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
		case next := <-recEvents:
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
