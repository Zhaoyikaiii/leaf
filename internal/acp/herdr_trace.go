package acp

import (
	"context"
	"errors"
	"strings"
	"time"
)

const (
	maxTraceBytes       = 24 * 1024
	traceMaxDuration    = 2 * time.Hour
	traceReadLines      = 240
	traceMaxGetFailures = 3
)

// HerdrTraceUpdate describes a streaming or final snapshot of a workflow-spawned Herdr terminal.
type HerdrTraceUpdate struct {
	Status string // running, paused, blocked, applied, failed or stopped
	Output string
	Error  string
	Done   bool
}

// StripTerminalANSI cleans ANSI CSI/OSC/control sequences and collapses CR line
// overwrites so raw terminal streams render as a readable execution trace.
func StripTerminalANSI(raw string) string {
	return strings.TrimRight(stripTerminalControls(raw), " \t\n")
}

func stripTerminalControls(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	n := len(raw)
	for i := 0; i < n; i++ {
		c := raw[i]
		if c == 0x1b {
			if i+1 >= n {
				break
			}
			next := raw[i+1]
			switch next {
			case '[': // CSI: ESC [ ... final byte 0x40..0x7e
				i += 2
				for i < n && (raw[i] < 0x40 || raw[i] > 0x7e) {
					i++
				}
			case ']': // OSC: ESC ] ... BEL or ESC \
				i += 2
				for i < n {
					if raw[i] == 0x07 {
						break
					}
					if raw[i] == 0x1b && i+1 < n && raw[i+1] == '\\' {
						i++
						break
					}
					i++
				}
			case '(', ')', '*', '+': // Charset designation (3 bytes)
				i += 2
			default:
				i++
			}
			continue
		}
		if c == '\r' {
			if i+1 < n && raw[i+1] == '\n' {
				continue
			}
			b.WriteByte('\r')
			continue
		}
		if c == '\n' || c == '\t' || c >= 0x20 {
			b.WriteByte(c)
		}
	}
	lines := strings.Split(b.String(), "\n")
	for idx, line := range lines {
		if strings.ContainsRune(line, '\r') {
			parts := strings.Split(line, "\r")
			chosen := ""
			for j := len(parts) - 1; j >= 0; j-- {
				if parts[j] != "" {
					chosen = parts[j]
					break
				}
			}
			lines[idx] = chosen
		}
	}
	return strings.Join(lines, "\n")
}

// CleanTraceOutput normalizes Herdr's rendered terminal screen text by trimming
// per-row padding, collapsing consecutive blank lines, and trimming long horizontal rules.
func CleanTraceOutput(raw string) string {
	cleaned := StripTerminalANSI(raw)
	lines := strings.Split(cleaned, "\n")
	out := make([]string, 0, len(lines))
	blanks := 0
	for _, line := range lines {
		trimmedRight := strings.TrimRight(line, " \t")
		if trimmedRight == "" {
			if len(out) == 0 || blanks >= 1 {
				continue
			}
			blanks++
			out = append(out, "")
			continue
		}
		blanks = 0
		// Shorten full-width 200-char terminal dividers (───────...) so narrow sidebars don't wrap into 4 lines.
		if isDividerLine(trimmedRight) {
			out = append(out, "────────────────────────")
			continue
		}
		out = append(out, trimmedRight)
	}
	return trimTraceTail(strings.TrimRight(strings.Join(out, "\n"), "\n"))
}

func isDividerLine(s string) bool {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 12 {
		return false
	}
	for _, r := range trimmed {
		if r != '─' && r != '━' && r != '═' && r != '-' {
			return false
		}
	}
	return true
}

func trimTraceTail(s string) string {
	if len(s) <= maxTraceBytes {
		return s
	}
	s = s[len(s)-maxTraceBytes:]
	if nl := strings.IndexByte(s, '\n'); nl >= 0 && nl < 256 {
		s = s[nl+1:]
	}
	return s
}

func (m *Manager) readHerdrScreen(ctx context.Context, terminal string) (string, error) {
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	c, err := m.herdrClient(rctx)
	if err != nil {
		return "", err
	}
	text, err := c.readTerminal(rctx, terminal, traceReadLines)
	if err != nil {
		return "", err
	}
	return CleanTraceOutput(text), nil
}

