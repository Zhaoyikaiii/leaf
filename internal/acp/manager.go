package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"wuwei.local/app/internal/mcptools"
)

// WorkspaceAccess issues a separate bearer capability for each new shell.
// No vault-wide MCP credentials should be mixed into that environment.
type WorkspaceAccess interface {
	IssueWorkspace(root, group, access string) (*WorkspaceGrant, error)
	PromptWorkspace(ctx context.Context, root, group, address string) (string, error)
	RevokeTerminal(address string)
}

type WorkspaceGrant struct {
	URL, Token string
	RemoteURL  func(ctx context.Context, target string) (string, error)
	Activate   func(address string, verify func(context.Context) ([]HerdrTerminal, error)) bool
	Revoke     func()
}

type Options struct {
	Workspace     WorkspaceAccess
	HerdrOnly     bool
	MCPTarget     func() (command, vaultRoot, modelDir string, err error)
	MCPInfo       func() *MCPInfo
	Config        func() Config
	Emit          func(Event)
	OnHerdrChange func()
}

type Manager struct {
	opts             Options
	mu               sync.Mutex
	host             *managerHost
	retired          bool
	lifetime         context.Context
	retire           context.CancelFunc
	sessions         map[string]*cardSession
	permissions      map[string]*pendingPermission
	herdrInterrupts  map[string]<-chan struct{} // terminal address, guarded by mu
	epoch, seq       uint64
	herdrMu          sync.Mutex
	herdrEpoch       uint64
	herdrConn        *herdrRPC
	herdrBin         string
	herdrWatchCancel context.CancelFunc
}

type cardSession struct {
	model, modelOption                                                                              string
	cardID, provider, runtime, terminal, vaultRoot, groupID, mcpCmd, modelDir, sessionID, agentName string
	generation                                                                                      uint64
	ctx                                                                                             context.Context
	cancel                                                                                          context.CancelFunc
	conn                                                                                            *connection
	caps                                                                                            Capabilities
	policy                                                                                          PermissionPolicy
	turn                                                                                            *promptTurn
	firstTurn, ready, spawnedPrompt                                                                 bool
	herdrTurn                                                                                       int
	observer                                                                                        *herdrObserver
	tools                                                                                           map[string]*toolMeta
}

func (s *cardSession) mcpServer() mcpServerStdio {
	args := []string{"mcp", "-root", s.vaultRoot}
	if s.modelDir != "" {
		args = append(args, "-model", s.modelDir)
	}
	return mcpServerStdio{Name: mcptools.Server, Command: s.mcpCmd, Args: args, Env: []struct{}{}}
}

func (s *cardSession) isHerdr() bool { return s.runtime == "herdr" }

type promptTurn struct {
	id         string
	sent, done chan struct{}
	ctx        context.Context
	stop       context.CancelFunc
	cancelling bool
	herdrText  bool
}

type pendingPermission struct {
	session *cardSession
	options []PermissionOption
	ch      chan string
}

type toolIdentity struct {
	tool     string
	conflict bool
}

func (id *toolIdentity) merge(o toolIdentity) {
	if o.conflict || (o.tool != "" && id.tool != "" && o.tool != id.tool) {
		id.conflict = true
	}
	id.tool = cmp.Or(o.tool, id.tool)
}

func (id toolIdentity) wuwei() bool {
	known, _ := mcptools.Classify(id.tool)
	return !id.conflict && known
}

type toolMeta struct {
	name, title, kind, input string
	identity                 toolIdentity
}

func NewManager(opts Options) *Manager {
	lifetime, retire := context.WithCancel(context.Background())
	return &Manager{
		opts: opts, lifetime: lifetime, retire: retire,
		sessions: make(map[string]*cardSession), permissions: make(map[string]*pendingPermission),
	}
}

