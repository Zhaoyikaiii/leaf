package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPermissionSourceAndScope(t *testing.T) {
	once := PermissionOption{OptionID: "once", Kind: "allow_once"}
	always := PermissionOption{OptionID: "always", Kind: "allow_always"}
	deny := PermissionOption{OptionID: "deny", Kind: "reject_once"}
	for _, tc := range []struct {
		desc            string
		policy          PermissionPolicy
		name, raw, want string
	}{
		{"other server", PolicyMCPRead, "call_mcp_tool", `{"ServerName":"other","ToolName":"read_note"}`, "deny"},
		{"title only", PolicyMCPAuto, "", "", "deny"},
		{"bare name", PolicyMCPAuto, "read_note", "", "deny"},
		{"untruncated input", PolicyMCPRead, "call_mcp_tool", `{"Arguments":"` + strings.Repeat("a", 2048) + `","ServerName":"leaf","ToolName":"read_note"}`, "once"},
		{"write", PolicyMCPRead, "leaf:create_related_note", "", "deny"},
		{"read", PolicyMCPRead, "mcp__leaf__read_note", "", "once"},
		{"permanent only", PolicyYOLO, "mcp__leaf__read_note", "", "deny"},
		{"metadata", PolicyMCPRead, "", "", "once"},
		{"conflict", PolicyMCPAuto, "mcp__leaf__read_note", "", "deny"},
		{"expired turn", PolicyYOLO, "leaf:edit_note", "", ""},
		{"other session", PolicyYOLO, "leaf:edit_note", "", ""},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			s := &cardSession{sessionID: "s", cardID: "c", turn: &promptTurn{}, policy: tc.policy, tools: make(map[string]*toolMeta)}
			m := NewManager(Options{})
			m.sessions["c"] = s
			m.opts.Emit = func(ev Event) {
				if err := m.RespondPermission(ev.Permission.RequestID, "deny"); err != nil {
					t.Fatal(err)
				}
			}
			req := requestPermissionParams{SessionID: "s", Options: []PermissionOption{always, deny, once}}
			req.ToolCall.ToolCallID = "id"
			req.ToolCall.Title = "leaf:read_note"
			req.ToolCall.Name = tc.name
			req.ToolCall.RawInput = json.RawMessage(tc.raw)
			turn := s.turn
			switch tc.desc {
			case "expired turn":
				turn = &promptTurn{}
			case "other session":
				req.SessionID = "old"
			case "permanent only":
				req.Options = req.Options[:2]
				m.opts.Emit = func(ev Event) {
					_ = m.SetPolicy("c", "yolo")
					_ = m.RespondPermission(ev.Permission.RequestID, "deny")
				}
			case "metadata":
				if err := json.Unmarshal([]byte(`{"gemini-cli":{"mcp":{"server_name":"leaf","tool_name":"read_note"}}}`), &req.ToolCall.Meta); err != nil {
					t.Fatal(err)
				}
			case "conflict":
				s.recordToolUpdate(sessionUpdateEnvelope{ToolCallID: "id", Name: "mcp__other__read_note"})
			}
			got := m.resolvePermission(context.Background(), s, turn, req).Outcome
			if got.OptionID != tc.want || (got.Outcome == "cancelled") != (tc.want == "") {
				t.Fatalf("want %q, got %+v", tc.want, got)
			}
		})
	}
}
