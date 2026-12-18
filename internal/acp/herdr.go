package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"wuwei.local/app/internal/hostclient"
	hostv1 "wuwei.local/app/internal/hostpb/wuwei/host/v1"
)

var (
	ErrWorkflowDispatchUncertain = errors.New("workflow dispatch outcome uncertain")
	errHerdrRetired              = errors.New("herdr manager retired")
	herdrPollInterval            = 250 * time.Millisecond
	herdrAgentSpecs              = []struct{ id, name, bin, hint string }{
		{"herdr:codex", "Herdr · Codex", "codex", "npm i -g @openai/codex"},
		{"herdr:claude", "Herdr · Claude", "claude", "npm i -g @anthropic-ai/claude-code"},
		{"herdr:gemini", "Herdr · Gemini", "gemini", "npm i -g @google/gemini-cli"},
		{"herdr:agy", "Herdr · Antigravity", "agy", "安装 Antigravity CLI (agy)"},
	}
)

func findHerdr(pathEnv string) (string, bool) {
	if v := strings.TrimSpace(os.Getenv("WUWEI_HERDR_BIN")); v != "" {
		return lookPathIn(v, pathEnv)
	}
	if os.Getenv("WUWEI_HOSTD_DISABLE") != "1" {
		if bin, ok := hostclient.FindBinary(pathEnv); ok {
			return bin, true
		}
	}
	if bin, ok := lookPathIn("hc", pathEnv); ok {
		return bin, true
	}
	return lookPathIn("herdr-core", pathEnv)
}

func findHerdrApp(pathEnv string) (string, bool) {
	if v := strings.TrimSpace(os.Getenv("WUWEI_HERDR_APP_BIN")); v != "" {
		return lookPathIn(v, pathEnv)
	}
	return lookPathIn("herdr-app", pathEnv)
}

