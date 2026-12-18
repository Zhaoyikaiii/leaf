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
		{"untruncated input", PolicyMCPRead, "call_mcp_tool", `{"Arguments":"` + strings.Repeat("a", 2048) + `","ServerName":"wuwei","ToolName":"read_note"}`, "once"},
		{"write", PolicyMCPRead, "wuwei:create_related_note", "", "deny"},
		{"read", PolicyMCPRead, "mcp__wuwei__read_note", "", "once"},
		{"permanent only", PolicyYOLO, "mcp__wuwei__read_note", "", "deny"},
		{"metadata", PolicyMCPRead, "", "", "once"},
		{"conflict", PolicyMCPAuto, "mcp__wuwei__read_note", "", "deny"},
		{"expired turn", PolicyYOLO, "wuwei:edit_note", "", ""},
		{"other session", PolicyYOLO, "wuwei:edit_note", "", ""},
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
			req.ToolCall.Title = "wuwei:read_note"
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
				if err := json.Unmarshal([]byte(`{"gemini-cli":{"mcp":{"server_name":"wuwei","tool_name":"read_note"}}}`), &req.ToolCall.Meta); err != nil {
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

func TestCodexMCPIdentification(t *testing.T) {
	const start = `{"sessionUpdate":"tool_call","toolCallId":"id","kind":"execute","title":"wuwei: query_vault",
	"status":"in_progress","rawInput":{"server":"wuwei","tool":"query_vault","arguments":{"q":"test"}},
	"_meta":{"is_mcp_tool_call":true}}`
	var update sessionUpdateEnvelope
	if err := json.Unmarshal([]byte(start), &update); err != nil {
		t.Fatal(err)
	}
	s := &cardSession{tools: make(map[string]*toolMeta)}
	if !s.recordToolUpdate(update).IsWuweiMCP {
		t.Fatal("unrecognized Codex MCP call")
	}
	done := s.recordToolUpdate(sessionUpdateEnvelope{ToolCallID: "id", SessionUpdate: "tool_call_update", Status: "completed"})
	if !done.IsWuweiMCP || done.Title != "wuwei: query_vault" {
		t.Fatalf("lost tool identity at completion: %+v", done)
	}
	for _, tc := range []struct {
		name, raw string
		marked    bool
	}{
		{"", string(update.RawInput), false},
		{"shell", string(update.RawInput), true},
		{"", `{"server":"other","tool":"query_vault"}`, true},
		{"", `{"server":"wuwei","tool":"query_vault","serverName":"wuwei","toolName":"edit_note"}`, true},
		{"", `{"server":"wuwei","tool":"unknown"}`, true},
	} {
		if got := identifyTool(tc.name, json.RawMessage(tc.raw), toolMetadata{IsMCPToolCall: tc.marked}); got.wuwei() {
			t.Errorf("unexpected Wuwei identity for %+v", tc)
		}
	}
}
