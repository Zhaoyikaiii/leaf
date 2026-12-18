package acp

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"wuwei.local/app/internal/hostclient"
	hostv1 "wuwei.local/app/internal/hostpb/wuwei/host/v1"
)

var workspaceModes = map[string]hostv1.WorkspaceAccessMode{
	"read":     hostv1.WorkspaceAccessMode_WORKSPACE_ACCESS_MODE_READ,
	"metadata": hostv1.WorkspaceAccessMode_WORKSPACE_ACCESS_MODE_METADATA,
	"off":      hostv1.WorkspaceAccessMode_WORKSPACE_ACCESS_MODE_OFF,
}

var mcpModes = map[string]hostv1.McpFilterMode{
	"default": hostv1.McpFilterMode_MCP_FILTER_MODE_DEFAULT,
	"only":    hostv1.McpFilterMode_MCP_FILTER_MODE_ONLY,
}

var skillModes = map[string]hostv1.SkillFilterMode{
	"default": hostv1.SkillFilterMode_SKILL_FILTER_MODE_DEFAULT,
	"only":    hostv1.SkillFilterMode_SKILL_FILTER_MODE_ONLY,
	"except":  hostv1.SkillFilterMode_SKILL_FILTER_MODE_EXCEPT,
	"off":     hostv1.SkillFilterMode_SKILL_FILTER_MODE_OFF,
}

func modeName[T comparable](modes map[string]T, mode T) string {
	for name, value := range modes {
		if value == mode {
			return name
		}
	}
	return ""
}

func CapabilityRuleToProto(r CapabilityRule) *hostv1.CapabilityRule {
	p := &hostv1.CapabilityRule{
		Root: r.Root, Group: r.Group, Agent: r.Agent, Workflow: r.Workflow, Node: r.Node,
		Workspace: workspaceModes[r.Workspace], Mcp: mcpModes[r.MCP], Skills: skillModes[r.Skills],
		Servers: slices.Clone(r.Servers), SkillNames: slices.Clone(r.SkillNames),
	}
	if r.Tools != nil {
		p.Tools = make(map[string]*hostv1.ToolAllowlist, len(r.Tools))
		for server, tools := range r.Tools {
			p.Tools[server] = &hostv1.ToolAllowlist{Tools: slices.Clone(tools)}
		}
	}
	return p
}

func CapabilityRuleFromProto(p *hostv1.CapabilityRule) CapabilityRule {
	if p == nil {
		return CapabilityRule{}
	}
	r := CapabilityRule{
		Root: p.Root, Group: p.Group, Agent: p.Agent, Workflow: p.Workflow, Node: p.Node,
		Workspace: modeName(workspaceModes, p.Workspace), MCP: modeName(mcpModes, p.Mcp), Skills: modeName(skillModes, p.Skills),
		Servers: slices.Clone(p.Servers), SkillNames: slices.Clone(p.SkillNames),
	}
	if p.Tools != nil {
		r.Tools = make(map[string][]string, len(p.Tools))
		for server, list := range p.Tools {
			r.Tools[server] = slices.Clone(list.GetTools())
		}
	}
	return r
}

func WorkspaceGrantToProto(g *WorkspaceGrant, groupID, root string) *hostv1.WorkspaceGrant {
	if g == nil {
		return nil
	}
	grant := &hostv1.WorkspaceGrant{McpUrl: g.URL, McpToken: g.Token, WorkspaceId: groupID, VaultRoot: root}
	if g.URL != "" {
		grant.ContextUrl = strings.TrimRight(g.URL, "/") + "/context"
	}
	return grant
}

func CapabilityCatalogFromProto(p *hostv1.AgentCapabilityCatalog) CapabilityCatalog {
	// The Python catalog always emits arrays, even for unsupported features.
	return CapabilityCatalog{Servers: append([]string{}, p.GetServers()...), Skills: append([]string{}, p.GetSkills()...)}
}

func herdrMachineFromProto(m *hostv1.MachineInfo) HerdrMachine {
	return HerdrMachine{
		Name: m.GetName(), Host: m.GetHost(), Target: m.GetTarget(),
		State: m.GetState(), Version: m.GetVersion(), Session: m.GetSession(),
		Temporary: m.GetTemporary(), Via: m.GetVia(), Local: m.GetLocal(),
	}
}

type hostManagerKey struct{}

// WithHostManager lets discovery use the daemon that owns this library's SSH
// connections. A newly started private daemon would have no federated peers.
func WithHostManager(ctx context.Context, m *Manager) context.Context {
	return context.WithValue(ctx, hostManagerKey{}, m)
}

