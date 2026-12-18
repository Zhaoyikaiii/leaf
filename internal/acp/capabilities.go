package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"time"
)

// Rules live in operator preferences, never in a vault's workflow YAML.
// Each nonempty mode replaces only that part of a less specific rule.
type CapabilityRule struct {
	Root       string              `json:"root,omitempty"`
	Group      string              `json:"group,omitempty"`
	Agent      string              `json:"agent,omitempty"`
	Workflow   string              `json:"workflow,omitempty"`
	Node       string              `json:"node,omitempty"`
	Workspace  string              `json:"workspace,omitempty"`
	MCP        string              `json:"mcp,omitempty"`
	Servers    []string            `json:"servers,omitempty"`
	Tools      map[string][]string `json:"tools,omitempty"`
	Skills     string              `json:"skills,omitempty"`
	SkillNames []string            `json:"skill_names,omitempty"`
}

var capabilityName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.:-]{0,127}$`)

func (cfg Config) ValidateCapabilities() error {
	seen := map[[5]string]bool{}
	for _, r := range cfg.Capabilities {
		key := [5]string{r.Root, r.Group, r.Agent, r.Workflow, r.Node}
		if seen[key] || (r.Root != "") != (r.Group != "" || r.Workflow != "") || (r.Workflow != "") != (r.Node != "") || (r.Group != "" && r.Workflow != "") ||
			(r.Agent != "" && workspaceCommand(r.Agent) != r.Agent) || (r.Workspace != "" && (r.Agent != "" || r.Workflow != "")) ||
			!slices.Contains([]string{"", "read", "metadata", "off"}, r.Workspace) ||
			!slices.Contains([]string{"", "default", "only"}, r.MCP) ||
			!slices.Contains([]string{"", "default", "only", "except", "off"}, r.Skills) {
			return errors.New("无效或重复的智能体能力配置")
		}
		seen[key] = true
		names := slices.Concat(r.Servers, r.SkillNames)
		for server, tools := range r.Tools {
			if r.Agent != "codex" || r.MCP != "only" || !slices.Contains(r.Servers, server) || len(tools) == 0 {
				return errors.New("工具白名单需要指定 Codex MCP 服务")
			}
			names = append(names, tools...)
		}
		for _, name := range names {
			if !capabilityName.MatchString(name) {
				return fmt.Errorf("无效的 MCP 或 Skill 名称 %q", name)
			}
		}
	}
	return nil
}

func (cfg Config) capabilitiesFor(root, group, agent, workflow, node string) CapabilityRule {
	var out CapabilityRule
	// global < CLI < group < group CLI < workflow node
	var levels [5]*CapabilityRule
	for i := range cfg.Capabilities {
		r := &cfg.Capabilities[i]
		if r.Agent != "" && r.Agent != agent || r.Root != "" && r.Root != root || r.Group != "" && r.Group != group ||
			r.Workflow != "" && (r.Workflow != workflow || r.Node != node) {
			continue
		}
		level := 0
		if r.Agent != "" {
			level++
		}
		if r.Group != "" {
			level += 2
		}
		if r.Workflow != "" {
			level = 4
		}
		levels[level] = r
	}
	for _, r := range levels {
		if r == nil {
			continue
		}
		if r.Workspace != "" {
			out.Workspace = r.Workspace
		}
		if r.MCP != "" {
			out.MCP, out.Servers, out.Tools = r.MCP, r.Servers, r.Tools
		}
		if r.Skills != "" {
			out.Skills, out.SkillNames = r.Skills, r.SkillNames
		}
	}
	return out
}

// A shell may launch any supported CLI later. Only send resolved names and
// modes for this scope, never other groups, paths or MCP connection details.
func (cfg Config) launchRules(root, group, workflow, node, command string) (string, error) {
	if len(cfg.Capabilities) == 0 {
		return "", nil
	}
	if err := cfg.ValidateCapabilities(); err != nil {
		return "", err
	}
	rules := map[string]CapabilityRule{}
	for _, name := range []string{"codex", "claude", "agy"} {
		if group == "" && workspaceCommand(command) != name {
			continue
		}
		r := cfg.capabilitiesFor(root, group, name, workflow, node)
		if group == "" {
			r.Workspace = ""
		}
		if name == "agy" {
			r.Skills, r.SkillNames = "", nil
		}
		if r.MCP == "default" {
			r.MCP = ""
		}
		if r.Skills == "default" {
			r.Skills = ""
		}
		if r.Workspace != "" || r.MCP != "" || r.Skills != "" {
			rules[name] = r
		}
	}
	if len(rules) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(rules)
	if len(raw) > 24000 {
		return "", errors.New("智能体能力配置过长")
	}
	return string(raw), err
}

type CapabilityCatalog struct {
	Servers []string `json:"servers"`
	Skills  []string `json:"skills"`
}

func DiscoverCapabilities(ctx context.Context, kind, root string) (map[string]CapabilityCatalog, error) {
	return DiscoverCapabilitiesForMachine(ctx, kind, root, "")
}

func DiscoverCapabilitiesForMachine(ctx context.Context, kind, root, machine string) (map[string]CapabilityCatalog, error) {
	if kind != "mcp" && kind != "skill" {
		return nil, errors.New("请选择 MCP 或 Skill")
	}
	catalog, err := discoverHostCapabilitiesForMachine(ctx, kind, root, machine)
	if err == nil {
		return catalog, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if machine != "" {
		return nil, fmt.Errorf("无法获取远端机器配置，请先连接该机器的 wuwei-hostd: %w", err)
	}
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python.exe"
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// Use the same discovery code as the launcher. No server or skill is executed.
	cmd := exec.CommandContext(ctx, python, "-I", "-X", "utf8", "-c", "__file__='wuwei_cli.py'\n"+workspaceCLI, "--catalog", kind)
	if kind == "skill" {
		cmd.Dir = root
	}
	raw, err := cmd.Output()
	if err != nil {
		return nil, errors.New("无法读取本机配置，请检查 Python 和 CLI 配置文件")
	}
	var result map[string]CapabilityCatalog
	if json.Unmarshal(raw, &result) != nil {
		return nil, errors.New("无法解析智能体工具列表")
	}
	return result, nil
}
