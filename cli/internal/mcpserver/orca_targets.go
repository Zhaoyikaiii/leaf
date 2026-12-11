package mcpserver

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orcaTerminal struct {
	Handle, AgentIdentity, Verdict, Title, PaneTitle, WorktreeID string
	Connected, Orphaned                                          bool
}

func (t orcaTerminal) openAgent() bool {
	return strings.HasPrefix(t.Handle, "term_") && t.Connected && !t.Orphaned &&
		t.AgentIdentity != "" && (t.Verdict == "" || t.Verdict == "live")
}

type handoffTarget struct {
	Address     string `json:"address"`
	Kind        string `json:"kind"`
	Agent       string `json:"agent,omitempty"`
	Title       string `json:"title,omitempty"`
	WorkspaceID string `json:"workspace_id"`
	Workspace   string `json:"workspace,omitempty"`
}

type orcaChat struct {
	Kind, OrcaSessionID, Agent, Title, WorktreeID, Workspace, HostID, PaneKey string
}

func (c orcaChat) open(ids map[string]bool) bool {
	if c.Kind != "chat" || c.OrcaSessionID == "" || (c.HostID != "" && c.HostID != "local") {
		return false
	}
	// Across /clear the mailbox keeps the root ID. The tab tracks the new session.
	if pane, ok := strings.CutPrefix(c.PaneKey, "structured-agent-session-"); ok {
		id, _, _ := strings.Cut(pane, ":")
		return ids[id]
	}
	return ids[c.OrcaSessionID]
}

type handoffTargets struct {
	Targets   []handoffTarget `json:"targets"`
	Truncated bool            `json:"truncated"`
	Warnings  []string        `json:"warnings,omitempty"`
}

func listHandoffTargets(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, handoffTargets, error) {
	var chats struct {
		Agents    []orcaChat
		Truncated bool
	}
	var terminals struct {
		Terminals []orcaTerminal
		Truncated bool
	}
	chatErr := callOrca(ctx, &chats, "agent", "list")
	termErr := callOrca(ctx, &terminals, "terminal", "list")
	out := handoffTargets{Targets: []handoffTarget{}, Truncated: chats.Truncated || terminals.Truncated}
	var ids map[string]bool
	if chatErr == nil && slices.ContainsFunc(chats.Agents, func(c orcaChat) bool { return c.Kind == "chat" }) {
		ids, chatErr = openOrcaChatIDs(ctx)
	}
	if chatErr != nil && termErr != nil {
		return nil, out, errors.Join(chatErr, termErr)
	}
	if chatErr != nil {
		out.Warnings = append(out.Warnings, chatErr.Error())
	} else {
		for _, chat := range chats.Agents {
			if chat.open(ids) {
				out.Targets = append(out.Targets, handoffTarget{
					Address: "orca_session_id:" + chat.OrcaSessionID, Kind: "chat",
					Agent: chat.Agent, Title: chat.Title, WorkspaceID: chat.WorktreeID, Workspace: chat.Workspace,
				})
			}
		}
	}
	if termErr != nil {
		out.Warnings = append(out.Warnings, termErr.Error())
	} else {
		for _, t := range terminals.Terminals {
			if t.openAgent() {
				title := t.PaneTitle
				if title == "" {
					title = t.Title
				}
				out.Targets = append(out.Targets, handoffTarget{
					Address: t.Handle, Kind: "terminal", Agent: t.AgentIdentity, Title: title, WorkspaceID: t.WorktreeID,
				})
			}
		}
	}
	return nil, out, nil
}
