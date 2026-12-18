package acp

import (
	"encoding/json"
	"strings"
)

type PermissionPolicy string

const (
	PolicyMCPAuto PermissionPolicy = "mcp"
	PolicyYOLO    PermissionPolicy = "yolo"
	PolicyMCPRead PermissionPolicy = "mcp_read"
	PolicyAsk     PermissionPolicy = "ask"

	ProviderGemini = "gemini"
	ProviderCodex  = "codex"
)

func NormalizePolicy(v string) PermissionPolicy {
	switch PermissionPolicy(v) {
	case "":
		return PolicyMCPAuto
	case PolicyMCPAuto, PolicyYOLO, PolicyMCPRead, PolicyAsk:
		return PermissionPolicy(v)
	default:
		return PolicyAsk
	}
}

func IsValidProvider(id string) bool {
	return id == ProviderGemini || id == ProviderCodex || strings.HasPrefix(id, "herdr:")
}

func CleanConfig(cfg Config) Config {
	clean := Config{
		Capabilities:    cfg.Capabilities,
		DefaultProvider: strings.TrimSpace(cfg.DefaultProvider),
		DefaultPolicy:   NormalizePolicy(string(cfg.DefaultPolicy)),
		Proxy:           strings.TrimSpace(cfg.Proxy),
	}
	if !IsValidProvider(clean.DefaultProvider) {
		clean.DefaultProvider = ProviderGemini
	}
	for id, p := range cfg.Providers {
		cmd := strings.TrimSpace(p.Command)
		var args []string
		for _, a := range p.Args {
			if a = strings.TrimSpace(a); a != "" {
				args = append(args, a)
			}
		}
		entry := ProviderConfig{Command: cmd, Args: args}
		if id == ProviderCodex {
			entry.SystemCodex = p.SystemCodex
			if !strings.ContainsAny(p.ModelProvider, "\x00\r\n") {
				entry.ModelProvider = strings.TrimSpace(p.ModelProvider)
			}
		}
		if cmd != "" || len(args) > 0 || entry.SystemCodex || entry.ModelProvider != "" {
			if clean.Providers == nil {
				clean.Providers = make(map[string]ProviderConfig)
			}
			clean.Providers[id] = entry
		}
	}
	return clean
}

type ProviderConfig struct {
	Command       string   `json:"command,omitempty"`
	Args          []string `json:"args,omitempty"`
	SystemCodex   bool     `json:"system_codex,omitempty"`
	ModelProvider string   `json:"model_provider,omitempty"`
}

type Config struct {
	Capabilities    []CapabilityRule          `json:"capabilities,omitempty"`
	DefaultProvider string                    `json:"default_provider,omitempty"`
	DefaultPolicy   PermissionPolicy          `json:"default_policy,omitempty"`
	Proxy           string                    `json:"proxy,omitempty"`
	Providers       map[string]ProviderConfig `json:"providers,omitempty"`
}

type ProxyInfo struct {
	Active  bool   `json:"active"`
	Source  string `json:"source"`
	HTTP    string `json:"http,omitempty"`
	HTTPS   string `json:"https,omitempty"`
	SOCKS   string `json:"socks,omitempty"`
	NoProxy string `json:"no_proxy,omitempty"`
	Summary string `json:"summary"`
}

type ProviderInfo struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Runtime        string   `json:"runtime,omitempty"`
	Available      bool     `json:"available"`
	Command        string   `json:"command"`
	Args           []string `json:"args"`
	CustomCommand  string   `json:"custom_command,omitempty"`
	CustomArgs     []string `json:"custom_args,omitempty"`
	Detail         string   `json:"detail,omitempty"`
	InstallHint    string   `json:"install_hint,omitempty"`
	ResolvedViaNPX bool     `json:"resolved_via_npx,omitempty"`
}

type StartRequest struct {
	GroupID   string `json:"group_id,omitempty"`
	VaultRoot string `json:"vault_root,omitempty"`
	CardID    string `json:"card_id"`
	Provider  string `json:"provider"`
	Policy    string `json:"policy,omitempty"`
	Terminal  string `json:"terminal,omitempty"`
}

