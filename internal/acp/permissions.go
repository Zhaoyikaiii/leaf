package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"leaf.local/app/internal/mcptools"
)

type pendingPermission struct {
	session *cardSession
	options []PermissionOption
	ch      chan string
}

type toolMeta struct {
	name     string
	title    string
	kind     string
	identity toolIdentity
	input    string
}

func (s *cardSession) recordToolUpdate(u sessionUpdateEnvelope) *ToolEvent {
	id := firstNonEmpty(u.ToolCallID, "tool")
	meta := s.tools[id]
	if meta == nil {
		meta = &toolMeta{}
		s.tools[id] = meta
	}
	if u.Name != "" {
		meta.name = u.Name
	}
	if u.Title != "" {
		meta.title = u.Title
	}
	if u.Kind != "" {
		meta.kind = u.Kind
	}
	if input := compactJSON(u.RawInput, 1200); input != "" {
		meta.input = input
	}
	meta.identity.merge(identifyTool(u.Name, u.RawInput, u.Meta))

	output := compactJSON(u.RawOutput, 1600)
	if output == "" {
		output = extractContentText(u.Content)
	}
	var locs []string
	for _, loc := range u.Locations {
		if loc.Path != "" {
			locs = append(locs, loc.Path)
		}
	}
	return &ToolEvent{
		ID:        id,
		Name:      meta.name,
		Title:     firstNonEmpty(meta.title, meta.name, id),
		Kind:      meta.kind,
		Status:    firstNonEmpty(u.Status, "in_progress"),
		IsLeafMCP: meta.identity.leaf(),
		Input:     meta.input,
		Output:    output,
		Locations: locs,
	}
}

func (m *Manager) handleRequest(ctx context.Context, sess *cardSession, turn *promptTurn, method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "session/request_permission":
		var req requestPermissionParams
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid permission params"}
		}
		return m.resolvePermission(ctx, sess, turn, req), nil

	case "fs/read_text_file", "fs/write_text_file", "terminal/create", "terminal/output", "terminal/wait_for_exit", "terminal/kill", "terminal/release":
		return nil, &rpcError{
			Code:    -32601,
			Message: "Leaf disables direct fs/terminal client capabilities; please use the injected leaf MCP tools (" + mcptools.Summary() + ").",
		}
	default:
		return nil, &rpcError{Code: -32601, Message: "method not supported: " + method}
	}
}

// A title or a bare tool name is display text, never proof of origin. Retain a
// conflicting identity across partial updates so a later field cannot undo it.
type toolIdentity struct {
	tool     string
	conflict bool
}

func (id *toolIdentity) merge(other toolIdentity) {
	if other.conflict || (other.tool != "" && id.tool != "" && other.tool != id.tool) {
		id.conflict = true
	}
	if other.tool != "" {
		id.tool = other.tool
	}
}

func (id toolIdentity) leaf() bool {
	known, _ := mcptools.Classify(id.tool)
	return !id.conflict && known
}

