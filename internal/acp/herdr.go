package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	herdrPollInterval = 250 * time.Millisecond
	herdrAgentSpecs   = []struct{ id, name, bin, hint string }{
		{"herdr:codex", "Herdr · Codex", "codex", "npm i -g @openai/codex"},
		{"herdr:claude", "Herdr · Claude", "claude", "npm i -g @anthropic-ai/claude-code"},
		{"herdr:gemini", "Herdr · Gemini", "gemini", "npm i -g @google/gemini-cli"},
		{"herdr:agy", "Herdr · Antigravity", "agy", "安装 Antigravity CLI (agy)"},
	}
)

func findHerdr(pathEnv string) (string, bool) {
	if v := strings.TrimSpace(os.Getenv("LEAF_HERDR_BIN")); v != "" {
		return lookPathIn(v, pathEnv)
	}
	if bin, ok := lookPathIn("hc", pathEnv); ok {
		return bin, true
	}
	return lookPathIn("herdr-core", pathEnv)
}

func findHerdrApp(pathEnv string) (string, bool) {
	if v := strings.TrimSpace(os.Getenv("LEAF_HERDR_APP_BIN")); v != "" {
		return lookPathIn(v, pathEnv)
	}
	return lookPathIn("herdr-app", pathEnv)
}

func herdrProviders(hcBin string, cfg Config, pathEnv string) []ProviderInfo {
	out := make([]ProviderInfo, 0, len(herdrAgentSpecs))
	for _, sp := range herdrAgentSpecs {
		custom := cfg.Providers[sp.id]
		p := ProviderInfo{ID: sp.id, Name: sp.name, Runtime: "herdr", InstallHint: sp.hint, CustomCommand: strings.TrimSpace(custom.Command), CustomArgs: slices.Clone(custom.Args), Args: []string{}}
		target := firstNonEmpty(p.CustomCommand, sp.bin)
		if bin, ok := lookPathIn(target, pathEnv); ok {
			p.Available, p.Command, p.Detail = true, bin, fmt.Sprintf("通过 %s 持久终端运行 %s", filepath.Base(hcBin), filepath.Base(bin))
		} else {
			p.Command, p.Detail = target, "未检测到 "+target
		}
		if len(custom.Args) > 0 {
			p.Args = slices.Clone(custom.Args)
		}
		out = append(out, p)
	}
	return out
}

func cleanEvalPath(p string) string {
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	return filepath.Clean(p)
}

func parseHerdrStatusField(raw json.RawMessage) (state, msg string) {
	if t := strings.TrimSpace(string(raw)); t == "" || t == "null" {
		return "", ""
	}
	if json.Unmarshal(raw, &state) == nil {
		return strings.TrimSpace(state), ""
	}
	var obj struct{ State, Msg, Title string }
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.State), firstNonEmpty(obj.Msg, obj.Title)
	}
	return "", ""
}

