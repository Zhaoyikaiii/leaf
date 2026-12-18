package acp

import (
	"context"
	"strings"
	"testing"
	"time"
)

func nextACPEvent(t *testing.T, events <-chan Event, kind string) Event {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Type == kind {
				return ev
			}
			if ev.Type == "error" || ev.Type == "turn_done" || ev.Type == "message_chunk" || ev.Type == "permission" || ev.Status == "disconnected" {
				t.Fatalf("unexpected event while waiting for %q: %+v", kind, ev)
			}
		case <-timeout:
			t.Fatalf("timeout waiting for %q", kind)
		}
	}
}

func TestCloseWhileConnecting(t *testing.T) {
	var m *Manager
	events := make(chan Event, 16)
	m = newMockManager(t, PolicyMCPAuto, func(ev Event) {
		events <- ev
		if ev.Status == "connecting" {
			m.CloseAll()
		}
	})
	defer m.CloseAll()
	if err := m.Prompt(context.Background(), PromptRequest{CardID: "c", TurnID: "old", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	done := nextACPEvent(t, events, "turn_done")
	if done.StopReason != "cancelled" || done.TurnID != "old" {
		t.Fatal(done)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sessions) != 0 {
		t.Fatal("retained a cancelled startup")
	}
}

func TestPolicyDuringStartupAndCancelBeforeRetry(t *testing.T) {
	var m *Manager
	events := make(chan Event, 32)
	m = newMockManager(t, PolicyMCPAuto, func(ev Event) {
		if ev.Status == "connecting" {
			_ = m.SetPolicy(ev.CardID, "ask")
		}
		events <- ev
	})
	defer m.CloseAll()
	prompt := func(id string) error {
		return m.Prompt(context.Background(), PromptRequest{CardID: "c", TurnID: id, Text: "hello"})
	}
	if err := prompt("one"); err != nil {
		t.Fatal(err)
	}
	first := nextACPEvent(t, events, "permission")
	if first.Policy != PolicyAsk || first.TurnID != "one" || !first.Permission.IsWuweiMCP {
		t.Fatal(first)
	}
	if err := prompt("overlap"); err == nil {
		t.Fatal("allowed a concurrent turn")
	}
	if err := m.Cancel("c", "one"); err != nil {
		t.Fatal(err)
	}
	// The mock deliberately sends text after the cancelled permission.
	done := nextACPEvent(t, events, "turn_done")
	if done.StopReason != "cancelled" || done.SessionID == "" {
		t.Fatal(done)
	}
	if err := prompt("two"); err != nil {
		t.Fatal(err)
	}
	second := nextACPEvent(t, events, "permission")
	// A delayed second click on the first turn's Stop must not cancel this turn.
	if err := m.Cancel("c", "one"); err != nil {
		t.Fatal(err)
	}
	if second.TurnID != "two" || second.Generation != first.Generation || first.Permission.RequestID == second.Permission.RequestID {
		t.Fatal(second)
	}
	if err := m.RespondPermission(second.Permission.RequestID, "not-an-option"); err == nil {
		t.Fatal("unknown option accepted")
	}
	if err := m.RespondPermission(second.Permission.RequestID, "reject-once"); err != nil {
		t.Fatal(err)
	}
	reply := nextACPEvent(t, events, "message_chunk")
	if !strings.Contains(reply.Text, "wuwei=reject-once") || reply.TurnID != "two" {
		t.Fatal(reply)
	}
	if done := nextACPEvent(t, events, "turn_done"); done.StopReason != "end_turn" {
		t.Fatal(done)
	}
}

func TestVaultChangeDuringSessionReuse(t *testing.T) {
	m := newMockManager(t, PolicyAsk, nil)
	defer m.CloseAll()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := m.Start(ctx, StartRequest{CardID: "c"})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Capabilities.Image || !info.Capabilities.LoadSession || len(info.Capabilities.AuthMethods) != 1 {
		t.Fatal(info.Capabilities)
	}
	req := PromptRequest{CardID: "c", Text: "hello", VaultRoot: "a different vault"}
	if err := m.Prompt(ctx, req); err == nil {
		t.Fatal("accepted stale vault")
	}
	target := m.opts.MCPTarget
	m.opts.MCPTarget = func() (string, string, string, error) {
		if !m.mu.TryLock() {
			t.Fatal("desktop callback under Manager lock")
		}
		m.mu.Unlock()
		m.CloseAll()
		return target()
	}
	req.VaultRoot = info.VaultRoot
	if err := m.Prompt(ctx, req); err == nil {
		t.Fatal("accepted a request spanning a vault switch")
	}
}

func TestFailedHandshake(t *testing.T) {
	for problem, hint := range map[string]string{"auth": "CLI Login", "version": "版本 2"} {
		t.Run(problem, func(t *testing.T) {
			t.Setenv("WUWEI_TEST_ACP_ERROR", problem)
			m := newMockManager(t, PolicyAsk, nil)
			defer m.CloseAll()
			if _, err := m.Start(context.Background(), StartRequest{CardID: "c"}); err == nil || !strings.Contains(err.Error(), hint) {
				t.Fatalf("expected %q, got %v", hint, err)
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if len(m.sessions) != 0 {
				t.Fatal("failed session was retained")
			}
		})
	}
}

// Cancel from the running callback, before session/prompt reaches the pipe.
// The mock only responds if session/cancel subsequently arrives on that pipe.
func TestCancelDoesNotOvertakePrompt(t *testing.T) {
	var m *Manager
	events := make(chan Event, 16)
	m = newMockManager(t, PolicyAsk, func(ev Event) {
		events <- ev
		if ev.Status == "running" {
			_ = m.Cancel(ev.CardID, ev.TurnID)
		}
	})
	defer m.CloseAll()
	if err := m.Prompt(t.Context(), PromptRequest{CardID: "c", Text: "WAIT_FOR_CANCEL"}); err != nil {
		t.Fatal(err)
	}
	for nextACPEvent(t, events, "status").Status != "cancelling" {
	}
	done := nextACPEvent(t, events, "turn_done")
	if done.StopReason != "cancelled" || done.SessionID != "sess-mock-1" {
		t.Fatalf("expected agent acknowledgement on the live session, got %+v", done)
	}
}