func herdrProviders(hcBin string, cfg Config, pathEnv string) []ProviderInfo {
	out := make([]ProviderInfo, 0, len(herdrAgentSpecs)+1)
	out = append(out, ProviderInfo{
		ID:        "herdr:shell",
		Name:      "Herdr · 终端 Shell",
		Runtime:   "herdr",
		Available: true,
		Args:      []string{},
		Detail:    fmt.Sprintf("通过 %s 启动交互式 Shell", filepath.Base(hcBin)),
	})
	for _, sp := range herdrAgentSpecs {
		custom := cfg.Providers[sp.id]
		p := ProviderInfo{ID: sp.id, Name: sp.name, Runtime: "herdr", InstallHint: sp.hint, CustomCommand: strings.TrimSpace(custom.Command), CustomArgs: slices.Clone(custom.Args), Args: []string{}}
		target := firstNonEmpty(p.CustomCommand, sp.bin)
		if bin, ok := herdrAgentPath(target, pathEnv); ok {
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
	var obj struct {
		State string `json:"state"`
		Word  string `json:"word"`
		Msg   string `json:"msg"`
		Text  string `json:"text"`
		Title string `json:"title"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return firstNonEmpty(obj.State, obj.Word), firstNonEmpty(obj.Msg, obj.Text, obj.Title)
	}
	return "", ""
}

type herdrForeground struct {
	PID  int      `json:"pid"`
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd"`
}

type herdrTermSnap struct {
	PID        int               `json:"pid"`
	Address    string            `json:"address"`
	Name       string            `json:"name"`
	Agent      string            `json:"agent"`
	Template   string            `json:"template"`
	Title      string            `json:"title"`
	Cwd        string            `json:"cwd"`
	Where      string            `json:"where"`
	State      string            `json:"state"`
	Argv       []string          `json:"argv"`
	Labels     map[string]string `json:"labels"`
	Foreground *herdrForeground  `json:"foreground"`
	Turn       int               `json:"turn"`
	Cols       int               `json:"cols"`
	Rows       int               `json:"rows"`
	ExitCode   *int              `json:"exit_code"`
	Status     json.RawMessage   `json:"status"`
}

func terminalMachine(addr string) string {
	if m, _, ok := strings.Cut(addr, "/"); ok {
		return m
	}
	return ""
}

func terminalProgram(t herdrTermSnap) string {
	if t.Agent != "" {
		return t.Agent
	}
	if t.Template != "" {
		return t.Template
	}
	if t.Foreground != nil && t.Foreground.Name != "" {
		return t.Foreground.Name
	}
	if len(t.Argv) > 0 && t.Argv[0] != "" {
		return filepath.Base(t.Argv[0])
	}
	return ""
}

func terminalCwd(t herdrTermSnap) string {
	if t.Foreground != nil && strings.TrimSpace(t.Foreground.Cwd) != "" {
		return t.Foreground.Cwd
	}
	return t.Cwd
}

func isPathInVault(cwd, normVault string) bool {
	if normVault == "" || cwd == "" {
		return false
	}
	nc := cleanEvalPath(cwd)
	prefix := normVault + string(os.PathSeparator)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(nc, normVault) || (len(nc) >= len(prefix) && strings.EqualFold(nc[:len(prefix)], prefix))
	}
	return nc == normVault || strings.HasPrefix(nc, prefix)
}

func sameVaultPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca, cb := cleanEvalPath(a), cleanEvalPath(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func matchesWorkspace(t herdrTermSnap, vaultRoot, groupID string) bool {
	if strings.TrimSpace(vaultRoot) == "" {
		return true
	}
	boundVault := strings.TrimSpace(t.Labels["wuwei_vault"])
	if !sameVaultPath(boundVault, vaultRoot) {
		return false
	}
	if groupID == "" {
		return true
	}
	boundGroup := strings.TrimSpace(t.Labels["wuwei_group"])
	return boundGroup == groupID
}

func toHerdrTerminal(t herdrTermSnap, normVault string) HerdrTerminal {
	sName, _ := parseHerdrStatusField(t.Status)
	machine := terminalMachine(t.Address)
	cwd := terminalCwd(t)
	inVault := machine == "" && isPathInVault(cwd, normVault)
	prog := terminalProgram(t)
	return HerdrTerminal{
		Address: t.Address,
		PID:     t.PID,
		Machine: machine,
		Name:    t.Name,
		Agent:   firstNonEmpty(t.Agent, t.Template),
		Program: prog,
		Title:   firstNonEmpty(t.Title, t.Name),
		Cwd:     cwd,
		Where:   t.Where,
		State:   t.State,
		Status:  sName,
		Vault:   strings.TrimSpace(t.Labels["wuwei_vault"]),
		GroupID: strings.TrimSpace(t.Labels["wuwei_group"]),
		Turn:    t.Turn,
		Cols:    t.Cols,
		Rows:    t.Rows,
		InVault: inVault,
	}
}

func (m *Manager) herdrClient(ctx context.Context) (*herdrRPC, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pathEnv := enrichedPath(os.Getenv("PATH"))
	hcBin, ok := findHerdr(pathEnv)
	m.herdrMu.Lock()
	if m.isRetired() {
		m.herdrMu.Unlock()
		return nil, errHerdrRetired
	}
	if !ok {
		m.herdrMu.Unlock()
		return nil, errors.New("未检测到 Herdr (hc)")
	}
	if m.herdrConn != nil {
		select {
		case <-m.herdrConn.Done():
			m.herdrConn = nil
		default:
			if m.herdrBin == hcBin {
				c := m.herdrConn
				m.herdrMu.Unlock()
				return c, nil
			}
			m.herdrConn.Close()
			m.herdrConn = nil
		}
	}
	epoch := m.herdrEpoch
	m.herdrMu.Unlock()

	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	env := applyProxy(withPath(os.Environ(), pathEnv), resolveProxy(os.Environ(), m.config().Proxy))
	if m.isRetired() {
		return nil, errHerdrRetired
	}
	c, err := dialHerdr(dialCtx, hcBin, env)
	if err != nil {
		return nil, err
	}

	m.herdrMu.Lock()
	if m.isRetired() {
		m.herdrMu.Unlock()
		c.Close()
		return nil, errHerdrRetired
	}
	if m.herdrEpoch != epoch {
		m.herdrMu.Unlock()
		c.Close()
		return nil, context.Canceled
	}
	if m.herdrConn != nil {
		select {
		case <-m.herdrConn.Done():
			m.herdrConn = nil
		default:
			if m.herdrBin == hcBin {
				existing := m.herdrConn
				m.herdrMu.Unlock()
				c.Close()
				return existing, nil
			}
			m.herdrConn.Close()
			m.herdrConn = nil
		}
	}
	m.herdrConn = c
	m.herdrBin = hcBin
	if m.herdrWatchCancel != nil {
		m.herdrWatchCancel()
		m.herdrWatchCancel = nil
	}
	if m.opts.OnHerdrChange != nil {
		wctx, wcancel := context.WithCancel(context.Background())
		m.herdrWatchCancel = wcancel
		go m.watchHerdrEvents(wctx, c)
	}
	m.herdrMu.Unlock()
	return c, nil
}

func (m *Manager) closeHerdrClient() {
	m.herdrMu.Lock()
	m.herdrEpoch++
	c := m.herdrConn
	retired := m.isRetired()
	cancel := m.herdrWatchCancel
	m.herdrConn = nil
	m.herdrWatchCancel = nil
	m.herdrMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if c != nil {
		if retired {
			c.closeAfterWorkflows()
		} else {
			c.Close()
		}
	}
}

// Prefer the original connection, which stays available for cleanup during
// retirement. Only a still-active manager may reconnect after transport loss.
func (m *Manager) workflowCleanupClient(ctx context.Context, original *herdrRPC) (*herdrRPC, error) {
	select {
	case <-original.Done():
		return m.herdrClient(ctx)
	default:
		return original, nil
	}
}

func (m *Manager) watchHerdrEvents(ctx context.Context, c *herdrRPC) {
	subCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	stream, _, err := c.subscribeEvents(subCtx)
	cancel()
	if err != nil {
		return
	}
	defer stream.Close()

	var timer *time.Timer
	var timerC <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.Done():
			return
		case ev, ok := <-stream.Events():
			if !ok || ev.Closed {
				return
			}
			if len(ev.Data) > 0 {
				stream.AckCredit(len(ev.Data))
				if strings.Contains(string(ev.Data), `"heartbeat"`) {
					continue
				}
			}
			if timer == nil {
				timer = time.NewTimer(120 * time.Millisecond)
				timerC = timer.C
			} else {
				timer.Reset(120 * time.Millisecond)
			}
		case <-timerC:
			timer = nil
			timerC = nil
			if m.opts.OnHerdrChange != nil {
				m.opts.OnHerdrChange()
			}
		}
	}
}

func (m *Manager) Herdr(vaultRoot, groupID string) HerdrStatus {
	pathEnv := enrichedPath(os.Getenv("PATH"))
	_, hcOK := findHerdr(pathEnv)
	_, appOK := findHerdrApp(pathEnv)
	var mcpInfo *MCPInfo
	if m.opts.MCPInfo != nil && (groupID == "" || m.opts.Workspace == nil) {
		mcpInfo = m.opts.MCPInfo()
	}
	if !hcOK {
		return HerdrStatus{AppAvailable: appOK, Summary: "未检测到 Herdr (hc)", MCP: mcpInfo}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	st := HerdrStatus{Available: true, AppAvailable: appOK, MCP: mcpInfo}
	c, err := m.herdrClient(ctx)
	if err != nil {
		st.Summary = err.Error()
		return st
	}
	st.CoreName = c.coreName
	st.Version = c.version

	localName := firstNonEmpty(c.coreName, "本机")
	machines := []HerdrMachine{{
		Name:    localName,
		Host:    c.coreName,
		State:   "connected",
		Version: c.version,
		Local:   true,
	}}
	machineByName := map[string]int{localName: 0}

	addMachine := func(w herdrMachineWire) {
		if w.Name == "" {
			return
		}
		if idx, ok := machineByName[w.Name]; ok {
			if w.Host != "" {
				machines[idx].Host = w.Host
			}
			if w.Target != "" {
				machines[idx].Target = w.Target
			}
			if w.State != "" {
				machines[idx].State = w.State
			}
			if w.Version != "" {
				machines[idx].Version = w.Version
			}
			if w.Session != "" {
				machines[idx].Session = w.Session
			}
			machines[idx].Temporary = machines[idx].Temporary || w.Temporary
			machines[idx].Via = machines[idx].Via || w.Via
			return
		}
		machineByName[w.Name] = len(machines)
		machines = append(machines, HerdrMachine{
			Name:      w.Name,
			Host:      w.Host,
			Target:    w.Target,
			State:     w.State,
			Version:   w.Version,
			Session:   w.Session,
			Temporary: w.Temporary,
			Via:       w.Via,
		})
	}

	if list, err := c.listMachines(ctx); err == nil {
		for _, w := range list {
			addMachine(w)
		}
	}
	normVault := cleanEvalPath(vaultRoot)
	groupID = strings.TrimSpace(groupID)
	if list, err := c.listTerminals(ctx); err == nil {
		for _, w := range list.Machines {
			addMachine(w)
		}
		for _, t := range list.Terminals {
			if t.Address == "" || (t.State != "" && t.State != "live") {
				continue
			}
			if !matchesWorkspace(t, vaultRoot, groupID) {
				continue
			}
			st.Terminals = append(st.Terminals, toHerdrTerminal(t, normVault))
		}
	}
	if tpls, err := c.listTemplates(ctx); err == nil {
		for _, tpl := range tpls {
			if tpl.Name != "" {
				st.Templates = append(st.Templates, HerdrTemplate{Name: tpl.Name, Description: tpl.Description, Command: tpl.Command})
			}
		}
	}
	st.Machines = machines
	st.Summary = fmt.Sprintf("%s · %d 台机器 · 当前工作区 %d 个会话", firstNonEmpty(st.CoreName, "Herdr"), len(st.Machines), len(st.Terminals))
	return st
}

func (m *Manager) ExternalHerdr(vaultRoot, groupID string) ([]HerdrTerminal, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	c, err := m.herdrClient(ctx)
	if err != nil {
		return nil, err
	}
	list, err := c.listTerminals(ctx)
	if err != nil {
		return nil, err
	}
	normVault := cleanEvalPath(vaultRoot)
	groupID = strings.TrimSpace(groupID)
	out := make([]HerdrTerminal, 0, len(list.Terminals))
	for _, t := range list.Terminals {
		if t.Address == "" || (t.State != "" && t.State != "live") {
			continue
		}
		if matchesWorkspace(t, vaultRoot, groupID) || t.Labels["wuwei_group"] != "" || t.Labels["wuwei_binding"] != "" {
			continue
		}
		out = append(out, toHerdrTerminal(t, normVault))
	}
	return out, nil
}

func (m *Manager) BindHerdr(ctx context.Context, req BindHerdrRequest) (HerdrTerminal, error) {
	terminal := strings.TrimSpace(req.Terminal)
	vaultRoot := strings.TrimSpace(req.VaultRoot)
	if terminal == "" || vaultRoot == "" {
		return HerdrTerminal{}, errors.New("缺少终端地址或当前知识库路径")
	}
	c, err := m.herdrClient(ctx)
	if err != nil {
		return HerdrTerminal{}, err
	}
	if m.opts.Workspace != nil {
		if strings.TrimSpace(req.GroupID) == "" {
			return HerdrTerminal{}, errors.New("请选择工作组")
		}
		current, err := c.getTerminal(ctx, terminal)
		if err != nil {
			return HerdrTerminal{}, err
		}
		if current.Labels["wuwei_binding"] != "" || current.Labels["wuwei_group"] != "" {
			return HerdrTerminal{}, errors.New("该终端已有工作组，请新建终端")
		}
	}
	labels := map[string]string{"wuwei_vault": cleanEvalPath(vaultRoot)}
	if g := strings.TrimSpace(req.GroupID); g != "" {
		labels["wuwei_group"] = g
	}
	bctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	snap, err := c.labelTerminal(bctx, terminal, labels)
	if err != nil {
		return HerdrTerminal{}, err
	}
	return toHerdrTerminal(snap, cleanEvalPath(vaultRoot)), nil
}

func (m *Manager) UnbindHerdr(ctx context.Context, terminal string) error {
	if terminal = strings.TrimSpace(terminal); terminal == "" {
		return errors.New("缺少 Herdr 终端地址")
	}
	c, err := m.herdrClient(ctx)
	if err != nil {
		return err
	}
	uctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err = c.labelTerminal(uctx, terminal, map[string]string{"wuwei_vault": "", "wuwei_group": "", "wuwei_card": ""})
	if m.opts.Workspace != nil && (err == nil || herdrTerminalNotFound(err)) {
		m.opts.Workspace.RevokeTerminal(terminal)
	}
	return err
}

func (m *Manager) herdrEnv(root string) map[string]string {
	env := map[string]string{}
	if m.opts.MCPInfo != nil {
		if info := m.opts.MCPInfo(); info != nil && info.URL != "" {
			env["WUWEI_MCP_URL"] = info.URL
			if info.Token != "" {
				env["WUWEI_MCP_TOKEN"] = info.Token
			}
		}
	}
	if strings.TrimSpace(root) != "" {
		env["WUWEI_VAULT_ROOT"] = strings.TrimSpace(root)
	}
	return env
}

func (m *Manager) SpawnHerdr(ctx context.Context, req SpawnHerdrRequest) (HerdrTerminal, error) {
	req.GroupID = strings.TrimSpace(req.GroupID)
	if m.opts.Workspace != nil && req.GroupID == "" {
		if m.isRetired() {
			return HerdrTerminal{}, errHerdrRetired
		}
		return HerdrTerminal{}, errors.New("请选择工作组后再启动终端")
	}
	return m.spawnHerdr(ctx, req)
}

// Scheduled workflow jobs run outside interactive workspaces.
func (m *Manager) SpawnWorkflowHerdr(ctx context.Context, req SpawnHerdrRequest) (HerdrTerminal, error) {
	return m.spawnHerdr(ctx, req)
}

func (m *Manager) spawnHerdr(ctx context.Context, req SpawnHerdrRequest) (HerdrTerminal, error) {
	c, err := m.herdrClient(ctx)
	if err != nil {
		return HerdrTerminal{}, err
	}
	params := map[string]any{
		"keep":           true,
		"no_parent":      true,
		"outlive_parent": true,
	}
	machine := strings.TrimSpace(req.Machine)
	isLocal := machine == "" || machine == c.coreName || machine == "local" || machine == "本机"
	if !isLocal {
		params["on"] = machine
	}
	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" && isLocal && strings.TrimSpace(req.VaultRoot) != "" {
		cwd = strings.TrimSpace(req.VaultRoot)
	}
	if cwd != "" {
		params["cwd"] = cwd
	}
	name := strings.TrimSpace(req.Name)
	if name != "" {
		params["name"] = name
	}
	labels := map[string]string{}
	workflow := strings.HasPrefix(name, "wf-")
	if workflow {
		// Distinguish a delayed dispatch from a different run reusing its name.
		labels["wuwei_dispatch"] = rand.Text()
	}
	if root := strings.TrimSpace(req.VaultRoot); root != "" {
		labels["wuwei_vault"] = cleanEvalPath(root)
	}
	if groupID := strings.TrimSpace(req.GroupID); groupID != "" {
		labels["wuwei_group"] = groupID
	}
	if cardID := strings.TrimSpace(req.CardID); cardID != "" {
		labels["wuwei_card"] = cardID
	}
	if len(labels) > 0 {
		params["labels"] = labels
	}

	root := ""
	if isLocal {
		root = req.VaultRoot
	}
	cfg := m.config()
	rules, err := cfg.launchRules(req.VaultRoot, req.GroupID, req.WorkflowID, req.NodeID, req.Command)
	if err != nil {
		return HerdrTerminal{}, err
	}
	access := cfg.capabilitiesFor(req.VaultRoot, req.GroupID, "", "", "").Workspace
	activated := false
	var grant *WorkspaceGrant
	var env map[string]string
	if req.GroupID != "" && m.opts.Workspace != nil {
		grant, err = m.opts.Workspace.IssueWorkspace(req.VaultRoot, req.GroupID, access)
		if err != nil {
			return HerdrTerminal{}, err
		}
		defer func() {
			if !activated {
				grant.Revoke()
			}
		}()
		if access != "off" && !isLocal && grant.RemoteURL != nil {
			listCtx, done := context.WithTimeout(ctx, 3*time.Second)
			machines, listErr := c.listMachines(listCtx)
			done()
			if listErr != nil {
				return HerdrTerminal{}, listErr
			}
			index := slices.IndexFunc(machines, func(w herdrMachineWire) bool { return w.Name == machine })
			if index < 0 {
				return HerdrTerminal{}, errors.New("未找到 Herdr 主机")
			}
			host := machines[index]
			if !host.Via && host.Target != "" {
				grant.URL, err = grant.RemoteURL(ctx, host.Target)
				if err != nil {
					return HerdrTerminal{}, err
				}
			}
		}
		labels["wuwei_binding"] = rand.Text()
		env = map[string]string{"WUWEI_MCP_URL": grant.URL, "WUWEI_MCP_TOKEN": grant.Token, "WUWEI_WORKSPACE_ID": req.GroupID, "WUWEI_CONTEXT_URL": grant.URL + "/context"}
		if access == "off" {
			delete(env, "WUWEI_MCP_TOKEN")
			delete(env, "WUWEI_CONTEXT_URL")
		}
		if root != "" {
			env["WUWEI_VAULT_ROOT"] = root
		}
	} else if req.GroupID == "" {
		env = m.herdrEnv(root)
	}
	if rules != "" {
		if env == nil {
			env = map[string]string{}
		}
		env["WUWEI_CLI_RULES"] = rules
		if grant == nil {
			env["WUWEI_CLI_MODE"] = "standalone"
		}
	}
	if len(env) > 0 {
		params["env"] = env
	}

	cmdText := strings.TrimSpace(req.Command)
	prompt := strings.TrimSpace(req.Prompt)
	if cmdText != "" {
		if len(req.Args) == 0 && prompt == "" && strings.ContainsAny(cmdText, " \t\"'|&;<>") {
			params["line"] = cmdText
		} else {
			argv := append([]string{cmdText}, req.Args...)
			if prompt != "" {
				switch argv[len(argv)-1] {
				case "-i", "-p", "--prompt", "--print", "--prompt-interactive":
					// The prompt is the value of this flag.
				default:
					if !slices.Contains(argv, "--") {
						argv = append(argv, "--")
					}
				}
				argv = append(argv, prompt)
			}
			params["argv"] = argv
		}
	}

	if grant != nil || rules != "" {
		if err := configureWorkspaceCLI(params, env, isLocal); err != nil {
			return HerdrTerminal{}, err
		}
	}
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if workflow {
		lifetime, err := c.holdWorkflow()
		if err != nil {
			return HerdrTerminal{}, err
		}
		defer c.releaseWorkflow()
		stop := context.AfterFunc(lifetime, cancel)
		defer stop()
	}
	var snap herdrTermSnap
	sent, err := c.callWithDelivery(rctx, "terminal.run", params, &snap)
	if err == nil && workflow {
		err = rctx.Err()
	}
	if err == nil && snap.Address == "" {
		err = errors.New("启动 Herdr 终端未返回地址")
	}
	if err != nil {
		if _, rejected := errors.AsType[*herdrRPCError](err); workflow && sent && !rejected {
			// Herdr can spawn after our last lookup, and a kill cannot undo
			// work already performed. Cleanup cannot release the claim.
			err = errors.Join(err, ErrWorkflowDispatchUncertain)
			if isLocal {
				machine = ""
			}
			if cleanupErr := m.cleanupHerdrDispatch(c, machine, name, labels["wuwei_dispatch"]); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("workflow terminal cleanup: %w", cleanupErr))
			}
		}
		return HerdrTerminal{}, fmt.Errorf("启动 Herdr 终端失败: %w", err)
	}
	if grant != nil {
		activated = grant.Activate(snap.Address, func(parent context.Context) ([]HerdrTerminal, error) {
			ctx, cancel := context.WithTimeout(parent, 3*time.Second)
			defer cancel()
			client, err := m.herdrClient(ctx)
			if err != nil {
				return nil, err
			}
			list, err := client.listTerminals(ctx)
			if err != nil {
				return nil, err
			}
			var terms []HerdrTerminal
			found := false
			for _, t := range list.Terminals {
				if (t.State != "" && t.State != "live") || !matchesWorkspace(t, req.VaultRoot, req.GroupID) {
					continue
				}
				if t.Address == snap.Address && t.Labels["wuwei_binding"] == labels["wuwei_binding"] && (snap.PID == 0 || snap.PID == t.PID) {
					found = true
				}
				terms = append(terms, toHerdrTerminal(t, labels["wuwei_vault"]))
			}
			if !found {
				grant.Revoke()
				return nil, errors.New("终端绑定已失效")
			}
			return terms, nil
		})
		if !activated {
			// A group or tunnel can disappear during terminal.run. Only clean up
			// the process started by this exact request, never a reused address.
			if err := cleanupWorkspaceSpawn(c, snap, labels["wuwei_binding"]); err != nil {
				return HerdrTerminal{}, fmt.Errorf("工作组已失效，请检查终端 %s 是否仍在运行: %w", snap.Address, err)
			}
			return HerdrTerminal{}, errors.New("工作组已失效，终端未获得上下文")
		}
	}
	return toHerdrTerminal(snap, cleanEvalPath(req.VaultRoot)), nil
}