func (m *Manager) runHC(ctx context.Context, timeout time.Duration, args ...string) ([]byte, error) {
	pathEnv := enrichedPath(os.Getenv("PATH"))
	hcBin, ok := findHerdr(pathEnv)
	if !ok {
		return nil, errors.New("未检测到 Herdr (hc)")
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, hcBin, args...)
	cmd.Env = applyProxy(withPath(os.Environ(), pathEnv), resolveProxy(os.Environ(), m.config().Proxy))
	out, err := cmd.Output()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok && len(ee.Stderr) > 0 {
		return nil, fmt.Errorf("hc %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
	}
	return out, err
}

type herdrTermSnap struct {
	Address, Agent, Title, Cwd, Where, State string
	Turn, Cols, Rows                         int
	ExitCode                                 *int            `json:"exit_code"`
	Status                                   json.RawMessage `json:"status"`
}

func (m *Manager) Herdr(vaultRoot string) HerdrStatus {
	pathEnv := enrichedPath(os.Getenv("PATH"))
	_, hcOK := findHerdr(pathEnv)
	_, appOK := findHerdrApp(pathEnv)
	if !hcOK {
		return HerdrStatus{AppAvailable: appOK, Summary: "未检测到 Herdr (hc)"}
	}
	st, normVault := HerdrStatus{Available: true, AppAvailable: appOK}, cleanEvalPath(vaultRoot)
	if raw, err := m.runHC(context.Background(), 3*time.Second, "ls", "--json"); err == nil {
		var ls struct {
			Terminals []herdrTermSnap `json:"terminals"`
		}
		if json.Unmarshal(raw, &ls) == nil {
			for _, t := range ls.Terminals {
				if t.Address == "" || (t.State != "" && t.State != "live") {
					continue
				}
				sName, _ := parseHerdrStatusField(t.Status)
				nc := cleanEvalPath(t.Cwd)
				inVault := normVault != "" && nc != "" && (nc == normVault || strings.HasPrefix(nc, normVault+string(os.PathSeparator)))
				st.Terminals = append(st.Terminals, HerdrTerminal{Address: t.Address, Agent: t.Agent, Title: t.Title, Cwd: t.Cwd, Where: t.Where, Status: sName, Turn: t.Turn, Cols: t.Cols, Rows: t.Rows, InVault: inVault})
			}
		}
	}
	if raw, err := m.runHC(context.Background(), 2*time.Second, "server", "status", "--json"); err == nil {
		var srv struct {
			Core struct{ Name string } `json:"core"`
		}
		if json.Unmarshal(raw, &srv) == nil {
			st.CoreName = srv.Core.Name
		} else {
			st.Summary = strings.TrimSpace(string(raw))
		}
	}
	if st.Summary == "" {
		st.Summary = fmt.Sprintf("%s · %d 个活跃终端", firstNonEmpty(st.CoreName, "Herdr"), len(st.Terminals))
	}
	return st
}

func (m *Manager) FocusHerdr(terminal, mode string) error {
	if terminal = strings.TrimSpace(terminal); terminal == "" {
		return errors.New("缺少 Herdr 终端地址")
	}
	pathEnv := enrichedPath(os.Getenv("PATH"))
	appBin, ok := findHerdrApp(pathEnv)
	if !ok {
		return errors.New("未检测到 herdr-app")
	}
	action := "agent.focus"
	if mode == "peek" {
		action = "terminal.peek"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	env := withPath(os.Environ(), pathEnv)
	cmd := exec.CommandContext(ctx, appBin, "do", action, "--terminal", terminal)
	cmd.Env = env
	if err := cmd.Run(); err != nil {
		if mode != "peek" {
			fb := exec.CommandContext(ctx, appBin)
			fb.Env = env
			if fb.Run() == nil {
				return nil
			}
		}
		return err
	}
	return nil
}

func (m *Manager) SendHerdrKeys(terminal string, keys []string) error {
	terminal = strings.TrimSpace(terminal)
	var norm []string
	for _, k := range keys {
		if k = strings.ToLower(strings.TrimSpace(k)); k == "escape" {
			k = "esc"
		}
		if k != "" {
			norm = append(norm, k)
		}
	}
	if terminal == "" || len(norm) == 0 {
		return errors.New("缺少终端地址或按键序列")
	}
	_, err := m.runHC(context.Background(), 5*time.Second, append([]string{"keys", terminal}, norm...)...)
	return err
}

func (m *Manager) interruptHerdr(terminal string) {
	if terminal != "" {
		_, _ = m.runHC(context.Background(), 3*time.Second, "interrupt", terminal)
	}
}

func (m *Manager) getHerdrTerm(ctx context.Context, term string) (snap herdrTermSnap, err error) {
	raw, err := m.runHC(ctx, 3*time.Second, "get", "--json", term)
	if err == nil {
		err = json.Unmarshal(raw, &snap)
	}
	if snap.Address == "" {
		snap.Address = term
	}
	return snap, err
}

func (s *cardSession) herdrMCPHint() string {
	config, _ := json.Marshal(s.mcpServer())
	return "Leaf MCP stdio server configuration " + string(config)
}

func (m *Manager) connectHerdr(ctx context.Context, s *cardSession, cfg Config, firstReq *PromptRequest) (SessionInfo, error) {
	if err := m.beginConnect(s); err != nil {
		return SessionInfo{}, err
	}
	pathEnv := enrichedPath(os.Getenv("PATH"))
	hcBin, ok := findHerdr(pathEnv)
	if !ok {
		return SessionInfo{}, errors.New("未检测到 Herdr (hc)")
	}
	terminal := s.terminal
	var agentName string
	var startTurn int
	spawnedPrompt := false
	if s.terminal != "" {
		snap, err := m.getHerdrTerm(ctx, s.terminal)
		if err != nil || snap.State == "finished" {
			return SessionInfo{}, fmt.Errorf("无法连接 Herdr 终端 %s: %v", s.terminal, err)
		}
		agentName, startTurn = firstNonEmpty(snap.Title, snap.Agent, "Herdr · "+s.terminal), snap.Turn
	} else {
		var p ProviderInfo
		for _, cand := range herdrProviders(hcBin, cfg, pathEnv) {
			if cand.ID == s.provider {
				p = cand
			}
		}
		if p.ID == "" {
			if bin, ok := lookPathIn(strings.TrimPrefix(s.provider, "herdr:"), pathEnv); ok {
				p = ProviderInfo{ID: s.provider, Name: "Herdr · " + filepath.Base(bin), Available: true, Command: bin}
			}
		}
		if !p.Available {
			return SessionInfo{}, fmt.Errorf("%s 不可用（%s）", firstNonEmpty(p.Name, s.provider), firstNonEmpty(p.Detail, "未检测到命令"))
		}
		runArgs := append([]string{"run", "--json", "--bg", "--keep", "--cwd", s.vaultRoot, "--label", "leaf_vault=" + s.vaultRoot, "--label", "leaf_card=" + s.cardID, p.Command}, p.Args...)
		if firstReq != nil {
			runArgs = append(runArgs, buildPromptText(firstReq.Text, s.vaultRoot, s.herdrMCPHint(), true, firstReq.SendContext, firstReq.ActiveNote, firstReq.OpenNotes))
			spawnedPrompt = true
		}
		raw, err := m.runHC(ctx, 15*time.Second, runArgs...)
		var snap herdrTermSnap
		if err != nil || json.Unmarshal(raw, &snap) != nil || snap.Address == "" {
			return SessionInfo{}, fmt.Errorf("启动 Herdr 终端失败: %v", err)
		}
		terminal, startTurn, agentName = snap.Address, snap.Turn, p.Name
	}
	m.mu.Lock()
	if m.sessions[s.cardID] != s || ctx.Err() != nil {
		m.mu.Unlock()
		return SessionInfo{}, context.Canceled
	}
	s.terminal = terminal
	s.sessionID, s.agentName, s.herdrTurn, s.spawnedPrompt, s.ready = "herdr:"+terminal, agentName, startTurn, spawnedPrompt, true
	info := SessionInfo{CardID: s.cardID, Generation: s.generation, SessionID: s.sessionID, Provider: s.provider, Runtime: "herdr", Terminal: s.terminal, AgentName: s.agentName, Policy: s.policy, VaultRoot: s.vaultRoot, MCPCommand: s.mcpCmd, Capabilities: s.caps}
	ready := s.event("status")
	ready.Status, ready.Capabilities = "ready", &s.caps
	m.mu.Unlock()
	m.emit(ready)
	return info, nil
}

func (m *Manager) emitTurnEvent(s *cardSession, t *promptTurn, kind, status, text string) {
	m.mu.Lock()
	ok := m.sessions[s.cardID] == s && s.turn == t && !t.cancelling
	ev := s.event(kind)
	ev.Status, ev.Text = status, text
	m.mu.Unlock()
	if ok {
		m.emit(ev)
	}
}

func (m *Manager) runHerdrTurn(s *cardSession, t *promptTurn, req PromptRequest) {
	m.mu.Lock()
	if s.turn != t {
		m.mu.Unlock()
		return
	}
	early, term, spawned, first, startTurn := t.cancelling, s.terminal, s.spawnedPrompt, s.firstTurn, s.herdrTurn
	s.spawnedPrompt = false
	ev := s.event("status")
	ev.Status, ev.Capabilities = "running", &s.caps
	m.mu.Unlock()
	if early {
		m.finishHerdrTurn(s, t, "cancelled", "", startTurn)
		return
	}
	m.emit(ev)
	if !spawned {
		if snap, err := m.getHerdrTerm(s.ctx, term); err == nil {
			startTurn = snap.Turn
		}
		prompt := buildPromptText(req.Text, s.vaultRoot, s.herdrMCPHint(), first, req.SendContext, req.ActiveNote, req.OpenNotes)
		if _, err := m.runHC(s.ctx, 10*time.Second, "send", term, prompt); err != nil {
			m.finishHerdrTurn(s, t, "", err.Error(), startTurn)
			return
		}
	}
	close(t.sent)
	sawWorking, wasBlocked := false, false
	ticker := time.NewTicker(herdrPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.stop:
			m.finishHerdrTurn(s, t, "cancelled", "", startTurn)
			return
		case <-ticker.C:
			snap, err := m.getHerdrTerm(s.ctx, term)
			if err != nil {
				if s.ctx.Err() == nil {
					m.mu.Lock()
					if m.sessions[s.cardID] == s {
						dev := s.event("status")
						dev.Status, dev.Error = "disconnected", err.Error()
						m.detachLocked(s)
						m.mu.Unlock()
						m.emit(dev)
					} else {
						m.mu.Unlock()
					}
				}
				return
			}
			state, msg := parseHerdrStatusField(snap.Status)
			switch state {
			case "working":
				sawWorking = true
				if wasBlocked {
					wasBlocked = false
					m.emitTurnEvent(s, t, "status", "running", "")
				}
			case "blocked":
				sawWorking = true
				if !wasBlocked {
					wasBlocked = true
					m.emitTurnEvent(s, t, "status", "blocked", msg)
				}
			case "error":
				m.finishHerdrTurn(s, t, "", firstNonEmpty(msg, "Herdr 终端执行出错"), snap.Turn)
				return
			case "done":
				m.finishHerdrTurn(s, t, "end_turn", "", snap.Turn)
				return
			case "idle":
				if sawWorking || snap.Turn > startTurn {
					m.finishHerdrTurn(s, t, "end_turn", "", snap.Turn)
					return
				}
			}
			if snap.State == "finished" {
				errMsg := ""
				if snap.ExitCode != nil && *snap.ExitCode != 0 {
					errMsg = fmt.Sprintf("Herdr 终端已退出 (code %d)", *snap.ExitCode)
				}
				m.finishHerdrTurn(s, t, "end_turn", errMsg, snap.Turn)
				return
			}
		}
	}
}

func (m *Manager) finishHerdrTurn(s *cardSession, t *promptTurn, stopReason, errMsg string, turnNum int) {
	m.mu.Lock()
	if s.turn != t {
		m.mu.Unlock()
		return
	}
	s.herdrTurn = turnNum
	ev := s.event("turn_done")
	ev.StopReason = firstNonEmpty(stopReason, "end_turn")
	if t.cancelling {
		ev.StopReason = "cancelled"
	} else if errMsg != "" {
		ev.Type, ev.Error = "error", errMsg
	} else {
		s.firstTurn = false
	}
	m.endTurnLocked(s)
	m.mu.Unlock()
	m.emit(ev)
}