type Capabilities struct {
	Models          []ModelChoice `json:"models,omitempty"`
	DefaultModel    string        `json:"default_model,omitempty"`
	LoadSession     bool          `json:"load_session"`
	Image           bool          `json:"image"`
	Audio           bool          `json:"audio"`
	EmbeddedContext bool          `json:"embedded_context"`
	AuthMethods     []string      `json:"auth_methods,omitempty"`
}

type SessionInfo struct {
	Generation   uint64           `json:"generation"`
	Capabilities Capabilities     `json:"capabilities"`
	CardID       string           `json:"card_id"`
	SessionID    string           `json:"session_id"`
	Provider     string           `json:"provider"`
	Runtime      string           `json:"runtime,omitempty"`
	Terminal     string           `json:"terminal,omitempty"`
	AgentName    string           `json:"agent_name,omitempty"`
	Policy       PermissionPolicy `json:"policy"`
	VaultRoot    string           `json:"vault_root"`
	MCPCommand   string           `json:"mcp_command"`
}

type PromptRequest struct {
	GroupID     string   `json:"group_id,omitempty"`
	HerdrText   bool     `json:"herdr_text,omitempty"`
	Model       string   `json:"model,omitempty"`
	VaultRoot   string   `json:"vault_root,omitempty"`
	TurnID      string   `json:"turn_id,omitempty"`
	CardID      string   `json:"card_id"`
	Provider    string   `json:"provider,omitempty"`
	Policy      string   `json:"policy,omitempty"`
	Terminal    string   `json:"terminal,omitempty"`
	Text        string   `json:"text"`
	ActiveNote  string   `json:"active_note,omitempty"`
	OpenNotes   []string `json:"open_notes,omitempty"`
	SendContext bool     `json:"send_context,omitempty"`
}