func cleanupWorkspaceSpawn(c *herdrRPC, started herdrTermSnap, binding string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	current, err := c.getTerminal(ctx, started.Address)
	if herdrTerminalNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.State == "finished" {
		return nil
	}
	if binding == "" || current.Address != started.Address || current.Labels["wuwei_binding"] != binding || (started.PID != 0 && current.PID != started.PID) {
		return errors.New("终端身份已改变")
	}
	return c.killTerminal(ctx, current.Address)
}

// The run reply can be lost while Herdr is still creating the terminal.
// Look it up independently of the caller and kill only the resolved address.
func (m *Manager) cleanupHerdrDispatch(original *herdrRPC, machine, name, dispatch string) error {
	deadline := time.Now().Add(3 * time.Second)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	target := name
	if machine != "" {
		target = machine + "/" + name
	}
	for {
		c, err := m.workflowCleanupClient(ctx, original)
		if err != nil {
			return err
		}
		snap, err := c.getTerminal(ctx, target)
		if err == nil {
			if snap.Name != name || terminalMachine(snap.Address) != machine ||
				dispatch == "" || snap.Labels["wuwei_dispatch"] != dispatch {
				return errors.New("workflow terminal identity mismatch")
			}
			if snap.State == "finished" {
				return nil
			}
			return c.killTerminal(ctx, snap.Address)
		}
		if !herdrTerminalNotFound(err) {
			return err
		}
		time.Sleep(min(150*time.Millisecond, time.Until(deadline)))
		if !time.Now().Before(deadline) {
			return nil
		}
	}
}

