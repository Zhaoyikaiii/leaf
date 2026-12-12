package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"leaf.local/app/internal/mcptools"
)

// Options configures a Manager instance.
type Options struct {
	// MCPTarget returns the Leaf binary path, current vault root, and optional
	// BGE model directory used to spawn `leaf mcp -root <root>`.
	MCPTarget func() (command, vaultRoot, modelDir string, err error)
	// Config returns the current persisted ACP configuration.
	Config func() Config
	// Emit delivers streaming events to the frontend (may be nil in tests).
	Emit func(Event)
}

// Manager.mu protects session membership, all mutable session fields and
// permission decisions. Never call desktop callbacks or block on I/O under it.
type Manager struct {
	opts        Options
	mu          sync.Mutex
	sessions    map[string]*cardSession
	permissions map[string]*pendingPermission
	epoch, seq  uint64
}

type cardSession struct {
	cardID, provider, vaultRoot, mcpCmd, modelDir string
	generation                                    uint64
	ctx                                           context.Context
	cancel                                        context.CancelFunc
	conn                                          *connection
	sessionID, agentName                          string
	caps                                          Capabilities
	policy                                        PermissionPolicy
	turn                                          *promptTurn
	firstTurn                                     bool
	tools                                         map[string]*toolMeta
}

type promptTurn struct {
	id         string
	sent, done chan struct{}
	cancelling bool
}

func NewManager(opts Options) *Manager {
	return &Manager{opts: opts, sessions: make(map[string]*cardSession), permissions: make(map[string]*pendingPermission)}
}

func (m *Manager) config() Config {
	if m.opts.Config == nil {
		return Config{DefaultProvider: ProviderGemini, DefaultPolicy: PolicyMCPAuto}
	}
	cfg := m.opts.Config()
	if cfg.DefaultProvider == "" {
		cfg.DefaultProvider = ProviderGemini
	}
	cfg.DefaultPolicy = NormalizePolicy(string(cfg.DefaultPolicy))
	return cfg
}

func (m *Manager) emit(ev Event) {
	if m.opts.Emit != nil {
		m.opts.Emit(ev)
	}
}

// event snapshots all routing fields while the manager lock is held.
func (s *cardSession) event(kind string) Event {
	ev := Event{CardID: s.cardID, Generation: s.generation, SessionID: s.sessionID,
		Type: kind, Provider: s.provider, AgentName: s.agentName, Policy: s.policy}
	if s.turn != nil {
		ev.TurnID = s.turn.id
	}
	return ev
}

// Reserve a card before launching anything. A vault switch invalidates even
// requests that are still waiting for a preferences snapshot.
func (m *Manager) reserve(req StartRequest, turn *promptTurn) (*cardSession, Config, error) {
	cardID := strings.TrimSpace(req.CardID)
	if cardID == "" {
		return nil, Config{}, errors.New("缺少卡片标识 card_id")
	}
	if m.opts.MCPTarget == nil {
		return nil, Config{}, errors.New("未配置 Leaf MCP 启动目标")
	}
	m.mu.Lock()
	epoch := m.epoch
	m.mu.Unlock()
	exe, root, model, err := m.opts.MCPTarget()
	if err != nil {
		return nil, Config{}, err
	}
	if root == "" {
		return nil, Config{}, errors.New("请先打开一个 Markdown 知识库")
	}
	cfg := m.config()
	m.mu.Lock()
	defer m.mu.Unlock()
	if epoch != m.epoch || (req.VaultRoot != "" && req.VaultRoot != root) {
		return nil, cfg, errors.New("当前知识库已切换，请重新提问")
	}
	s := m.sessions[cardID]
	provider := strings.TrimSpace(req.Provider)
	if provider == "" && s != nil {
		provider = s.provider
	}
	provider = firstNonEmpty(provider, cfg.DefaultProvider)
	if provider != ProviderGemini && provider != ProviderCodex {
		return nil, cfg, fmt.Errorf("不支持的 ACP Agent %s", provider)
	}
	if s != nil {
		if s.turn != nil || s.conn == nil {
			return nil, cfg, errors.New("当前卡片正在启动或生成回复，请等待完成或先停止")
		}
		if turn == nil || root != s.vaultRoot || provider != s.provider || model != s.modelDir {
			m.detachLocked(s)
			s = nil
		}
	}
	if s == nil {
		ctx, cancel := context.WithCancel(context.Background())
		m.seq++
		s = &cardSession{cardID: cardID, provider: provider, vaultRoot: root, mcpCmd: exe, modelDir: model,
			generation: m.seq, ctx: ctx, cancel: cancel, policy: cfg.DefaultPolicy, firstTurn: true}
		m.sessions[cardID] = s
	}
	if req.Policy != "" {
		s.policy = NormalizePolicy(req.Policy)
	}
	s.turn = turn
	s.tools = make(map[string]*toolMeta)
	if turn != nil && turn.id == "" {
		m.seq++
		turn.id = fmt.Sprint(m.seq)
	}
	return s, cfg, nil
}