func (m *Manager) config() Config {
	var cfg Config
	if m.opts.Config != nil {
		cfg = m.opts.Config()
	}
	if !m.opts.HerdrOnly {
		cfg.DefaultProvider = cmp.Or(cfg.DefaultProvider, ProviderGemini)
	} else if !strings.HasPrefix(cfg.DefaultProvider, "herdr:") {
		// CleanConfig may have supplied a direct ACP default.
		cfg.DefaultProvider = ""
	}
	cfg.DefaultPolicy = NormalizePolicy(string(cfg.DefaultPolicy))
	return cfg
}

func (m *Manager) Proxy() ProxyInfo { return resolveProxy(os.Environ(), m.config().Proxy) }

func (m *Manager) Providers() []ProviderInfo {
	cfg, pathEnv := m.config(), enrichedPath(os.Getenv("PATH"))
	out := []ProviderInfo{}
	if !m.opts.HerdrOnly {
		out = append(out, resolveProvider(ProviderGemini, "Gemini CLI", cfg.Providers[ProviderGemini], pathEnv),
			resolveProvider(ProviderCodex, "Codex", cfg.Providers[ProviderCodex], pathEnv))
	}
	if hcBin, ok := findHerdr(pathEnv); ok {
		out = append(out, herdrProviders(hcBin, cfg, pathEnv)...)
	}
	return out
}

func (m *Manager) emit(ev Event) {
	if m.opts.Emit != nil {
		m.opts.Emit(ev)
	}
}

func (s *cardSession) event(kind string) Event {
	ev := Event{CardID: s.cardID, Generation: s.generation, SessionID: s.sessionID, Runtime: s.runtime, Terminal: s.terminal, Type: kind, Provider: s.provider, AgentName: s.agentName, Policy: s.policy}
	if s.turn != nil {
		ev.TurnID = s.turn.id
	}
	return ev
}

func (m *Manager) reserve(req StartRequest, turn *promptTurn) (*cardSession, Config, error) {
	m.mu.Lock()
	retired, epoch := m.retired, m.epoch
	m.mu.Unlock()
	if retired {
		return nil, Config{}, errHerdrRetired
	}
	cardID := strings.TrimSpace(req.CardID)
	if cardID == "" || m.opts.MCPTarget == nil {
		return nil, Config{}, errors.New("缺少卡片标识或未配置 Wuwei MCP")
	}
	exe, root, model, err := m.opts.MCPTarget()
	if err != nil || root == "" {
		return nil, Config{}, cmp.Or(err, errors.New("请先打开一个 Markdown 知识库"))
	}
	cfg := m.config()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.retired {
		return nil, cfg, errHerdrRetired
	}
	if epoch != m.epoch || (req.VaultRoot != "" && req.VaultRoot != root) {
		return nil, cfg, errors.New("当前知识库已切换，请重新提问")
	}
	s, terminal, provider := m.sessions[cardID], strings.TrimSpace(req.Terminal), strings.TrimSpace(req.Provider)
	if provider == "" && s != nil {
		provider = s.provider
	}
	if provider == "" && terminal != "" {
		provider = "herdr:terminal"
	}
	provider = firstNonEmpty(provider, cfg.DefaultProvider)
	isHerdr := terminal != "" || strings.HasPrefix(provider, "herdr:")
	if !isHerdr && m.opts.HerdrOnly {
		return nil, cfg, errors.New("请选择 Herdr 智能体")
	}
	if !isHerdr && provider != ProviderGemini && provider != ProviderCodex {
		return nil, cfg, fmt.Errorf("不支持的 ACP Agent %s", provider)
	}
	if s != nil {
		if s.turn != nil || !s.ready {
			return nil, cfg, errors.New("当前卡片正在启动或生成回复，请等待完成或先停止")
		}
		if turn != nil && turn.herdrText && s.terminal != "" {
			return nil, cfg, errors.New("请新建 Herdr 文本会话")
		}
		if turn == nil || root != s.vaultRoot || req.GroupID != s.groupID || provider != s.provider || model != s.modelDir || (terminal != "" && terminal != s.terminal) {
			m.detachLocked(s)
			s = nil
		}
	}
	if s == nil {
		ctx, cancel := context.WithCancel(context.Background())
		m.seq++
		rt := "acp"
		if isHerdr {
			rt = "herdr"
		}
		s = &cardSession{cardID: cardID, provider: provider, runtime: rt, terminal: terminal, vaultRoot: root, groupID: req.GroupID, mcpCmd: exe, modelDir: model, generation: m.seq, ctx: ctx, cancel: cancel, policy: cfg.DefaultPolicy, firstTurn: true}
		m.sessions[cardID] = s
	}
	if req.Policy != "" {
		s.policy = NormalizePolicy(req.Policy)
	}
	s.turn, s.tools = turn, make(map[string]*toolMeta)
	if turn != nil {
		turn.ctx, turn.stop = context.WithCancel(s.ctx)
		if turn.id == "" {
			m.seq++
			turn.id = fmt.Sprint(m.seq)
		}
	}
	return s, cfg, nil
}

