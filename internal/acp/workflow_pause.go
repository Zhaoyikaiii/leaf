package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var errWorkflowAgentExited = errors.New("original workflow agent has exited")
var errWorkflowTerminalChanged = errors.New("workflow agent is no longer running in its original terminal")

// errors.Is matches any branch of a join. A root exit must not hide a
// descendant that is still suspended.
func isOnlyAgentExited(err error) bool {
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		branches := e.Unwrap()
		for _, branch := range branches {
			if !isOnlyAgentExited(branch) {
				return false
			}
		}
		return len(branches) > 0
	case interface{ Unwrap() error }:
		return isOnlyAgentExited(e.Unwrap())
	default:
		return errors.Is(err, errWorkflowAgentExited)
	}
}

func herdrTerminalNotFound(err error) bool {
	rpc, ok := errors.AsType[*herdrRPCError](err)
	if !ok {
		return false
	}
	var detail struct {
		Kind string `json:"kind"`
	}
	_ = json.Unmarshal(rpc.Data, &detail)
	for _, value := range []string{detail.Kind, rpc.Message} {
		value = strings.ToLower(strings.TrimSpace(value))
		switch value {
		case "terminal_not_found", "terminal-not-found", "terminalnotfound", "terminal not found", "terminal deleted", "no such terminal":
			return true
		}
		if strings.HasPrefix(value, "terminal not found:") || strings.HasPrefix(value, "no such terminal:") {
			return true
		}
	}
	return false
}

type workflowPause interface {
	resume() error
	close()
}

// Retry while we still own the process handles or can verify the remote
// identity. A confirmed exit needs no further attempts.
func retryWorkflowResume(resume func() error) error {
	err := resume()
	for _, delay := range []time.Duration{150 * time.Millisecond, 300 * time.Millisecond} {
		if err == nil || isOnlyAgentExited(err) {
			break
		}
		time.Sleep(delay)
		err = resume()
	}
	return err
}

// A partially suspended Windows tree still owns handles if rollback fails.
func rollbackWorkflowPause(pause workflowPause, cause error) (workflowPause, error) {
	err := pause.resume()
	if err == nil || isOnlyAgentExited(err) {
		pause.close()
		pause = nil
	}
	return pause, errors.Join(cause, err)
}

type remotePause struct {
	client  *herdrRPC
	release func() error
}

func (r remotePause) resume() error { return r.release() }
func (r remotePause) close()        { r.client.releaseWorkflow() }

// A lost STOP reply leaves recovery work without establishing a pause.
// Unlike a partially suspended Windows tree, this still needs observation.
type uncertainRemotePause struct {
	remotePause
	turn   *int
	screen *string
}

func (p *uncertainRemotePause) progressed(turn int, screen string, readErr error) bool {
	// A turn can advance between the identity check and STOP. Establish
	// both baselines from working observations after the failed rollback.
	if p.turn == nil {
		p.turn = &turn
	}
	if turn > *p.turn {
		return true
	}
	if turn < *p.turn || readErr != nil {
		return false
	}
	if p.screen == nil {
		p.screen = &screen
	}
	return screen != *p.screen
}

func localWindowsWorkflow(term HerdrTerminal) bool {
	return runtime.GOOS == "windows" && term.Machine == ""
}

// Use the terminal created by dispatch, never a PID or command from a run request.
func (m *Manager) pauseWorkflowAgent(ctx context.Context, control *HerdrTraceControl) (workflowPause, error) {
	term := control.terminal
	snap, err := m.getHerdrTerm(ctx, term.Address)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	state, _ := parseHerdrStatusField(snap.Status)
	if !strings.HasPrefix(term.Name, "wf-") || snap.Name != term.Name || snap.Address != term.Address ||
		(term.PID > 0 && snap.PID != term.PID) ||
		snap.State != "live" || snap.PID <= 1 || state == "done" || state == "blocked" || state == "error" {
		return nil, errWorkflowTerminalChanged
	}
	if localWindowsWorkflow(term) {
		return pauseLocalWindowsAgent(snap.PID, control.dispatchedAt)
	}
	original, err := m.herdrClient(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := original.holdWorkflow(); err != nil {
		return nil, err
	}
	// Herdr starts the command in its own PTY process group. Address the
	// group on its owning machine so child tools pause with the agent.
	signal := func(ctx context.Context, client *herdrRPC, name string) (uncertain bool, err error) {
		params := map[string]any{"argv": []string{"/bin/kill", name, "--", "-" + strconv.Itoa(snap.PID)}, "timeout": 4}
		if term.Machine != "" {
			params["on"] = term.Machine
		}
		var result struct {
			Code *int `json:"code"`
		}
		sent, err := client.callWithDelivery(ctx, "machine.exec", params, &result)
		if err != nil {
			return sent, err
		}
		if result.Code == nil {
			return true, fmt.Errorf("workflow agent returned no exit code for %s", name)
		}
		if *result.Code != 0 {
			return false, fmt.Errorf("workflow agent did not accept %s (code %d)", name, *result.Code)
		}
		return false, nil
	}
	release := func() error {
		// Cleanup must still work after the pause request or trace is cancelled.
		ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
		defer cancel()
		client, err := m.workflowCleanupClient(ctx, original)
		if err != nil {
			return err
		}
		gctx, stop := context.WithTimeout(ctx, 3*time.Second)
		now, err := client.getTerminal(gctx, term.Address)
		stop()
		if herdrTerminalNotFound(err) {
			return errWorkflowAgentExited
		}
		if err != nil {
			return err
		}
		if now.State == "finished" || now.PID != snap.PID || now.Name != snap.Name || now.Address != snap.Address {
			return errWorkflowAgentExited
		}
		_, err = signal(ctx, client, "-CONT")
		return err
	}
	pause := remotePause{client: original, release: release}
	if uncertain, err := signal(ctx, original, "-STOP"); err != nil {
		if uncertain {
			rollbackErr := retryWorkflowResume(release)
			err = errors.Join(err, rollbackErr)
			if rollbackErr != nil && !isOnlyAgentExited(rollbackErr) {
				return &uncertainRemotePause{remotePause: pause}, err
			}
		}
		pause.close()
		return nil, err
	}
	return pause, nil
}
