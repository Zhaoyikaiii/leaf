// Package acp implements a zero-dependency Agent Client Protocol (ACP) client
// over stdio JSON-RPC 2.0 so Leaf can host ACP agents (such as Gemini CLI and
// Codex ACP) and inject Leaf's own MCP server into every session.
package acp

import "encoding/json"

// PermissionPolicy controls how session/request_permission callbacks from an
// ACP agent are handled for a session.
type PermissionPolicy string

const (
	// PolicyMCPAuto allows Leaf MCP tools automatically and asks the user for
	// non-MCP tools (such as raw filesystem edits or shell commands).
	PolicyMCPAuto PermissionPolicy = "mcp"
	// PolicyYOLO allows every permission request automatically.
	PolicyYOLO PermissionPolicy = "yolo"
	// PolicyMCPRead allows read-only Leaf MCP tools automatically and asks for
	// writes or non-MCP tools.
	PolicyMCPRead PermissionPolicy = "mcp_read"
	// PolicyAsk prompts the user for every permission request.
	PolicyAsk PermissionPolicy = "ask"
)

// NormalizePolicy validates a policy string, using the default only for unset values.
func NormalizePolicy(value string) PermissionPolicy {
	switch PermissionPolicy(value) {
	case "":
		return PolicyMCPAuto
	case PolicyMCPAuto, PolicyYOLO, PolicyMCPRead, PolicyAsk:
		return PermissionPolicy(value)
	default:
		return PolicyAsk
	}
}

// ProviderConfig customizes how a built-in ACP provider is launched.
type ProviderConfig struct {
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
}

// Config holds persisted ACP defaults shared by the desktop host and UI.
type Config struct {
	DefaultProvider string                    `json:"default_provider,omitempty"`
	DefaultPolicy   PermissionPolicy          `json:"default_policy,omitempty"`
	Proxy           string                    `json:"proxy,omitempty"`
	Providers       map[string]ProviderConfig `json:"providers,omitempty"`
}

// ProxyInfo reports the effective proxy detected or configured for ACP subprocesses.
type ProxyInfo struct {
	Active  bool   `json:"active"`
	Source  string `json:"source"` // custom, env, system, none
	HTTP    string `json:"http,omitempty"`
	HTTPS   string `json:"https,omitempty"`
	SOCKS   string `json:"socks,omitempty"`
	NoProxy string `json:"no_proxy,omitempty"`
	Summary string `json:"summary"`
}

// ProviderInfo describes an available ACP provider for the frontend selector.
type ProviderInfo struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Available      bool     `json:"available"`
	Command        string   `json:"command"`
	Args           []string `json:"args"`
	CustomCommand  string   `json:"custom_command,omitempty"`
	CustomArgs     []string `json:"custom_args,omitempty"`
	Detail         string   `json:"detail,omitempty"`
	InstallHint    string   `json:"install_hint,omitempty"`
	ResolvedViaNPX bool     `json:"resolved_via_npx,omitempty"`
}

// StartRequest starts or restarts an ACP session bound to a floating AI card.
type StartRequest struct {
	VaultRoot string `json:"vault_root,omitempty"`
	CardID    string `json:"card_id"`
	Provider  string `json:"provider"`
	Policy    string `json:"policy,omitempty"`
}

// Capabilities are advertised by the agent during the ACP handshake.
type Capabilities struct {
	LoadSession     bool     `json:"load_session"`
	Image           bool     `json:"image"`
	Audio           bool     `json:"audio"`
	EmbeddedContext bool     `json:"embedded_context"`
	AuthMethods     []string `json:"auth_methods,omitempty"`
}

// SessionInfo reports the active ACP session details back to a card.
type SessionInfo struct {
	Generation   uint64           `json:"generation"`
	Capabilities Capabilities     `json:"capabilities"`
	CardID       string           `json:"card_id"`
	SessionID    string           `json:"session_id"`
	Provider     string           `json:"provider"`
	AgentName    string           `json:"agent_name,omitempty"`
	Policy       PermissionPolicy `json:"policy"`
	VaultRoot    string           `json:"vault_root"`
	MCPCommand   string           `json:"mcp_command"`
}

// PromptRequest sends a user turn into a card's ACP session.
type PromptRequest struct {
	VaultRoot   string   `json:"vault_root,omitempty"`
	TurnID      string   `json:"turn_id,omitempty"`
	CardID      string   `json:"card_id"`
	Provider    string   `json:"provider,omitempty"`
	Policy      string   `json:"policy,omitempty"`
	Text        string   `json:"text"`
	ActiveNote  string   `json:"active_note,omitempty"`
	OpenNotes   []string `json:"open_notes,omitempty"`
	SendContext bool     `json:"send_context,omitempty"`
}

