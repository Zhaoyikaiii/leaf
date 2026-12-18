package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsPauseHelper(t *testing.T) {
	switch os.Getenv("WUWEI_TEST_PAUSE_CHILD") {
	case "parent":
		child := exec.Command(os.Args[0], "-test.run=^TestWindowsPauseHelper$")
		child.Env = append(os.Environ(), "WUWEI_TEST_PAUSE_CHILD=echo")
		// The child talks directly to the test. A suspended parent cannot
		// prevent a still-running child from echoing its input.
		child.Stdin, child.Stdout = os.Stdin, os.Stdout
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stderr, child.Process.Pid)
		_ = child.Wait()
		_, _ = io.Copy(os.Stdout, os.Stdin)
		os.Exit(0)
	case "echo":
		_, _ = os.Stdout.WriteString("ready")
		_, _ = io.Copy(os.Stdout, os.Stdin)
		os.Exit(0)
	}
}

func TestPauseLocalWindowsAgent(t *testing.T) {
	for _, mode := range []string{"root", "tree", "root-exited", "child-exited"} {
		t.Run(mode, func(t *testing.T) { checkWindowsPause(t, mode) })
	}
}

func TestWindowsResumeFailureRetainsHandle(t *testing.T) {
	// Event handles provide deterministic wait states. NtResumeProcess on
	// an unsignalled event fails without changing any real process.
	event := func(signalled uint32) *pausedProcess {
		t.Helper()
		h, err := windows.CreateEvent(nil, 1, signalled, nil)
		if err != nil {
			t.Fatal(err)
		}
		p := &pausedProcess{handle: h}
		t.Cleanup(p.close)
		return p
	}
	root, child := event(1), event(0)
	tree := &pausedProcessTree{processes: []*pausedProcess{root, child}}
	defer tree.close()
	handle := child.handle
	err := tree.resume()
	if !errors.Is(err, errWorkflowAgentExited) || isOnlyAgentExited(err) || root.handle != 0 || child.handle != handle {
		t.Fatalf("root=%v child=%v after mixed failure: %v", root.handle, child.handle, err)
	}
	if final := stoppedHerdrTrace("output", err); !final.Done || final.Status != "failed" || final.Error != err.Error() {
		t.Fatalf("descendant failure was masked: %+v", final)
	}
	// The same handle remains valid. Model the child exiting before retry.
	if err := windows.SetEvent(handle); err != nil {
		t.Fatalf("lost retry handle: %v", err)
	}
	if err := tree.resume(); !isOnlyAgentExited(err) || child.handle != 0 || stoppedHerdrTrace("", err).Status != "stopped" {
		t.Fatalf("retry: child=%v err=%v", child.handle, err)
	}
	if err := tree.resume(); !isOnlyAgentExited(err) {
		t.Fatalf("lost original root exit after cleanup: %v", err)
	}

	// Terminal failure must also be able to dispose of a still-failing handle.
	remaining := event(0)
	failed := &pausedProcessTree{processes: []*pausedProcess{remaining}}
	if err := failed.resume(); err == nil || remaining.handle == 0 {
		t.Fatalf("expected retryable resume failure: %v", err)
	}
	failed.close()
	failed.close()
	if remaining.handle != 0 {
		t.Fatal("final cleanup kept a process handle")
	}
}

func checkWindowsPause(t *testing.T, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWindowsPauseHelper$")
	role := "echo"
	if mode != "root" {
		role = "parent"
	}
	cmd.Env = append(os.Environ(), "WUWEI_TEST_PAUSE_CHILD="+role)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stdin.Close()
		cancel()
		cmd.Wait()
	}()
	var child *os.Process
	if role == "parent" {
		var pid int
		if _, err := fmt.Fscanln(stderr, &pid); err != nil {
			t.Fatal(err)
		}
		child, err = os.FindProcess(pid)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = child.Kill()
			_ = child.Release()
		}()
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(stdout, buf); err != nil || string(buf) != "ready" {
		t.Fatalf("child startup: %q, %v", buf, err)
	}
	if mode == "root" {
		late, err := pauseLocalWindowsAgent(cmd.Process.Pid, time.Unix(1, 0))
		if late != nil {
			_ = late.resume()
			late.close()
		}
		if !errors.Is(err, errWorkflowTerminalChanged) {
			t.Fatalf("accepted root created after dispatch: %v", err)
		}
	}
	pause, err := pauseLocalWindowsAgent(cmd.Process.Pid, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	defer pause.close()
	defer pause.resume()
	if mode == "root-exited" || mode == "child-exited" {
		target := cmd.Process
		if mode == "child-exited" {
			target = child
		}
		if err := target.Kill(); err != nil {
			t.Fatal(err)
		}
		// Wait on a separate handle so cmd.Wait won't close the echo pipe.
		exited, err := os.FindProcess(target.Pid)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := exited.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := io.WriteString(stdin, "hello"); err != nil {
		t.Fatal(err)
	}
	reply := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(stdout, buf)
		reply <- err
	}()
	select {
	case err := <-reply:
		t.Fatalf("child replied while paused: %q, %v", buf, err)
	case <-time.After(150 * time.Millisecond):
	}
	for range 2 {
		err := pause.resume()
		if mode == "root-exited" {
			if !errors.Is(err, windows.ERROR_PROCESS_ABORTED) || !errors.Is(err, errWorkflowAgentExited) {
				t.Fatalf("expected root exit, got %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
	select {
	case err := <-reply:
		if err != nil || string(buf) != "hello" {
			t.Fatalf("child reply after resume: %q, %v", buf, err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