type tracePauseRequest struct {
	ctx    context.Context
	paused bool
	result chan error
}

type HerdrTraceControl struct {
	terminal     HerdrTerminal
	dispatchedAt time.Time
	requests     chan tracePauseRequest
	done         chan struct{}
}

func NewHerdrTraceControl(terminal HerdrTerminal) *HerdrTraceControl {
	return &HerdrTraceControl{
		terminal: terminal, dispatchedAt: time.Now().UTC(),
		requests: make(chan tracePauseRequest), done: make(chan struct{}),
	}
}

func (c *HerdrTraceControl) SetPaused(ctx context.Context, paused bool) error {
	request := tracePauseRequest{ctx, paused, make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return errors.New("workflow run has ended")
	case c.requests <- request:
	}
	select {
	case err := <-request.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		// The final request may itself have ended the trace.
		select {
		case err := <-request.result:
			return err
		default:
			return errors.New("workflow run has ended")
		}
	}
}

func stoppedHerdrTrace(output string, releaseErr error) HerdrTraceUpdate {
	if releaseErr != nil && !isOnlyAgentExited(releaseErr) {
		return HerdrTraceUpdate{Status: "failed", Output: output, Error: releaseErr.Error(), Done: true}
	}
	return HerdrTraceUpdate{Status: "stopped", Output: output, Done: true}
}