func (m *Manager) Start(ctx context.Context, req StartRequest) (SessionInfo, error) {
	s, cfg, err := m.reserve(req, nil)
	if err != nil {
		return SessionInfo{}, err
	}
	var info SessionInfo
	if s.isHerdr() {
		info, err = m.connectHerdr(ctx, s, cfg, nil)
	} else {
		info, err = m.connect(ctx, s, cfg)
	}
	if err != nil {
		m.failStartup(s, err)
	}
	return info, err
}

func (m *Manager) Prompt(_ context.Context, req PromptRequest) error {
	req.Provider = strings.TrimSpace(req.Provider)
	if req.HerdrText && (req.GroupID != "" || req.Terminal != "" || !strings.HasPrefix(req.Provider, "herdr:")) {
		return errors.New("请选择 Herdr 智能体")
	}
	if req.Text = strings.TrimSpace(req.Text); req.Text == "" {
		return errors.New("请输入要发送的内容")
	}
	t := &promptTurn{id: req.TurnID, sent: make(chan struct{}), done: make(chan struct{}), herdrText: req.HerdrText}
	s, cfg, err := m.reserve(StartRequest{CardID: req.CardID, GroupID: req.GroupID, VaultRoot: req.VaultRoot, Provider: req.Provider, Policy: req.Policy, Terminal: req.Terminal}, t)
	if err != nil {
		return err
	}
	go func() {
		if s.isHerdr() {
			if req.HerdrText {
				m.runHerdrText(s, t, cfg, req)
				return
			}
			if !s.ready {
				if _, err := m.connectHerdr(s.ctx, s, cfg, &req); err != nil {
					m.failStartup(s, err)
					return
				}
			}
			m.runHerdrTurn(s, t, req)
			return
		}
		if s.conn == nil {
			if _, err := m.connect(s.ctx, s, cfg); err != nil {
				m.failStartup(s, err)
				return
			}
		}
		m.runTurn(s, t, req)
	}()
	return nil
}

func (m *Manager) beginConnect(s *cardSession) error {
	m.mu.Lock()
	if m.sessions[s.cardID] != s {
		m.mu.Unlock()
		return context.Canceled
	}
	ev := s.event("status")
	ev.Status = "connecting"
	m.mu.Unlock()
	m.emit(ev)
	return s.ctx.Err()
}