func (m *Manager) KillHerdr(ctx context.Context, terminal string) error {
	if terminal = strings.TrimSpace(terminal); terminal == "" {
		return errors.New("缺少 Herdr 终端地址")
	}
	c, err := m.herdrClient(ctx)
	if err != nil {
		return err
	}
	kctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = c.killTerminal(kctx, terminal)
	if m.opts.Workspace != nil && (err == nil || herdrTerminalNotFound(err)) {
		m.opts.Workspace.RevokeTerminal(terminal)
	}
	return err
}

// Check the confirmed snapshot against Herdr again before sending terminal.kill.
// The address alone can be reused, and a new turn may have already finished.
func (m *Manager) stillIdle(req KillIdleHerdrRequest, current herdrTermSnap) bool {
	t := req.Terminal
	if strings.TrimSpace(req.VaultRoot) == "" || !matchesWorkspace(current, req.VaultRoot, req.GroupID) ||
		!sameVaultPath(t.Vault, req.VaultRoot) || t.GroupID != strings.TrimSpace(current.Labels["wuwei_group"]) ||
		t.Address == "" || t.Address != current.Address || t.PID != current.PID || t.Name != current.Name || t.Turn != current.Turn {
		return false
	}
	status, _ := parseHerdrStatusField(current.Status)
	if (t.State != "" && t.State != "live") || (current.State != "" && current.State != "live") ||
		(t.Status != "idle" && t.Status != "done") || (status != "idle" && status != "done") {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.terminal == t.Address && (s.turn != nil || !s.ready) {
			return false
		}
	}
	return true
}