func identifyTool(name string, raw json.RawMessage, meta toolMetadata) toolIdentity {
	var id toolIdentity
	add := func(server, tool string) {
		id.merge(toolIdentity{tool: tool, conflict: server != mcptools.Server || tool == ""})
	}
	if mcp := meta.Gemini.MCP; mcp != nil {
		add(mcp.Server, mcp.Tool)
	}
	var wrapper struct {
		Server string `json:"serverName"`
		Tool   string `json:"toolName"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &wrapper); err != nil {
			id.conflict = true
		}
		if wrapper.Server != "" || wrapper.Tool != "" {
			if name == "call_mcp_tool" || strings.HasPrefix(name, "mcp__") || id.tool != "" {
				add(wrapper.Server, wrapper.Tool)
			} else {
				id.conflict = true
			}
		}
	}
	switch {
	case strings.HasPrefix(name, "mcp__leaf__"):
		add(mcptools.Server, strings.TrimPrefix(name, "mcp__leaf__"))
	case strings.HasPrefix(name, "leaf:"):
		add(mcptools.Server, strings.TrimPrefix(name, "leaf:"))
	case name == "", name == "call_mcp_tool":
	case name != id.tool:
		id.conflict = true
	}
	return id
}

func pickAllowOption(options []PermissionOption) string {
	for _, opt := range options {
		if opt.Kind == "allow_once" {
			return opt.OptionID
		}
	}
	return ""
}

func permissionResult(choice string) requestPermissionResult {
	if choice == "" {
		return requestPermissionResult{Outcome: permissionOutcome{Outcome: "cancelled"}}
	}
	return requestPermissionResult{Outcome: permissionOutcome{Outcome: "selected", OptionID: choice}}
}

func (m *Manager) resolvePermission(ctx context.Context, s *cardSession, turn *promptTurn, req requestPermissionParams) requestPermissionResult {
	call := req.ToolCall
	m.mu.Lock()
	if m.sessions[s.cardID] != s || req.SessionID == "" || req.SessionID != s.sessionID || turn == nil || s.turn != turn || turn.cancelling || ctx.Err() != nil {
		m.mu.Unlock()
		return permissionResult("")
	}
	var meta toolMeta
	if known := s.tools[call.ToolCallID]; known != nil {
		meta = *known
	}
	meta.identity.merge(identifyTool(call.Name, call.RawInput, call.Meta))
	leaf := meta.identity.leaf()
	_, readOnly := mcptools.Classify(meta.identity.tool)
	auto := s.policy == PolicyYOLO || (leaf && (s.policy == PolicyMCPAuto || s.policy == PolicyMCPRead && readOnly))
	if choice := pickAllowOption(req.Options); auto && choice != "" {
		m.mu.Unlock()
		return permissionResult(choice)
	}
	m.seq++
	id := fmt.Sprintf("perm-%d", m.seq)
	p := &pendingPermission{session: s, options: req.Options, ch: make(chan string, 1)}
	m.permissions[id] = p
	ev := s.event("permission")
	m.mu.Unlock()
	name := firstNonEmpty(call.Name, meta.name)
	ev.Permission = &PermissionRequest{RequestID: id, ToolCallID: call.ToolCallID, ToolName: name,
		Title: firstNonEmpty(call.Title, meta.title, name, call.ToolCallID, "工具调用"),
		Kind:  firstNonEmpty(call.Kind, meta.kind), IsLeafMCP: leaf,
		Input: firstNonEmpty(compactJSON(call.RawInput, 1200), meta.input), Options: req.Options}
	m.emit(ev)
	select {
	case choice := <-p.ch:
		return permissionResult(choice)
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.permissions, id)
		m.mu.Unlock()
		return permissionResult("")
	}
}

func (m *Manager) RespondPermission(requestID, optionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.permissions[requestID]
	if p == nil {
		return nil
	}
	if optionID != "" && !slices.ContainsFunc(p.options, func(o PermissionOption) bool { return o.OptionID == optionID }) {
		return fmt.Errorf("无效的权限选项 %q", optionID)
	}
	delete(m.permissions, requestID)
	p.ch <- optionID
	return nil
}

// Each entry owns one buffered result. Only the goroutine removing it can send.
func (m *Manager) resolvePendingLocked(s *cardSession, allow bool) {
	for id, p := range m.permissions {
		if p.session != s {
			continue
		}
		choice := ""
		if allow {
			choice = pickAllowOption(p.options)
			if choice == "" {
				continue
			}
		}
		delete(m.permissions, id)
		p.ch <- choice
	}
}

func (m *Manager) SetPolicy(cardID, raw string) error {
	m.mu.Lock()
	s := m.sessions[cardID]
	if s == nil {
		m.mu.Unlock()
		return nil
	}
	s.policy = NormalizePolicy(raw)
	if s.policy == PolicyYOLO {
		m.resolvePendingLocked(s, true)
	}
	m.mu.Unlock()
	return nil
}