func (m *Manager) connect(ctx context.Context, s *cardSession, cfg Config) (SessionInfo, error) {
	if err := m.beginConnect(s); err != nil {
		return SessionInfo{}, err
	}
	pathEnv := enrichedPath(os.Getenv("PATH"))
	p := resolveProvider(s.provider, s.provider, cfg.Providers[s.provider], pathEnv)
	if !p.Available {
		return SessionInfo{}, fmt.Errorf("%s 不可用（%s），可安装 %s", p.Name, p.Detail, p.InstallHint)
	}
	env := applyProxy(withPath(os.Environ(), pathEnv), resolveProxy(os.Environ(), cfg.Proxy))
	if s.provider == ProviderCodex {
		var err error
		env, err = codexEnvironment(env, cfg.Providers[ProviderCodex], pathEnv)
		if err != nil {
			return SessionInfo{}, err
		}
	}
	conn, err := startConnection(s.ctx, p.Command, p.Args, s.vaultRoot, env,
		func(method string, params json.RawMessage) { m.handleNotification(s, method, params) },
		func() requestHandler {
			m.mu.Lock()
			t := s.turn
			m.mu.Unlock()
			return func(c context.Context, method string, params json.RawMessage) (any, *rpcError) {
				return m.handleRequest(c, s, t, method, params)
			}
		})
	if err != nil {
		return SessionInfo{}, err
	}
	timeout := 45 * time.Second
	if p.ResolvedViaNPX {
		timeout = 180 * time.Second
	}
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var init initializeResult
	if err := conn.call(initCtx, "initialize", initializeParams{ProtocolVersion: 1, ClientInfo: clientInfo{Name: "wuwei", Title: "Wuwei", Version: "0.1.0"}}, &init); err != nil {
		return SessionInfo{}, fmt.Errorf("ACP initialize 失败 (%s) %w %s", filepath.Base(p.Command), err, conn.stderrTail())
	}
	if init.ProtocolVersion != 1 {
		return SessionInfo{}, fmt.Errorf("不支持 ACP 协议版本 %d，Wuwei 需要 v1", init.ProtocolVersion)
	}
	agentName := s.provider
	if init.AgentInfo != nil {
		agentName = firstNonEmpty(init.AgentInfo.Title, init.AgentInfo.Name, s.provider)
	}
	pc := init.AgentCapabilities.Prompt
	caps := Capabilities{LoadSession: init.AgentCapabilities.LoadSession, Image: pc.Image, Audio: pc.Audio, EmbeddedContext: pc.EmbeddedContext}
	for _, a := range init.AuthMethods {
		if n := firstNonEmpty(a.Name, a.ID); n != "" {
			caps.AuthMethods = append(caps.AuthMethods, n)
		}
	}
	var res struct {
		SessionID string `json:"sessionId"`
		modelOptions
	}
	if err := conn.call(initCtx, "session/new", newSessionParams{Cwd: s.vaultRoot, MCPServers: []mcpServerStdio{s.mcpServer()}}, &res); err != nil {
		if rpc, ok := errors.AsType[*rpcError](err); ok && rpc.Code == -32000 {
			hint := ""
			if len(caps.AuthMethods) > 0 {
				hint = "（" + strings.Join(caps.AuthMethods, "、") + "）"
			}
			return SessionInfo{}, fmt.Errorf("请先在终端登录 %s%s，然后重试。%w", agentName, hint, err)
		}
		return SessionInfo{}, fmt.Errorf("ACP session/new 失败 %w %s", err, conn.stderrTail())
	}
	if res.SessionID == "" {
		return SessionInfo{}, errors.New("ACP session/new 未返回 sessionId")
	}
	option := res.catalog(&caps)
	m.mu.Lock()
	if m.sessions[s.cardID] != s || initCtx.Err() != nil {
		m.mu.Unlock()
		return SessionInfo{}, context.Canceled
	}
	s.modelOption, s.model = option, caps.DefaultModel
	s.sessionID, s.agentName, s.caps, s.conn, s.ready = res.SessionID, agentName, caps, conn, true
	info := SessionInfo{CardID: s.cardID, Generation: s.generation, SessionID: s.sessionID, Runtime: s.runtime, AgentName: agentName, Policy: s.policy, Provider: s.provider, VaultRoot: s.vaultRoot, MCPCommand: s.mcpCmd, Capabilities: caps}
	ready := s.event("status")
	ready.Status, ready.Capabilities = "ready", &caps
	m.mu.Unlock()
	m.emit(ready)
	go func() {
		<-conn.done
		m.mu.Lock()
		if m.sessions[s.cardID] != s {
			m.mu.Unlock()
			return
		}
		ev := s.event("status")
		ev.Status = "disconnected"
		m.detachLocked(s)
		m.mu.Unlock()
		ev.Error = conn.closedError(conn.exitError()).Error()
		m.emit(ev)
	}()
	return info, nil
}