// PermissionOption is one choice offered by an agent in session/request_permission.
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// Event is pushed from the Go ACP manager to the frontend for a specific card.
type Event struct {
	Generation   uint64             `json:"generation"`
	TurnID       string             `json:"turn_id,omitempty"`
	Capabilities *Capabilities      `json:"capabilities,omitempty"`
	CardID       string             `json:"card_id"`
	SessionID    string             `json:"session_id,omitempty"`
	Type         string             `json:"type"` // status, message_chunk, thought_chunk, tool_call, permission, turn_done, error
	Status       string             `json:"status,omitempty"`
	Text         string             `json:"text,omitempty"`
	StopReason   string             `json:"stop_reason,omitempty"`
	Error        string             `json:"error,omitempty"`
	Provider     string             `json:"provider,omitempty"`
	AgentName    string             `json:"agent_name,omitempty"`
	Policy       PermissionPolicy   `json:"policy,omitempty"`
	Tool         *ToolEvent         `json:"tool,omitempty"`
	Permission   *PermissionRequest `json:"permission,omitempty"`
}

// ToolEvent represents a tool call created or updated by the agent.
type ToolEvent struct {
	ID        string   `json:"id"`
	Name      string   `json:"name,omitempty"`
	Title     string   `json:"title,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Status    string   `json:"status,omitempty"`
	IsLeafMCP bool     `json:"is_leaf_mcp"`
	Input     string   `json:"input,omitempty"`
	Output    string   `json:"output,omitempty"`
	Locations []string `json:"locations,omitempty"`
}

// PermissionRequest is surfaced inside the AI card when user approval is required.
type PermissionRequest struct {
	RequestID  string             `json:"request_id"`
	ToolCallID string             `json:"tool_call_id,omitempty"`
	Title      string             `json:"title"`
	ToolName   string             `json:"tool_name,omitempty"`
	Kind       string             `json:"kind,omitempty"`
	IsLeafMCP  bool               `json:"is_leaf_mcp"`
	Input      string             `json:"input,omitempty"`
	Options    []PermissionOption `json:"options"`
}

// --- JSON-RPC 2.0 & ACP Wire Types ---

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

type initializeParams struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities clientCapabilities `json:"clientCapabilities"`
	ClientInfo         clientInfo         `json:"clientInfo"`
}

type clientCapabilities struct {
	FS       fsCapabilities `json:"fs"`
	Terminal bool           `json:"terminal"`
}

type fsCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

type clientInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

type initializeResult struct {
	AgentCapabilities struct {
		LoadSession bool `json:"loadSession"`
		Prompt      struct {
			Image           bool `json:"image"`
			Audio           bool `json:"audio"`
			EmbeddedContext bool `json:"embeddedContext"`
		} `json:"promptCapabilities"`
	} `json:"agentCapabilities"`
	AuthMethods []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"authMethods"`
	ProtocolVersion int `json:"protocolVersion"`
	AgentInfo       *struct {
		Name    string `json:"name"`
		Title   string `json:"title,omitempty"`
		Version string `json:"version,omitempty"`
	} `json:"agentInfo,omitempty"`
}

type envVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type mcpServerStdio struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []envVar `json:"env"`
}

type newSessionParams struct {
	Cwd        string           `json:"cwd"`
	MCPServers []mcpServerStdio `json:"mcpServers"`
}

type newSessionResult struct {
	SessionID string `json:"sessionId"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type promptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []contentBlock `json:"prompt"`
}

type promptResult struct {
	StopReason string `json:"stopReason,omitempty"`
}

type cancelParams struct {
	SessionID string `json:"sessionId"`
}

type sessionUpdateParams struct {
	SessionID string          `json:"sessionId"`
	Update    json.RawMessage `json:"update"`
}

type toolMetadata struct {
	Gemini struct {
		MCP *struct {
			Server string `json:"server_name"`
			Tool   string `json:"tool_name"`
		} `json:"mcp"`
	} `json:"gemini-cli"`
}

type sessionUpdateEnvelope struct {
	Meta          toolMetadata    `json:"_meta"`
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content,omitempty"`
	ToolCallID    string          `json:"toolCallId,omitempty"`
	Title         string          `json:"title,omitempty"`
	Name          string          `json:"name,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Status        string          `json:"status,omitempty"`
	RawInput      json.RawMessage `json:"rawInput,omitempty"`
	RawOutput     json.RawMessage `json:"rawOutput,omitempty"`
	Locations     []struct {
		Path string `json:"path"`
	} `json:"locations,omitempty"`
}

type requestPermissionParams struct {
	SessionID string `json:"sessionId"`
	ToolCall  struct {
		Meta       toolMetadata    `json:"_meta"`
		ToolCallID string          `json:"toolCallId"`
		Title      string          `json:"title,omitempty"`
		Name       string          `json:"name,omitempty"`
		Kind       string          `json:"kind,omitempty"`
		RawInput   json.RawMessage `json:"rawInput,omitempty"`
	} `json:"toolCall"`
	Options []PermissionOption `json:"options"`
}

type permissionOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}

type requestPermissionResult struct {
	Outcome permissionOutcome `json:"outcome"`
}
