// Package vaultlock serializes Markdown edits and index updates for each vault.
package vaultlock

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

type localLock struct {
	mu  sync.Mutex
	dir os.FileInfo
}

var registry = struct {
	sync.Mutex
	refs map[*localLock]int
}{refs: make(map[*localLock]int)}

// File identity also unifies symlinks and case aliases on case-insensitive volumes.
func reserve(dir os.FileInfo) (*localLock, func()) {
	registry.Lock()
	var lock *localLock
	for entry := range registry.refs {
		if os.SameFile(dir, entry.dir) {
			lock = entry
			break
		}
	}
	if lock == nil {
		lock = &localLock{dir: dir}
	}
	registry.refs[lock]++
	registry.Unlock()
	return lock, func() {
		registry.Lock()
		defer registry.Unlock()
		registry.refs[lock]--
		if registry.refs[lock] == 0 {
			delete(registry.refs, lock)
		}
	}
}

// Wait without leaving a blocked goroutine or a file descriptor behind.
func acquireWhenReady(ctx context.Context, try func() (bool, error)) error {
	var ticker *time.Ticker
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ok, err := try(); ok || err != nil {
			return err
		}
		if ticker == nil {
			ticker = time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Acquire returns a context for nested calls in this critical section. The
// outer owner releases both locks. The lock file must keep the same inode
// across owners, so releasing it closes the handle and leaves the file in place.
// The returned context is only for serial nested calls. Never share it with
// concurrent goroutines that acquire this vault: its token bypasses both locks.
func Acquire(ctx context.Context, vaultRoot string) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	root, err := filepath.Abs(vaultRoot)
	if err != nil {
		return nil, nil, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, nil, err
	}
	lock, forget := reserve(info)
	if held, _ := ctx.Value(lock).(*atomic.Bool); held != nil && held.Load() {
		forget()
		return ctx, func() {}, nil
	}
	if err := acquireWhenReady(ctx, func() (bool, error) { return lock.mu.TryLock(), nil }); err != nil {
		forget()
		return nil, nil, err
	}
	dir := filepath.Join(root, ".forest")
	f, err := openLockFile(dir)
	if err == nil {
		err = acquireWhenReady(ctx, func() (bool, error) { return tryFileLock(f) })
	}
	if err != nil {
		if f != nil {
			f.Close()
		}
		lock.mu.Unlock()
		forget()
		return nil, nil, err
	}
	held := new(atomic.Bool)
	held.Store(true)
	return context.WithValue(ctx, lock, held), sync.OnceFunc(func() {
		held.Store(false)
		releaseFileLock(f)
		lock.mu.Unlock()
		forget()
	}), nil
}

func openLockFile(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, "vault.lock"), os.O_CREATE|os.O_RDWR, 0o600)
}