func (m *Manager) failStartup(s *cardSession, err error) {
	m.mu.Lock()
	if m.sessions[s.cardID] != s {
		m.mu.Unlock()
		return
	}
	ev := s.event("error")
	ev.Error = err.Error()
	m.detachLocked(s)
	m.mu.Unlock()
	m.emit(ev)
}

func (m *Manager) runTurn(s *cardSession, t *promptTurn, req PromptRequest) {
	m.mu.Lock()
	if s.turn != t {
		m.mu.Unlock()
		return
	}
	early, first := t.cancelling, s.firstTurn
	ev := s.event("status")
	ev.Status, ev.Capabilities = "running", &s.caps
	m.mu.Unlock()

	var res struct {
		StopReason string `json:"stopReason"`
	}
	var err error
	if !early {
		ev.Model, err = s.selectModel(t.ctx, req.Model)
		m.mu.Lock()
		if s.turn != t {
			m.mu.Unlock()
			return
		}
		// A failed RPC may have applied the change before timing out.
		// Forget the old selection so the next turn reasserts its model.
		s.model = ev.Model
		early = t.cancelling
		m.mu.Unlock()
	}
	if !early && err == nil {
		m.emit(ev)
		text := buildPromptText(req.Text, s.vaultRoot, "", first, req.SendContext, req.ActiveNote, req.OpenNotes)
		err = s.conn.callSent(s.ctx, "session/prompt", promptParams{SessionID: s.sessionID, Prompt: []contentBlock{{Type: "text", Text: text}}}, &res, t.sent)
	}
	m.mu.Lock()
	if s.turn != t {
		m.mu.Unlock()
		return
	}
	done := s.event("turn_done")
	done.Model = ev.Model
	done.StopReason = firstNonEmpty(res.StopReason, "end_turn")
	if t.cancelling {
		done.StopReason = "cancelled"
	} else if err != nil {
		done.Type, done.Error = "error", err.Error()
	} else {
		s.firstTurn = false
	}
	m.endTurnLocked(s)
	m.mu.Unlock()
	m.emit(done)
}

func (m *Manager) endTurnLocked(s *cardSession) {
	m.resolvePendingLocked(s, false)
	if s.turn != nil {
		if s.turn.stop != nil {
			s.turn.stop()
		}
		close(s.turn.done)
		s.turn = nil
	}
}

func (m *Manager) detachLocked(s *cardSession) {
	delete(m.sessions, s.cardID)
	m.endTurnLocked(s)
	s.cancel()
}

func (m *Manager) Cancel(cardID, turnID string) error {
	m.mu.Lock()
	s := m.sessions[cardID]
	if s == nil || s.turn == nil || s.turn.id != turnID {
		m.mu.Unlock()
		return nil
	}
	if !s.ready {
		ev := m.closeLocked(s)
		m.mu.Unlock()
		m.emit(ev)
		return nil
	}
	t := s.turn
	if t.cancelling {
		m.mu.Unlock()
		return nil
	}
	t.cancelling = true
	if t.stop != nil {
		t.stop()
	}
	m.resolvePendingLocked(s, false)
	ev := s.event("status")
	ev.Status = "cancelling"
	isHerdr := s.isHerdr()
	if isHerdr {
		m.interruptHerdrLocked(s.terminal)
	}
	m.mu.Unlock()
	m.emit(ev)
	if isHerdr {
		return nil
	}
	go func() {
		select {
		case <-t.done:
		case <-t.sent:
			_ = s.conn.notifyUntil(t.done, "session/cancel", cancelParams{SessionID: s.sessionID})
		}
	}()
	time.AfterFunc(5*time.Second, func() {
		m.mu.Lock()
		if s.turn != t {
			m.mu.Unlock()
			return
		}
		ev := m.closeLocked(s)
		m.mu.Unlock()
		m.emit(ev)
	})
	return nil
}