// TrackHerdrTrace polls Herdr's native VT100-emulated screen (`terminal.read`)
// and terminal status (`terminal.get`) so full-screen TUIs render cleanly with
// zero ANSI noise or duplicated spinner redraws, both live and after stopping.
func (m *Manager) TrackHerdrTrace(tctx context.Context, control *HerdrTraceControl, onUpdate func(HerdrTraceUpdate)) {
	if control == nil {
		return
	}
	if control.done != nil {
		defer close(control.done)
	}
	if onUpdate == nil || strings.TrimSpace(control.terminal.Address) == "" {
		return
	}
	terminal := control.terminal.Address
	var pause workflowPause
	var uncertainPause *uncertainRemotePause
	defer func() {
		// A final failed resume may still own process handles or a connection.
		if pause != nil {
			pause.close()
		}
		if uncertainPause != nil {
			uncertainPause.close()
		}
	}()
	deadline := time.Now().Add(traceMaxDuration)
	var pausedAt time.Time

	startTurn := control.terminal.Turn
	hasStartTurn := startTurn > 0 || control.terminal.State != "" || control.terminal.PID > 0
	getFailures := 0
	sawWorking := false
	curStatus := "running"
	lastOutput := ""
	emit := func(status, out, errMsg string, done bool) {
		if out == "" {
			out = lastOutput
		} else {
			lastOutput = out
		}
		curStatus = status
		onUpdate(HerdrTraceUpdate{Status: status, Output: out, Error: errMsg, Done: done})
	}
	release := func() error {
		agent := pause
		if uncertainPause != nil {
			agent = uncertainPause
		}
		if agent == nil {
			return nil
		}
		err := agent.resume()
		if err == nil || isOnlyAgentExited(err) {
			agent.close()
			pause, uncertainPause = nil, nil
		}
		return err
	}
	finish := func(err error) {
		if pause != nil || uncertainPause != nil {
			err = errors.Join(err, retryWorkflowResume(release))
		}
		onUpdate(stoppedHerdrTrace(lastOutput, err))
	}

	observe := func(snap herdrTermSnap) bool {
		text, readErr := m.readHerdrScreen(tctx, terminal)
		state, msg := parseHerdrStatusField(snap.Status)
		// STOP can race completion before the first working poll, even if
		// Herdr still reports the dispatch turn. Recover on that first idle.
		liveUncertainPause := uncertainPause != nil && snap.State == "live"
		done, errMsg := herdrTurnFinished(snap, state, msg, startTurn, sawWorking || liveUncertainPause)
		if done {
			// A completed turn can leave a live persistent process group stopped.
			if uncertainPause != nil && snap.State != "finished" {
				if err := retryWorkflowResume(release); err != nil && !isOnlyAgentExited(err) {
					resumeMsg := firstNonEmpty(err.Error(), "workflow resume failed")
					errMsg = strings.TrimSpace(errMsg + "\n" + resumeMsg)
				}
			}
			status := "applied"
			if errMsg != "" {
				status = "failed"
			}
			emit(status, text, errMsg, true)
			return true
		}
		status := curStatus
		switch state {
		case "working":
			if liveUncertainPause && uncertainPause.progressed(snap.Turn, text, readErr) {
				uncertainPause.close()
				uncertainPause = nil
			}
			sawWorking, status = true, "running"
		case "blocked":
			sawWorking, status = true, "blocked"
		}
		if status != curStatus || (text != "" && text != lastOutput) {
			emit(status, text, "", false)
		}
		return false
	}

	// A fast turn may already be idle at the first poll. Keep the dispatch
	// baseline when available, and inspect any fallback probe immediately.
	var initial herdrTermSnap
	if startTurn == 0 {
		if snap, err := m.getHerdrTerm(tctx, terminal); err == nil {
			if !hasStartTurn {
				startTurn = snap.Turn
			}
			initial = snap
		}
	}
	if observe(initial) {
		return
	}

	pollTicker := time.NewTicker(time.Second)
	defer pollTicker.Stop()
	for {
		select {
		case <-tctx.Done():
			finish(nil)
			return
		case req := <-control.requests:
			if err := req.ctx.Err(); err != nil {
				req.result <- err
				continue
			}
			if req.paused && uncertainPause != nil {
				req.result <- errors.New("workflow pause unconfirmed, resume before pausing again")
				continue
			}
			if uncertainPause == nil && req.paused == (pause != nil) {
				req.result <- nil
				continue
			}
			if req.paused {
				if curStatus != "running" {
					req.result <- errors.New("workflow action is not running")
					continue
				}
				ctx, cancel := context.WithTimeout(req.ctx, 9*time.Second)
				stop := context.AfterFunc(tctx, cancel)
				agent, err := m.pauseWorkflowAgent(ctx, control)
				stop()
				ctxErr := ctx.Err()
				cancel()
				if agent == nil {
					req.result <- err
					continue
				}
				if pending, ok := agent.(*uncertainRemotePause); ok {
					uncertainPause = pending
					req.result <- err
					continue
				}
				pause = agent
				getFailures = 0
				if err == nil && ctxErr != nil {
					releaseErr := release()
					if pause == nil {
						req.result <- ctxErr
						if releaseErr == nil {
							continue
						}
						finish(releaseErr)
						return
					}
					err = errors.Join(ctxErr, releaseErr)
				}
				pausedAt = time.Now()
				msg := ""
				if err != nil {
					msg = err.Error()
				}
				emit("paused", lastOutput, msg, false)
				req.result <- err
				continue
			}
			wasPaused := pause != nil
			if err := release(); err != nil {
				req.result <- err
				if pause != nil || uncertainPause != nil {
					continue
				}
				finish(err)
				return
			}
			if wasPaused {
				deadline = deadline.Add(time.Since(pausedAt))
				emit("running", lastOutput, "", false)
			}
			req.result <- nil
		case <-pollTicker.C:
			if pause != nil {
				snap, err := m.getHerdrTerm(tctx, terminal)
				if tctx.Err() != nil || errors.Is(err, errHerdrRetired) {
					finish(nil)
					return
				}
				if err != nil && !herdrTerminalNotFound(err) {
					continue
				}
				if err != nil || snap.State == "finished" || snap.Name != control.terminal.Name || snap.Address != terminal {
					finish(nil)
					return
				}
				continue
			}
			if time.Now().After(deadline) {
				finish(errors.New("workflow trace timed out"))
				return
			}
			snap, err := m.getHerdrTerm(tctx, terminal)
			if err != nil {
				if tctx.Err() != nil || (uncertainPause != nil && errors.Is(err, errHerdrRetired)) {
					finish(nil)
					return
				}
				getFailures++
				if getFailures < traceMaxGetFailures {
					continue
				}
				finish(err)
				return
			}
			getFailures = 0
			if observe(snap) {
				return
			}
		}
	}
}