// Start opens a card without sending a prompt.
func (m *Manager) Start(ctx context.Context, req StartRequest) (SessionInfo, error) {
	s, cfg, err := m.reserve(req, nil)
	if err != nil {
		return SessionInfo{}, err
	}
	info, err := m.connect(ctx, s, cfg)
	if err != nil {
		m.failStartup(s, err)
	}
	return info, err
}

// Prompt accepts one turn at a time and returns before starting the process.
func (m *Manager) Prompt(_ context.Context, req PromptRequest) error {
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		return errors.New("请输入要发送的内容")
	}
	t := &promptTurn{id: req.TurnID, sent: make(chan struct{}), done: make(chan struct{})}
	s, cfg, err := m.reserve(StartRequest{CardID: req.CardID, VaultRoot: req.VaultRoot, Provider: req.Provider, Policy: req.Policy}, t)
	if err != nil {
		return err
	}
	go func() {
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

func (m *Manager) connect(ctx context.Context, s *cardSession, cfg Config) (SessionInfo, error) {
	m.mu.Lock()
	if m.sessions[s.cardID] != s {
		m.mu.Unlock()
		return SessionInfo{}, context.Canceled
	}
	ev := s.event("status")
	ev.Status = "connecting"
	m.mu.Unlock()
	m.emit(ev)
	if err := s.ctx.Err(); err != nil {
		return SessionInfo{}, err
	}

	pathEnv := enrichedPath(os.Getenv("PATH"))
	p := resolveProvider(s.provider, s.provider, cfg.Providers[s.provider], pathEnv)
	if !p.Available {
		return SessionInfo{}, fmt.Errorf("%s 不可用（%s），可安装 %s", p.Name, p.Detail, p.InstallHint)
	}
	env := applyProxy(withPath(os.Environ(), pathEnv), resolveProxy(os.Environ(), cfg.Proxy))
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
	if err := conn.call(initCtx, "initialize", initializeParams{
		ProtocolVersion: 1, ClientCapabilities: clientCapabilities{},
		ClientInfo: clientInfo{Name: "leaf", Title: "Leaf", Version: "0.1.0"},
	}, &init); err != nil {
		return SessionInfo{}, fmt.Errorf("ACP initialize 失败 (%s) %w %s", filepath.Base(p.Command), err, conn.stderrTail())
	}
	if init.ProtocolVersion != 1 {
		return SessionInfo{}, fmt.Errorf("不支持 ACP 协议版本 %d，Leaf 需要 v1", init.ProtocolVersion)
	}
	agentName := s.provider
	if init.AgentInfo != nil {
		agentName = firstNonEmpty(init.AgentInfo.Title, init.AgentInfo.Name, s.provider)
	}
	pc := init.AgentCapabilities.Prompt
	caps := Capabilities{LoadSession: init.AgentCapabilities.LoadSession, Image: pc.Image, Audio: pc.Audio, EmbeddedContext: pc.EmbeddedContext}
	for _, a := range init.AuthMethods {
		if name := firstNonEmpty(a.Name, a.ID); name != "" {
			caps.AuthMethods = append(caps.AuthMethods, name)
		}
	}
	args := []string{"mcp", "-root", s.vaultRoot}
	if s.modelDir != "" {
		args = append(args, "-model", s.modelDir)
	}
	var result newSessionResult
	if err := conn.call(initCtx, "session/new", newSessionParams{
		Cwd: s.vaultRoot, MCPServers: []mcpServerStdio{{Name: mcptools.Server, Command: s.mcpCmd, Args: args, Env: []envVar{}}},
	}, &result); err != nil {
		var rpc *rpcError
		if errors.As(err, &rpc) && rpc.Code == -32000 {
			hint := ""
			if len(caps.AuthMethods) > 0 {
				hint = "（" + strings.Join(caps.AuthMethods, "、") + "）"
			}
			return SessionInfo{}, fmt.Errorf("请先在终端登录 %s%s，然后重试。%w", agentName, hint, err)
		}
		return SessionInfo{}, fmt.Errorf("ACP session/new 失败 %w %s", err, conn.stderrTail())
	}
	if result.SessionID == "" {
		return SessionInfo{}, errors.New("ACP session/new 未返回 sessionId")
	}
	m.mu.Lock()
	if m.sessions[s.cardID] != s || initCtx.Err() != nil {
		m.mu.Unlock()
		return SessionInfo{}, context.Canceled
	}
	s.sessionID, s.agentName, s.caps, s.conn = result.SessionID, agentName, caps, conn
	info := SessionInfo{CardID: s.cardID, Generation: s.generation, SessionID: s.sessionID, AgentName: agentName,
		Policy: s.policy, Provider: s.provider, VaultRoot: s.vaultRoot, MCPCommand: s.mcpCmd, Capabilities: caps}
	ready := s.event("status")
	ready.Status = "ready"
	ready.Capabilities = &caps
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
	earlyCancel := t.cancelling
	ev := s.event("status")
	ev.Status = "running"
	ev.Capabilities = &s.caps
	first := s.firstTurn
	m.mu.Unlock()

	var res promptResult
	var err error
	if !earlyCancel {
		m.emit(ev)
		text := buildPromptText(req.Text, s.vaultRoot, first, req.SendContext, req.ActiveNote, req.OpenNotes)
		err = s.conn.callSent(s.ctx, "session/prompt", promptParams{
			SessionID: s.sessionID, Prompt: []contentBlock{{Type: "text", Text: text}},
		}, &res, t.sent)
	}

	m.mu.Lock()
	if s.turn != t {
		m.mu.Unlock()
		return
	}
	done := s.event("turn_done")
	done.StopReason = firstNonEmpty(res.StopReason, "end_turn")
	if t.cancelling {
		done.StopReason = "cancelled"
	} else if err != nil {
		done.Type = "error"
		done.Error = err.Error()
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
		close(s.turn.done)
		s.turn = nil
	}
}

func (m *Manager) detachLocked(s *cardSession) {
	delete(m.sessions, s.cardID)
	m.endTurnLocked(s)
	s.cancel()
}

// The agent can send final updates until it acknowledges session/cancel.
// Keep the turn reserved until that response, or discard the whole connection.
func (m *Manager) Cancel(cardID, turnID string) error {
	m.mu.Lock()
	s := m.sessions[cardID]
	if s == nil || s.turn == nil || s.turn.id != turnID {
		m.mu.Unlock()
		return nil
	}
	if s.conn == nil {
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
	m.resolvePendingLocked(s, false)
	ev := s.event("status")
	ev.Status = "cancelling"
	m.mu.Unlock()
	m.emit(ev)
	go func() {
		select {
		case <-t.done:
			return
		case <-t.sent:
		}
		_ = s.conn.notifyUntil(t.done, "session/cancel", cancelParams{SessionID: s.sessionID})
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
	ev.StopReason = "cancelled"
	ev.SessionID = ""
	m.detachLocked(s)
	return ev
}

func (m *Manager) Close(cardID string) error {
	m.mu.Lock()
	if s := m.sessions[cardID]; s != nil {
		ev := m.closeLocked(s)
		m.mu.Unlock()
		if ev.TurnID != "" {
			m.emit(ev)
		}
		return nil
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) CloseAll() {
	m.mu.Lock()
	m.epoch++
	var events []Event
	for _, s := range m.sessions {
		if ev := m.closeLocked(s); ev.TurnID != "" {
			events = append(events, ev)
		}
	}
	m.mu.Unlock()
	for _, ev := range events {
		m.emit(ev)
	}
}

func (m *Manager) handleNotification(s *cardSession, method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var outer sessionUpdateParams
	var u sessionUpdateEnvelope
	if json.Unmarshal(params, &outer) != nil || json.Unmarshal(outer.Update, &u) != nil {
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
			ev.Text = extractContentText(u.Content)
			if ev.Text != "" {
				ev.Type = "message_chunk"
				if u.SessionUpdate == "agent_thought_chunk" {
					ev.Type = "thought_chunk"
				}
			}
		}
	case "tool_call", "tool_call_update":
		ev.Type = "tool_call"
		ev.Tool = s.recordToolUpdate(u)
	}
	m.mu.Unlock()
	if ev.Type != "" {
		m.emit(ev)
	}
}