func (m *Manager) closeLocked(s *cardSession) Event {
	ev := s.event("turn_done")
	ev.StopReason, ev.SessionID = "cancelled", ""
	m.detachLocked(s)
	return ev
}

func (m *Manager) Close(cardID string) error {
	m.mu.Lock()
	var ev Event
	if s := m.sessions[cardID]; s != nil {
		ev = m.closeLocked(s)
	}
	m.mu.Unlock()
	if ev.TurnID != "" {
		m.emit(ev)
	}
	return nil
}

func (m *Manager) CloseAll() {
	m.mu.Lock()
	m.epoch++
	host := m.host
	m.host = nil
	var events []Event
	for _, s := range m.sessions {
		if ev := m.closeLocked(s); ev.TurnID != "" {
			events = append(events, ev)
		}
	}
	m.mu.Unlock()
	host.close()
	m.closeHerdrClient()
	for _, ev := range events {
		m.emit(ev)
	}
}

// Herdr connection checks may hold herdrMu here. Release mu before closing
// the shared client in CloseAll to keep that lock order.
func (m *Manager) isRetired() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.retired
}

// Retire permanently disables new sessions and Herdr connections.
func (m *Manager) Retire() {
	m.mu.Lock()
	m.retired = true
	if m.retire != nil {
		m.retire()
	}
	m.mu.Unlock()
	m.CloseAll()
}

func (m *Manager) handleNotification(s *cardSession, method string, params json.RawMessage) {
	var outer struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	var u sessionUpdateEnvelope
	if method != "session/update" || json.Unmarshal(params, &outer) != nil || json.Unmarshal(outer.Update, &u) != nil {
		return
	}
	m.mu.Lock()
	if m.sessions[s.cardID] != s || s.sessionID == "" || outer.SessionID != s.sessionID || s.turn == nil {
		m.mu.Unlock()
		return
	}
	ev := s.event("")
	switch u.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk":
		if !s.turn.cancelling {
			if ev.Text = extractContentText(u.Content); ev.Text != "" {
				ev.Type = "message_chunk"
				if u.SessionUpdate == "agent_thought_chunk" {
					ev.Type = "thought_chunk"
				}
			}
		}
	case "tool_call", "tool_call_update":
		ev.Type, ev.Tool = "tool_call", s.recordToolUpdate(u)
	}
	m.mu.Unlock()
	if ev.Type != "" {
		m.emit(ev)
	}
}

func (s *cardSession) recordToolUpdate(u sessionUpdateEnvelope) *ToolEvent {
	id := firstNonEmpty(u.ToolCallID, "tool")
	meta := s.tools[id]
	if meta == nil {
		meta = &toolMeta{}
		s.tools[id] = meta
	}
	meta.name, meta.title, meta.kind = cmp.Or(u.Name, meta.name), cmp.Or(u.Title, meta.title), cmp.Or(u.Kind, meta.kind)
	meta.input = cmp.Or(compactJSON(u.RawInput, 1200), meta.input)
	meta.identity.merge(identifyTool(u.Name, u.RawInput, u.Meta))
	var locs []string
	for _, l := range u.Locations {
		if l.Path != "" {
			locs = append(locs, l.Path)
		}
	}
	return &ToolEvent{ID: id, Name: meta.name, Title: firstNonEmpty(meta.title, meta.name, id), Kind: meta.kind,
		Status: firstNonEmpty(u.Status, "in_progress"), IsWuweiMCP: meta.identity.wuwei(), Input: meta.input,
		Output: firstNonEmpty(compactJSON(u.RawOutput, 1600), extractContentText(u.Content)), Locations: locs}
}