type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type Event struct {
	Model        string             `json:"model,omitempty"`
	Generation   uint64             `json:"generation"`
	TurnID       string             `json:"turn_id,omitempty"`
	Capabilities *Capabilities      `json:"capabilities,omitempty"`
	CardID       string             `json:"card_id"`
	SessionID    string             `json:"session_id,omitempty"`
	Runtime      string             `json:"runtime,omitempty"`
	Terminal     string             `json:"terminal,omitempty"`
	Type         string             `json:"type"`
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

type ToolEvent struct {
	ID         string   `json:"id"`
	Name       string   `json:"name,omitempty"`
	Title      string   `json:"title,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Status     string   `json:"status,omitempty"`
	IsWuweiMCP bool     `json:"is_wuwei_mcp"`
	Input      string   `json:"input,omitempty"`
	Output     string   `json:"output,omitempty"`
	Locations  []string `json:"locations,omitempty"`
}

type PermissionRequest struct {
	RequestID  string             `json:"request_id"`
	ToolCallID string             `json:"tool_call_id,omitempty"`
	Title      string             `json:"title"`
	ToolName   string             `json:"tool_name,omitempty"`
	Kind       string             `json:"kind,omitempty"`
	IsWuweiMCP bool               `json:"is_wuwei_mcp"`
	Input      string             `json:"input,omitempty"`
	Options    []PermissionOption `json:"options"`
}

type HerdrMachine struct {
	Name      string `json:"name"`
	Host      string `json:"host,omitempty"`
	Target    string `json:"target,omitempty"`
	State     string `json:"state,omitempty"`
	Version   string `json:"version,omitempty"`
	Session   string `json:"session,omitempty"`
	Temporary bool   `json:"temporary,omitempty"`
	Via       bool   `json:"via,omitempty"`
	Local     bool   `json:"local,omitempty"`
}

type HerdrTemplate struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Command     string `json:"command,omitempty"`
}

type MCPInfo struct {
	URL       string `json:"url"`
	Token     string `json:"token,omitempty"`
	VaultRoot string `json:"vault_root,omitempty"`
	Port      int    `json:"port,omitempty"`
}

type HerdrTerminal struct {
	Address string `json:"address"`
	PID     int    `json:"pid,omitempty"`
	Machine string `json:"machine,omitempty"`
	Name    string `json:"name,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Program string `json:"program,omitempty"`
	Title   string `json:"title,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
	Where   string `json:"where,omitempty"`
	State   string `json:"state,omitempty"`
	Status  string `json:"status,omitempty"`
	Vault   string `json:"vault,omitempty"`
	GroupID string `json:"group_id,omitempty"`
	Turn    int    `json:"turn,omitempty"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	InVault bool   `json:"in_vault,omitempty"`
}

type KillIdleHerdrRequest struct {
	VaultRoot string        `json:"vault_root"`
	GroupID   string        `json:"group_id,omitempty"`
	Terminal  HerdrTerminal `json:"terminal"`
}

type HerdrStatus struct {
	Available    bool            `json:"available"`
	AppAvailable bool            `json:"app_available"`
	CoreName     string          `json:"core_name,omitempty"`
	Version      string          `json:"version,omitempty"`
	Summary      string          `json:"summary,omitempty"`
	Machines     []HerdrMachine  `json:"machines,omitempty"`
	Templates    []HerdrTemplate `json:"templates,omitempty"`
	Terminals    []HerdrTerminal `json:"terminals,omitempty"`
	MCP          *MCPInfo        `json:"mcp,omitempty"`
}

type SpawnHerdrRequest struct {
	WorkflowID, NodeID string   `json:"-"`
	VaultRoot          string   `json:"vault_root,omitempty"`
	GroupID            string   `json:"group_id,omitempty"`
	CardID             string   `json:"card_id,omitempty"`
	Machine            string   `json:"machine,omitempty"`
	Cwd                string   `json:"cwd,omitempty"`
	Command            string   `json:"command,omitempty"`
	Args               []string `json:"args,omitempty"`
	Name               string   `json:"name,omitempty"`
	Prompt             string   `json:"prompt,omitempty"`
}

type BindHerdrRequest struct {
	Terminal  string `json:"terminal"`
	VaultRoot string `json:"vault_root,omitempty"`
	GroupID   string `json:"group_id,omitempty"`
}

type AddMachineRequest struct {
	Name      string `json:"name,omitempty"`
	Target    string `json:"target,omitempty"`
	Via       string `json:"via,omitempty"`
	Session   string `json:"session,omitempty"`
	Temporary bool   `json:"temporary,omitempty"`
}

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

type clientCapabilities struct {
	FS struct {
		ReadTextFile  bool `json:"readTextFile"`
		WriteTextFile bool `json:"writeTextFile"`
	} `json:"fs"`
	Terminal bool `json:"terminal"`
}

type clientInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

type initializeParams struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities clientCapabilities `json:"clientCapabilities"`
	ClientInfo         clientInfo         `json:"clientInfo"`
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
	AuthMethods     []struct{ ID, Name string }            `json:"authMethods"`
	ProtocolVersion int                                    `json:"protocolVersion"`
	AgentInfo       *struct{ Name, Title, Version string } `json:"agentInfo,omitempty"`
}

type mcpServerStdio struct {
	Name    string     `json:"name"`
	Command string     `json:"command"`
	Args    []string   `json:"args"`
	Env     []struct{} `json:"env"`
}

type newSessionParams struct {
	Cwd        string           `json:"cwd"`
	MCPServers []mcpServerStdio `json:"mcpServers"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type promptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []contentBlock `json:"prompt"`
}

type cancelParams struct {
	SessionID string `json:"sessionId"`
}

type toolMetadata struct {
	IsMCPToolCall bool `json:"is_mcp_tool_call"`
	Gemini        struct {
		MCP *struct {
			Server string `json:"server_name"`
			Tool   string `json:"tool_name"`
		} `json:"mcp"`
	} `json:"gemini-cli"`
}

type sessionUpdateEnvelope struct {
	Meta          toolMetadata            `json:"_meta"`
	SessionUpdate string                  `json:"sessionUpdate"`
	Content       json.RawMessage         `json:"content,omitempty"`
	ToolCallID    string                  `json:"toolCallId,omitempty"`
	Title         string                  `json:"title,omitempty"`
	Name          string                  `json:"name,omitempty"`
	Kind          string                  `json:"kind,omitempty"`
	Status        string                  `json:"status,omitempty"`
	RawInput      json.RawMessage         `json:"rawInput,omitempty"`
	RawOutput     json.RawMessage         `json:"rawOutput,omitempty"`
	Locations     []struct{ Path string } `json:"locations,omitempty"`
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