func discoverHostCapabilitiesForMachine(ctx context.Context, kind, root, machine string) (map[string]CapabilityCatalog, error) {
	timeout := 5 * time.Second
	if machine != "" {
		// Allow for a cold start and hostd's ten-second peer request.
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	m, _ := ctx.Value(hostManagerKey{}).(*Manager)
	if m == nil {
		m = NewManager(Options{})
		defer m.Retire()
	}
	c, err := m.HostClient(ctx)
	if err != nil {
		return nil, err
	}
	k := hostv1.CapabilityKind_CAPABILITY_KIND_MCP
	if kind == "skill" {
		k = hostv1.CapabilityKind_CAPABILITY_KIND_SKILL
	}
	resp, err := c.DiscoverCapabilities(ctx, &hostv1.DiscoverCapabilitiesRequest{Kind: k, Root: root, Machine: machine})
	if err != nil {
		return nil, err
	}
	catalogs := make(map[string]CapabilityCatalog, 3)
	for _, name := range []string{"codex", "claude", "agy"} {
		catalogs[name] = CapabilityCatalogFromProto(resp.Catalogs[name])
	}
	return catalogs, nil
}

// A manager owns both the in-flight dial and its result. Closing ready publishes
// the result to concurrent callers without holding Manager.mu during startup.
type managerHost struct {
	ready  chan struct{}
	cancel context.CancelFunc
	client *hostclient.Client
	err    error
}

func (h *managerHost) close() {
	if h == nil {
		return
	}
	if h.cancel != nil {
		h.cancel()
	}
	<-h.ready
	_ = h.client.Close()
}

func (m *Manager) HostClient(ctx context.Context) (*hostclient.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if os.Getenv("WUWEI_HOSTD_DISABLE") == "1" {
		return nil, errors.New("wuwei-hostd disabled by WUWEI_HOSTD_DISABLE")
	}
	m.mu.Lock()
	if m.retired {
		m.mu.Unlock()
		return nil, errors.New("wuwei-hostd manager retired")
	}
	prev := m.host
	if prev != nil && (prev.client == nil || !prev.client.Closed()) {
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-prev.ready:
			return prev.client, prev.err
		}
	}
	dialCtx, cancel := context.WithCancel(ctx)
	h := &managerHost{ready: make(chan struct{}), cancel: cancel}
	m.host = h
	m.mu.Unlock()

	prev.close()
	env := withPath(os.Environ(), enrichedPath(os.Getenv("PATH")))
	client, err := hostclient.Dial(dialCtx, hostclient.Options{Env: env})
	cancel()
	m.mu.Lock()
	if m.host != h || m.retired {
		m.mu.Unlock()
		_ = client.Close()
		h.err = context.Canceled
		close(h.ready)
		return nil, h.err
	}
	if err != nil {
		m.host = nil // A later request can retry when hostd becomes available.
	}
	h.cancel = nil // Release the originating request context.
	h.client, h.err = client, err
	close(h.ready)
	m.mu.Unlock()
	return client, err
}

func (m *Manager) PreviewLaunchPlan(ctx context.Context, agent, root, group, workflow, node string) (*hostv1.LaunchPlan, error) {
	cfg := m.config()
	if err := cfg.ValidateCapabilities(); err != nil {
		return nil, err
	}
	c, err := m.HostClient(ctx)
	if err != nil {
		return nil, err
	}
	rule := cfg.capabilitiesFor(root, group, agent, workflow, node)
	return c.PreviewLaunchPlan(ctx, &hostv1.PreviewLaunchPlanRequest{
		Agent: agent, Root: root, WorkspaceScoped: group != "", Rule: CapabilityRuleToProto(rule),
	})
}

// HostCapabilityRules resolves only the current scope. A workspace shell can
// launch any of these CLIs, even when the initial command is a different one.
func (cfg Config) HostCapabilityRules(root, group, command string) (map[string]*hostv1.CapabilityRule, error) {
	if err := cfg.ValidateCapabilities(); err != nil {
		return nil, err
	}
	rules := make(map[string]*hostv1.CapabilityRule)
	for _, name := range []string{"codex", "claude", "agy"} {
		if group == "" && workspaceCommand(command) != name {
			continue
		}
		rule := cfg.capabilitiesFor(root, group, name, "", "")
		if group == "" {
			rule.Workspace = ""
		}
		if name == "agy" {
			rule.Skills, rule.SkillNames = "", nil
		}
		if rule.Workspace != "" || rule.MCP != "" || rule.Skills != "" {
			rules[name] = CapabilityRuleToProto(rule)
		}
	}
	return rules, nil
}