func identifyTool(name string, raw json.RawMessage, meta toolMetadata) toolIdentity {
	var id toolIdentity
	add := func(server, tool string) {
		id.merge(toolIdentity{tool: tool, conflict: server != mcptools.Server || tool == ""})
	}
	if mcp := meta.Gemini.MCP; mcp != nil {
		add(mcp.Server, mcp.Tool)
	}
	if len(raw) > 0 && string(raw) != "null" {
		var w struct {
			ServerName string `json:"serverName"`
			ToolName   string `json:"toolName"`
			Server     string `json:"server"`
			Tool       string `json:"tool"`
		}
		if json.Unmarshal(raw, &w) != nil {
			id.conflict = true
		} else {
			// Codex ACP omits name and marks MCP calls in _meta. The
			// server/tool pair alone can also be ordinary tool arguments.
			if meta.IsMCPToolCall && (w.Server != "" || w.Tool != "") {
				add(w.Server, w.Tool)
			}
			if w.ServerName != "" || w.ToolName != "" {
				if name == "call_mcp_tool" || strings.HasPrefix(name, "mcp__") || id.tool != "" {
					add(w.ServerName, w.ToolName)
				} else {
					id.conflict = true
				}
			}
		}
	}
	switch {
	case strings.HasPrefix(name, "mcp__wuwei__"):
		add(mcptools.Server, strings.TrimPrefix(name, "mcp__wuwei__"))
	case strings.HasPrefix(name, "wuwei:"):
		add(mcptools.Server, strings.TrimPrefix(name, "wuwei:"))
	case name == "", name == "call_mcp_tool":
	case name != id.tool:
		id.conflict = true
	}
	return id
}

func pickAllowOption(opts []PermissionOption) string {
	for _, o := range opts {
		if o.Kind == "allow_once" {
			return o.OptionID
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

func (m *Manager) handleRequest(ctx context.Context, sess *cardSession, turn *promptTurn, method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "session/request_permission":
		var req requestPermissionParams
		if json.Unmarshal(params, &req) != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid permission params"}
		}
		return m.resolvePermission(ctx, sess, turn, req), nil
	case "fs/read_text_file", "fs/write_text_file", "terminal/create", "terminal/output", "terminal/wait_for_exit", "terminal/kill", "terminal/release":
		return nil, &rpcError{Code: -32601, Message: "Wuwei disables direct fs/terminal client capabilities; please use the injected wuwei MCP tools (" + mcptools.Summary() + ")."}
	default:
		return nil, &rpcError{Code: -32601, Message: "method not supported: " + method}
	}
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
	wuwei := meta.identity.wuwei()
	_, readOnly := mcptools.Classify(meta.identity.tool)
	if choice := pickAllowOption(req.Options); choice != "" && (s.policy == PolicyYOLO || (wuwei && (s.policy == PolicyMCPAuto || s.policy == PolicyMCPRead && readOnly))) {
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
		Title: firstNonEmpty(call.Title, meta.title, name, call.ToolCallID, "工具调用"), Kind: firstNonEmpty(call.Kind, meta.kind),
		IsWuweiMCP: wuwei, Input: firstNonEmpty(compactJSON(call.RawInput, 1200), meta.input), Options: req.Options}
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

func (m *Manager) resolvePendingLocked(s *cardSession, allow bool) {
	for id, p := range m.permissions {
		if p.session == s {
			choice := ""
			if allow {
				if choice = pickAllowOption(p.options); choice == "" {
					continue
				}
			}
			delete(m.permissions, id)
			p.ch <- choice
		}
	}
}

func (m *Manager) SetPolicy(cardID, raw string) error {
	m.mu.Lock()
	if s := m.sessions[cardID]; s != nil {
		if s.policy = NormalizePolicy(raw); s.policy == PolicyYOLO {
			m.resolvePendingLocked(s, true)
		}
	}
	m.mu.Unlock()
	return nil
}