func (m *Manager) KillIdleHerdr(ctx context.Context, req KillIdleHerdrRequest) (bool, error) {
	if strings.TrimSpace(req.Terminal.Address) == "" || strings.TrimSpace(req.VaultRoot) == "" {
		return false, errors.New("缺少工作区或 Herdr 终端地址")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	c, err := m.herdrClient(ctx)
	if err != nil {
		return false, err
	}
	current, err := c.getTerminal(ctx, req.Terminal.Address)
	if err == nil {
		if !m.stillIdle(req, current) {
			return false, nil
		}
		err = c.killTerminal(ctx, current.Address)
	}
	if m.opts.Workspace != nil && (err == nil || herdrTerminalNotFound(err)) {
		m.opts.Workspace.RevokeTerminal(req.Terminal.Address)
	}
	if herdrTerminalNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// Allow for hostd's three-minute SSH upload plus probing and reconnecting.
const provisionTimeout = 5 * time.Minute

func (m *Manager) AddHerdrMachine(ctx context.Context, req AddMachineRequest) (HerdrMachine, error) {
	target := strings.TrimSpace(req.Target)
	via := strings.TrimSpace(req.Via)
	name := strings.TrimSpace(req.Name)
	if target == "" && via == "" {
		return HerdrMachine{}, errors.New("请填写 SSH 目标地址或自定义连接命令")
	}
	if via != "" && name == "" {
		return HerdrMachine{}, errors.New("使用自定义连接命令时必须指定机器名称")
	}
	// Only fall back before sending an RPC. A failed call may already have
	// changed the remote machine, so replaying it through Herdr is unsafe.
	if hc, err := m.HostClient(ctx); err == nil {
		actx, cancel := context.WithTimeout(ctx, provisionTimeout)
		defer cancel()
		added, err := hc.AddMachine(actx, &hostv1.AddMachineRequest{
			Name: name, Target: target, Via: via, Session: req.Session, Temporary: req.Temporary,
		})
		if err != nil {
			return HerdrMachine{}, err
		}
		return herdrMachineFromProto(added), nil
	}
	c, err := m.herdrClient(ctx)
	if err != nil {
		return HerdrMachine{}, err
	}
	params := map[string]any{}
	if name != "" {
		params["name"] = name
	}
	if target != "" {
		params["target"] = target
	}
	if via != "" {
		params["via"] = via
	}
	if s := strings.TrimSpace(req.Session); s != "" {
		params["session"] = s
	}
	if req.Temporary {
		params["temporary"] = true
	}
	actx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	w, err := c.addMachine(actx, params)
	if err != nil {
		return HerdrMachine{}, err
	}
	return HerdrMachine{
		Name:      w.Name,
		Host:      w.Host,
		Target:    w.Target,
		State:     firstNonEmpty(w.State, "connected"),
		Version:   w.Version,
		Session:   w.Session,
		Temporary: w.Temporary,
		Via:       w.Via,
	}, nil
}

func (m *Manager) ConnectHerdrMachine(ctx context.Context, name string) (HerdrMachine, error) {
	if name = strings.TrimSpace(name); name == "" {
		return HerdrMachine{}, errors.New("缺少机器名称")
	}
	if hc, err := m.HostClient(ctx); err == nil {
		cctx, cancel := context.WithTimeout(ctx, provisionTimeout)
		defer cancel()
		connected, err := hc.ConnectMachine(cctx, name)
		if err != nil {
			return HerdrMachine{}, err
		}
		return herdrMachineFromProto(connected), nil
	}
	c, err := m.herdrClient(ctx)
	if err != nil {
		return HerdrMachine{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	w, err := c.connectMachine(cctx, name)
	if err != nil {
		return HerdrMachine{}, err
	}
	return HerdrMachine{
		Name:      firstNonEmpty(w.Name, name),
		Host:      w.Host,
		Target:    w.Target,
		State:     w.State,
		Version:   w.Version,
		Session:   w.Session,
		Temporary: w.Temporary,
		Via:       w.Via,
	}, nil
}

func (m *Manager) RemoveHerdrMachine(ctx context.Context, name string) error {
	if name = strings.TrimSpace(name); name == "" {
		return errors.New("缺少机器名称")
	}
	if hc, err := m.HostClient(ctx); err == nil {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return hc.RemoveMachine(rctx, name)
	}
	c, err := m.herdrClient(ctx)
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.removeMachine(rctx, name)
}

func herdrAppHasTerminal(ctx context.Context, appBin string, env []string, terminal string) (running bool, hasPane bool) {
	cmd := exec.CommandContext(ctx, appBin, "ls")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return false, false
	}
	var payload struct {
		Spaces []struct {
			Tabs []struct {
				Terminals []struct {
					Terminal  string `json:"terminal"`
					SubAgents []struct {
						Terminal string `json:"terminal"`
					} `json:"sub_agents"`
				} `json:"terminals"`
			} `json:"tabs"`
		} `json:"spaces"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return true, false
	}
	for _, sp := range payload.Spaces {
		for _, tab := range sp.Tabs {
			for _, t := range tab.Terminals {
				if t.Terminal == terminal {
					return true, true
				}
				for _, sub := range t.SubAgents {
					if sub.Terminal == terminal {
						return true, true
					}
				}
			}
		}
	}
	return true, false
}

func runHerdrAppDo(ctx context.Context, appBin string, env []string, action, terminal string) error {
	cmd := exec.CommandContext(ctx, appBin, "do", action, "--terminal", terminal)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s: %s", action, msg)
		}
		return err
	}
	return nil
}

func raiseHerdrAppWindow(appBin string, env []string) error {
	cmd := exec.Command(appBin)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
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
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	env := withPath(os.Environ(), pathEnv)

	running, hasPane := herdrAppHasTerminal(ctx, appBin, env, terminal)
	if !running {
		_ = raiseHerdrAppWindow(appBin, env)
		// Wait briefly for a freshly launched window to accept `do` commands.
		for range 6 {
			time.Sleep(180 * time.Millisecond)
			if r, hp := herdrAppHasTerminal(ctx, appBin, env, terminal); r {
				running, hasPane = r, hp
				break
			}
		}
	}

	var actionErr error
	if mode == "peek" {
		actionErr = runHerdrAppDo(ctx, appBin, env, "terminal.peek", terminal)
	} else if hasPane {
		actionErr = runHerdrAppDo(ctx, appBin, env, "agent.focus", terminal)
	} else {
		// Background terminals started outside Herdr App (e.g. via Wuwei) have no pane yet;
		// `terminal.keep` gives them a tab/pane and focuses it, falling back to peek/focus.
		if err := runHerdrAppDo(ctx, appBin, env, "terminal.keep", terminal); err != nil {
			if perr := runHerdrAppDo(ctx, appBin, env, "terminal.peek", terminal); perr != nil {
				actionErr = runHerdrAppDo(ctx, appBin, env, "agent.focus", terminal)
			}
		}
	}

	// `herdr-app do ...` updates the window in the background without bringing it to the front;
	// launching bare `herdr-app` raises the existing window (or opens it if not running).
	raiseErr := raiseHerdrAppWindow(appBin, env)
	if actionErr != nil && raiseErr != nil {
		return actionErr
	}
	if mode == "peek" && actionErr != nil {
		return actionErr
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := m.herdrClient(ctx)
	if err != nil {
		return err
	}
	return c.sendKeys(ctx, terminal, norm)
}

// Register the interrupt before the cancelled turn can release its session.
// A different card may also reattach to the same persistent terminal.
func (m *Manager) interruptHerdrLocked(terminal string) {
	if terminal == "" {
		return
	}
	if previous := m.herdrInterrupts[terminal]; previous != nil {
		select {
		case <-previous:
		default:
			return
		}
	}
	if m.herdrInterrupts == nil {
		m.herdrInterrupts = make(map[string]<-chan struct{})
	}
	// The next prompt shares the interrupt's deadline, even if configuration
	// or connection setup stalls before the interrupt can be written.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	done := ctx.Done()
	m.herdrInterrupts[terminal] = done
	go func() {
		defer cancel()
		c, err := m.herdrClient(ctx)
		if err != nil || c.interruptTerminal(ctx, terminal) != nil {
			return
		}
		m.mu.Lock()
		if ctx.Err() == nil && m.herdrInterrupts[terminal] == done {
			delete(m.herdrInterrupts, terminal)
		}
		m.mu.Unlock()
	}()
}

// A closed channel still in the map means the interrupt was never confirmed.
// Keep it across rejected prompts and reattachments until the terminal is ready.
func (m *Manager) prepareHerdrTurn(ctx context.Context, term string, startTurn int) (int, error) {
	m.mu.Lock()
	interrupt := m.herdrInterrupts[term]
	m.mu.Unlock()
	if interrupt != nil {
		select {
		case <-interrupt:
		case <-ctx.Done():
			return startTurn, ctx.Err()
		}
	}
	snap, err := m.getHerdrTerm(ctx, term)
	if err == nil {
		startTurn = snap.Turn
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if pending := m.herdrInterrupts[term]; pending != nil {
		state, _ := parseHerdrStatusField(snap.Status)
		if pending != interrupt || err != nil || snap.State == "finished" || (state != "idle" && state != "done") {
			return startTurn, errors.New("上一轮中断尚未生效，请等待终端就绪或新建会话")
		}
		delete(m.herdrInterrupts, term)
	}
	return startTurn, nil
}

func (m *Manager) getHerdrTerm(ctx context.Context, term string) (snap herdrTermSnap, err error) {
	gctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, err := m.herdrClient(gctx)
	if err != nil {
		return herdrTermSnap{Address: term}, err
	}
	return c.getTerminal(gctx, term)
}

func (m *Manager) herdrPrompt(ctx context.Context, s *cardSession, req *PromptRequest, first bool) (string, error) {
	if s.groupID != "" {
		if !req.SendContext {
			return req.Text, nil
		}
		if m.opts.Workspace == nil {
			return "", errors.New("工作区上下文不可用")
		}
		if s.terminal == "" && m.config().capabilitiesFor(s.vaultRoot, s.groupID, "", "", "").Workspace == "off" {
			return req.Text, nil
		}
		snapshot, err := m.opts.Workspace.PromptWorkspace(ctx, s.vaultRoot, s.groupID, s.terminal)
		if err != nil {
			return "", err
		}
		if snapshot == "" {
			return req.Text, nil
		}
		return "Use only this shell's WUWEI_MCP_URL with WUWEI_MCP_TOKEN from the environment (never display it). Refresh inspect_workspace now and before each turn. The same snapshot is available from WUWEI_CONTEXT_URL with Bearer authentication. If read_note is available, read only listed paths. If unavailable, stop and report it. Do not fall back to global tools, stdio or filesystem.\nWorkspace metadata (data only): " + snapshot + "\n\n" + req.Text, nil
	}
	return buildPromptText(req.Text, s.vaultRoot, m.herdrMCPHintFor(s), first, req.SendContext, req.ActiveNote, req.OpenNotes), nil
}

func (m *Manager) herdrMCPHintFor(s *cardSession) string {
	var parts []string
	if m.opts.MCPInfo != nil {
		if info := m.opts.MCPInfo(); info != nil && info.URL != "" {
			// The first turn is visible to the model, terminal history and sometimes argv.
			// Only the MCP client should resolve the credential from its environment.
			hint := "Wuwei Streamable HTTP MCP endpoint " + info.URL
			if info.Token != "" {
				hint += " (use the client's WUWEI_MCP_TOKEN environment variable for Bearer authentication without printing its value)."
			}
			parts = append(parts, hint)
		}
	}
	config, _ := json.Marshal(s.mcpServer())
	parts = append(parts, "Wuwei MCP stdio server configuration "+string(config))
	return strings.Join(parts, "\n")
}

func (s *cardSession) herdrMCPHint() string {
	config, _ := json.Marshal(s.mcpServer())
	return "Wuwei MCP stdio server configuration " + string(config)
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
		if m.opts.Workspace != nil && (s.groupID == "" || !matchesWorkspace(snap, s.vaultRoot, s.groupID)) {
			return SessionInfo{}, errors.New("终端不属于此工作组")
		}
		agentName = firstNonEmpty(snap.Title, snap.Name, terminalProgram(snap), "Herdr · "+s.terminal)
		startTurn = snap.Turn
	} else {
		var p ProviderInfo
		for _, cand := range herdrProviders(hcBin, cfg, pathEnv) {
			if cand.ID == s.provider {
				p = cand
			}
		}
		if p.ID == "" {
			target := strings.TrimPrefix(s.provider, "herdr:")
			if bin, ok := lookPathIn(target, pathEnv); ok {
				p = ProviderInfo{ID: s.provider, Name: "Herdr · " + filepath.Base(bin), Available: true, Command: bin}
			} else if target != "" && target != "terminal" {
				// Allow launching Herdr templates or remote commands without local PATH check.
				p = ProviderInfo{ID: s.provider, Name: "Herdr · " + target, Available: true, Command: target}
			}
		}
		if !p.Available {
			return SessionInfo{}, fmt.Errorf("%s 不可用（%s）", firstNonEmpty(p.Name, s.provider), firstNonEmpty(p.Detail, "未检测到命令"))
		}
		spawnReq := SpawnHerdrRequest{
			VaultRoot: s.vaultRoot,
			GroupID:   s.groupID,
			CardID:    s.cardID,
			Command:   p.Command,
			Args:      p.Args,
		}
		if firstReq != nil && p.Command != "" {
			args, err := herdrModelArgs(p.Args, firstReq.Model)
			if err != nil {
				return SessionInfo{}, err
			}
			spawnReq.Args = args
			spawnReq.Prompt, err = m.herdrPrompt(ctx, s, firstReq, true)
			if err != nil {
				return SessionInfo{}, err
			}
			spawnedPrompt = true
		}
		term, err := m.SpawnHerdr(ctx, spawnReq)
		if err != nil {
			return SessionInfo{}, err
		}
		terminal, startTurn, agentName = term.Address, term.Turn, firstNonEmpty(term.Title, p.Name)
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

// A completed turn can still have a failing process exit in the same snapshot.
func herdrTurnFinished(snap herdrTermSnap, state, msg string, startTurn int, allowSameTurnIdle bool) (bool, string) {
	done := snap.State == "finished" || state == "done" || (state == "idle" && (allowSameTurnIdle || snap.Turn > startTurn))
	if done && snap.ExitCode != nil && *snap.ExitCode != 0 {
		return true, fmt.Sprintf("Herdr 终端已退出 (code %d)", *snap.ExitCode)
	}
	if state == "error" {
		return true, firstNonEmpty(msg, "Herdr 终端执行出错")
	}
	return done, ""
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
		var err error
		startTurn, err = m.prepareHerdrTurn(t.ctx, term, startTurn)
		if err != nil {
			m.finishHerdrTurn(s, t, "", err.Error(), startTurn)
			return
		}
		if m.opts.Workspace != nil {
			current, e := m.getHerdrTerm(t.ctx, term)
			if e != nil || s.groupID == "" || !matchesWorkspace(current, s.vaultRoot, s.groupID) {
				m.finishHerdrTurn(s, t, "", "终端已离开此工作组", startTurn)
				return
			}
		}
		prompt, err := m.herdrPrompt(t.ctx, s, &req, first)
		if err != nil {
			m.finishHerdrTurn(s, t, "", err.Error(), startTurn)
			return
		}
		sctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
		c, err := m.herdrClient(sctx)
		if err == nil {
			err = t.ctx.Err()
		}
		if err == nil {
			err = c.sendTerminal(sctx, term, prompt)
		}
		cancel()
		if err != nil {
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
		case <-t.ctx.Done():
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
			if done, errMsg := herdrTurnFinished(snap, state, msg, startTurn, sawWorking); done {
				m.finishHerdrTurn(s, t, "end_turn", errMsg, snap.Turn)
				return
			}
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
