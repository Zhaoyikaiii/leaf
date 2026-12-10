package vaultlock_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"theforest/cli/internal/vaultlock"
)

func TestGoroutineExclusion(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var inside atomic.Int32
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			_, unlock, err := vaultlock.Acquire(ctx, root)
			if err != nil {
				t.Error(err)
				return
			}
			defer unlock()
			if n := inside.Add(1); n != 1 {
				t.Errorf("%d concurrent owners", n)
			}
			time.Sleep(time.Millisecond)
			inside.Add(-1)
		})
	}
	group.Wait()
}

func TestReentryAndCancellation(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	locked, release, err := vaultlock.Acquire(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	other, releaseOther, err := vaultlock.Acquire(locked, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer releaseOther()
	alias := root + string(os.PathSeparator) + "."
	nested, releaseNested, err := vaultlock.Acquire(other, alias)
	if err != nil {
		t.Fatal(err)
	}
	releaseNested()
	requireTimeout(t, ctx, root)
	release()
	_, releaseNext, err := vaultlock.Acquire(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseNext()
	// A retained context from the previous owner cannot bypass the new owner.
	requireTimeout(t, nested, root)
}

func requireTimeout(t *testing.T, ctx context.Context, root string) {
	t.Helper()
	wait, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()
	_, release, err := vaultlock.Acquire(wait, root)
	if release != nil {
		release()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("contended Acquire = %v, want deadline exceeded", err)
	}
}

func TestProcessLock(t *testing.T) {
	const childRoot = "LEAF_TEST_PROCESS_LOCK_ROOT"
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if root := os.Getenv(childRoot); root != "" {
		requireTimeout(t, ctx, root)
		fmt.Println("waiting")
		_, release, err := vaultlock.Acquire(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		fmt.Println("acquired")
		_, err = bufio.NewReader(os.Stdin).ReadByte()
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	root := t.TempDir()
	_, release, err := vaultlock.Acquire(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProcessLock$")
	cmd.Env = append(os.Environ(), childRoot+"="+root)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		if cmd.ProcessState == nil {
			cmd.Wait()
		}
	}()
	lines := bufio.NewScanner(out)
	expect := func(line string) {
		t.Helper()
		if !lines.Scan() || lines.Text() != line {
			t.Fatalf("expected child %q, got %q (%v)", line, lines.Text(), lines.Err())
		}
	}
	expect("waiting")
	release()
	expect("acquired")
	requireTimeout(t, ctx, root)
	if _, err := in.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	_, release, err = vaultlock.Acquire(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := os.Stat(filepath.Join(root, ".forest", "vault.lock")); err != nil {
		t.Fatalf("lock file after release: %v", err)
	}
}
