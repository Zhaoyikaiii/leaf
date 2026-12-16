package acp

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	maxTraceBytes    = 24 * 1024
	traceMaxDuration = 2 * time.Hour
	traceReadLines   = 240
)

// HerdrTraceUpdate describes a streaming or final snapshot of a workflow-spawned Herdr terminal.
type HerdrTraceUpdate struct {
	Status string // "running" | "blocked" | "applied" | "failed"
	Output string
	Error  string
	Done   bool
}

// StripTerminalANSI cleans ANSI CSI/OSC/control sequences and collapses CR line
// overwrites so raw terminal streams render as a readable execution trace.
func StripTerminalANSI(raw string) string {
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
	return strings.TrimRight(strings.Join(lines, "\n"), " \t\n")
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

// TrackHerdrTrace polls Herdr's native VT100-emulated screen (`terminal.read`)
// and terminal status (`terminal.get`) so full-screen TUIs render cleanly with
// zero ANSI noise or duplicated spinner redraws, both live and after stopping.
func (m *Manager) TrackHerdrTrace(ctx context.Context, terminal string, onUpdate func(HerdrTraceUpdate)) {
	if strings.TrimSpace(terminal) == "" || onUpdate == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		tctx, cancel := context.WithTimeout(ctx, traceMaxDuration)
		defer cancel()

		var startTurn int
		if snap, err := m.getHerdrTerm(tctx, terminal); err == nil {
			startTurn = snap.Turn
		}

		pollTicker := time.NewTicker(1 * time.Second)
		defer pollTicker.Stop()

		sawWorking := false
		curStatus := "running"
		lastOutput := ""
		emit := func(status, out, errMsg string, done bool) {
			if out == "" {
				out = lastOutput
			} else {
				lastOutput = out
			}
			if !done && out == lastOutput && status == curStatus && errMsg == "" {
				return
			}
			curStatus = status
			onUpdate(HerdrTraceUpdate{Status: status, Output: out, Error: errMsg, Done: done})
		}

		// Initial quick screen read so booting/early prompts appear promptly.
		if text, err := m.readHerdrScreen(tctx, terminal); err == nil && text != "" {
			lastOutput = text
			onUpdate(HerdrTraceUpdate{Status: curStatus, Output: text})
		}

		for {
			select {
			case <-tctx.Done():
				finalOut, _ := m.readHerdrScreen(context.Background(), terminal)
				emit("applied", finalOut, "", true)
				return
			case <-pollTicker.C:
				snap, err := m.getHerdrTerm(tctx, terminal)
				if err != nil {
					if tctx.Err() != nil {
						return
					}
					status, errMsg := "applied", ""
					if lastOutput == "" {
						status, errMsg = "failed", err.Error()
					}
					onUpdate(HerdrTraceUpdate{Status: status, Output: lastOutput, Error: errMsg, Done: true})
					return
				}

				text, readErr := m.readHerdrScreen(tctx, terminal)
				screenChanged := readErr == nil && text != "" && text != lastOutput
				if screenChanged {
					lastOutput = text
				}

				state, msg := parseHerdrStatusField(snap.Status)
				switch state {
				case "working":
					sawWorking = true
					if curStatus != "running" || screenChanged {
						curStatus = "running"
						onUpdate(HerdrTraceUpdate{Status: "running", Output: lastOutput})
					}
				case "blocked":
					sawWorking = true
					if curStatus != "blocked" || screenChanged {
						curStatus = "blocked"
						onUpdate(HerdrTraceUpdate{Status: "blocked", Output: lastOutput})
					}
				case "error":
					finalOut, _ := m.readHerdrScreen(context.Background(), terminal)
					emit("failed", finalOut, firstNonEmpty(msg, "Herdr 终端执行出错"), true)
					return
				case "done":
					finalOut, _ := m.readHerdrScreen(context.Background(), terminal)
					emit("applied", finalOut, "", true)
					return
				case "idle":
					if sawWorking || snap.Turn > startTurn {
						finalOut, _ := m.readHerdrScreen(context.Background(), terminal)
						emit("applied", finalOut, "", true)
						return
					}
					if screenChanged {
						onUpdate(HerdrTraceUpdate{Status: curStatus, Output: lastOutput})
					}
				default:
					if screenChanged {
						onUpdate(HerdrTraceUpdate{Status: curStatus, Output: lastOutput})
					}
				}

				if snap.State == "finished" {
					status, errMsg := "applied", ""
					if snap.ExitCode != nil && *snap.ExitCode != 0 {
						status, errMsg = "failed", fmt.Sprintf("Herdr 终端已退出 (code %d)", *snap.ExitCode)
					}
					finalOut, _ := m.readHerdrScreen(context.Background(), terminal)
					emit(status, finalOut, errMsg, true)
					return
				}
			}
		}
	}()
}
