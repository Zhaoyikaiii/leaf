package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Query only the built-in catalog commands. This never starts a conversation or
// passes a vault prompt or MCP credentials to the CLI.
func (m *Manager) HerdrModels(ctx context.Context, provider string) ([]ModelChoice, error) {
	var args []string
	switch provider {
	case "herdr:agy":
		args = []string{"models"}
	case "herdr:codex":
		args = []string{"debug", "models"}
	default:
		return nil, errors.New("该智能体不支持列出模型")
	}
	for _, p := range m.Providers() {
		if p.ID != provider || !p.Available {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		client, err := m.herdrClient(ctx)
		if err != nil {
			return nil, err
		}
		params := map[string]any{"argv": append([]string{p.Command}, args...), "timeout": 15}
		var result herdrExecResult
		if err := client.call(ctx, "machine.exec", params, &result); err != nil {
			return nil, err
		}
		raw, err := result.reply()
		if err != nil {
			return nil, err
		}
		return parseHerdrModels(provider, raw)
	}
	return nil, errors.New("Herdr 智能体不可用")
}

var herdrModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/+-]{0,127}$`)

func parseHerdrModels(provider, raw string) ([]ModelChoice, error) {
	var models []ModelChoice
	seen := make(map[string]bool)
	add := func(id, name string) {
		if !herdrModelID.MatchString(id) || seen[id] {
			return
		}
		seen[id] = true
		models = append(models, ModelChoice{ID: id, Name: firstNonEmpty(strings.TrimSpace(name), id)})
	}
	if provider == "herdr:codex" {
		var catalog struct {
			Models []struct {
				Slug        string
				DisplayName string `json:"display_name"`
				Visibility  string
			}
		}
		if err := json.Unmarshal([]byte(raw), &catalog); err != nil {
			return nil, err
		}
		for _, item := range catalog.Models {
			if item.Visibility == "list" || item.Visibility == "" {
				add(item.Slug, item.DisplayName)
			}
		}
	} else {
		for _, line := range strings.Split(raw, "\n") {
			if id, rest, ok := strings.Cut(line, "\t"); ok {
				name, _, _ := strings.Cut(rest, "\t")
				add(id, name)
			}
		}
	}
	if len(models) == 0 {
		return nil, errors.New("智能体未提供可选模型")
	}
	return models, nil
}

// On Windows npm installs a Unix shell script alongside the executable shim.
func herdrAgentPath(target, pathEnv string) (string, bool) {
	if runtime.GOOS == "windows" && filepath.Ext(target) == "" {
		if path, err := exec.LookPath(target); err == nil {
			return path, true
		}
		for _, ext := range []string{".exe", ".cmd", ".bat"} {
			if path, ok := lookPathIn(target+ext, pathEnv); ok {
				return path, true
			}
		}
		return "", false
	}
	return lookPathIn(target, pathEnv)
}

func herdrModelArgs(args []string, model string) ([]string, error) {
	out := slices.Clone(args)
	if model == "" {
		return out, nil
	}
	if !herdrModelID.MatchString(model) {
		return nil, errors.New("无效的 Herdr 模型 ID")
	}
	for i, arg := range out {
		if arg == "--" {
			return slices.Insert(out, i, "--model", model), nil
		}
		if arg == "-m" || arg == "--model" {
			if i+1 == len(out) || out[i+1] == "--" {
				return slices.Insert(out, i+1, model), nil
			}
			out[i+1] = model
			return out, nil
		}
		if strings.HasPrefix(arg, "--model=") {
			out[i] = "--model=" + model
			return out, nil
		}
	}
	return append(out, "--model", model), nil
}

type herdrExecResult struct {
	Code           *int
	Stdout, Stderr []byte
	TimedOut       bool `json:"timed_out"`
	Truncated      bool
}

func (r herdrExecResult) reply() (string, error) {
	// Keep the tab that marks an empty final display name in agy models.
	text := strings.Trim(stripTerminalControls(string(r.Stdout)), "\r\n")
	switch {
	case r.TimedOut:
		return "", errors.New("Herdr 请求超时")
	case r.Truncated:
		return "", errors.New("Herdr 输出超出限制，请缩小跟进范围")
	case r.Code == nil || *r.Code != 0:
		return "", errors.New(firstNonEmpty(strings.TrimSpace(StripTerminalANSI(string(r.Stderr))), text, "Herdr 智能体执行失败"))
	case strings.TrimSpace(text) == "":
		return "", errors.New("Herdr 智能体未返回内容")
	}
	return text, nil
}

func herdrTextParams(p ProviderInfo, root, model, text string) (map[string]any, error) {
	args, err := herdrModelArgs(p.Args, model)
	if err != nil {
		return nil, err
	}
	// Keep prompts off shell command lines, especially for Windows npm shims.
	var flags []string
	switch p.ID {
	case "herdr:codex":
		flags = []string{"exec", "--skip-git-repo-check", "--color", "never", "-"}
	case "herdr:claude":
		flags = []string{"--print"}
	case "herdr:gemini":
		flags = []string{"--prompt", "Follow the request provided on stdin."}
	case "herdr:agy":
		// Piped text selects print mode. An explicit --print takes an argv
		// value and disables stdin prompt handling, even for --print=.
		for _, arg := range p.Args {
			if arg == "--" {
				break
			}
			flag, _, _ := strings.Cut(arg, "=")
			if flag == "--print" || flag == "-p" {
				return nil, fmt.Errorf("herdr:agy 的 %s 参数与标准输入提示词不兼容", flag)
			}
		}
		flags = []string{"--disable-slash-commands"}
	default:
		return nil, fmt.Errorf("不支持的 Herdr 智能体 %s", p.ID)
	}
	i := slices.Index(args, "--")
	if i < 0 {
		i = len(args)
	}
	args = slices.Insert(args, i, flags...)
	return map[string]any{
		"cwd": root, "timeout": 600, "input": []byte(text),
		"argv": append([]string{p.Command}, args...),
	}, nil
}

// A workflow needs the original Markdown/JSON, not a rendered terminal screen.
// Each machine.exec gets its own connection so cancelling it cannot affect other terminals.
func (m *Manager) runHerdrText(s *cardSession, t *promptTurn, cfg Config, req PromptRequest) {
	m.mu.Lock()
	if m.retired || s.turn != t {
		m.mu.Unlock()
		return
	}
	ev := s.event("status")
	ev.Status, ev.Model = "running", req.Model
	m.mu.Unlock()
	m.emit(ev)

	reply, err := m.herdrText(t.ctx, cfg, s.vaultRoot, req)
	m.mu.Lock()
	if m.retired || m.sessions[s.cardID] != s || s.turn != t {
		m.mu.Unlock()
		return
	}
	done := s.event("turn_done")
	done.StopReason, done.Model = "end_turn", req.Model
	chunk := s.event("message_chunk")
	chunk.Text = reply
	if err != nil {
		done.Type, done.Error = "error", err.Error()
	}
	m.detachLocked(s)
	m.mu.Unlock()
	if err == nil {
		m.emit(chunk)
	}
	m.emit(done)
}

func (m *Manager) herdrText(ctx context.Context, cfg Config, root string, req PromptRequest) (string, error) {
	if m.isRetired() {
		return "", errHerdrRetired
	}
	pathEnv := enrichedPath(os.Getenv("PATH"))
	bin, ok := findHerdr(pathEnv)
	if !ok {
		return "", errors.New("未检测到 Herdr (hc)")
	}
	for _, p := range herdrProviders(bin, cfg, pathEnv) {
		if p.ID != req.Provider || !p.Available {
			continue
		}
		params, err := herdrTextParams(p, root, req.Model, req.Text)
		if err != nil {
			return "", err
		}
		launchEnv := m.herdrEnv(root)
		rules, err := cfg.launchRules(root, "", "", "", p.Command)
		if err != nil {
			return "", err
		}
		if rules != "" {
			launchEnv["WUWEI_CLI_MODE"] = "standalone"
			launchEnv["WUWEI_CLI_RULES"] = rules
			if err := configureWorkspaceCLI(params, launchEnv, true); err != nil {
				return "", err
			}
		}
		params["env"] = launchEnv
		// This dedicated connection bypasses herdrClient. Cover both the
		// handshake and machine.exec with retirement and turn cancellation.
		runCtx, stop := context.WithCancel(ctx)
		defer stop()
		unlink := context.AfterFunc(m.lifetime, stop)
		defer unlink()
		env := os.Environ()
		env = applyProxy(withPath(env, pathEnv), resolveProxy(env, cfg.Proxy))
		if m.isRetired() {
			return "", errHerdrRetired
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		dialCtx, cancel := context.WithTimeout(runCtx, 5*time.Second)
		defer cancel()
		client, err := dialHerdr(dialCtx, bin, env)
		if err != nil {
			return "", err
		}
		defer client.Close()
		if m.isRetired() {
			return "", errHerdrRetired
		}
		execCtx, cancelExec := context.WithTimeout(runCtx, 610*time.Second)
		defer cancelExec()
		stopClose := context.AfterFunc(execCtx, client.Close)
		defer stopClose()
		var result herdrExecResult
		if err := client.call(execCtx, "machine.exec", params, &result); err != nil {
			return "", err
		}
		text, err := result.reply()
		return strings.TrimSpace(text), err
	}
	return "", fmt.Errorf("Herdr 智能体不可用 · %s", req.Provider)
}
