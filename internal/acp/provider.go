package acp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	ProviderGemini = "gemini"
	ProviderCodex  = "codex"
)

// Proxy reports the effective proxy that will be injected into ACP subprocesses.
func (m *Manager) Proxy() ProxyInfo {
	return resolveProxy(os.Environ(), m.config().Proxy)
}

// Providers returns detection status and launch commands for built-in ACP providers.
func (m *Manager) Providers() []ProviderInfo {
	cfg := m.config()
	pathEnv := enrichedPath(os.Getenv("PATH"))
	return []ProviderInfo{
		resolveProvider(ProviderGemini, "Gemini CLI", cfg.Providers[ProviderGemini], pathEnv),
		resolveProvider(ProviderCodex, "Codex", cfg.Providers[ProviderCodex], pathEnv),
	}
}

func resolveProvider(id, name string, custom ProviderConfig, pathEnv string) ProviderInfo {
	info := ProviderInfo{
		ID:            id,
		Name:          name,
		CustomCommand: strings.TrimSpace(custom.Command),
		CustomArgs:    slices.Clone(custom.Args),
	}
	if id == ProviderGemini {
		info.InstallHint = "npm i -g @google/gemini-cli"
	} else {
		info.InstallHint = "npm i -g @agentclientprotocol/codex-acp"
	}

	if info.CustomCommand != "" {
		resolved, ok := lookPathIn(info.CustomCommand, pathEnv)
		info.Command = info.CustomCommand
		if ok {
			info.Command = resolved
			info.Available = true
			info.Detail = "使用自定义命令"
		} else {
			info.Detail = "未找到自定义命令: " + info.CustomCommand
		}
		info.Args = slices.Clone(custom.Args)
		return info
	}

	switch id {
	case ProviderGemini:
		if bin, ok := lookPathIn("gemini", pathEnv); ok {
			info.Available = true
			info.Command = bin
			info.Args = []string{"--acp"}
			info.Detail = "已检测到本机 gemini"
			return info
		}
		if bin, ok := lookPathIn("agy", pathEnv); ok {
			info.Available = true
			info.Command = bin
			info.Args = []string{"acp"}
			info.Detail = "已检测到本机 agy (Gemini / Antigravity ACP)"
			return info
		}
		if npx, ok := lookPathIn("npx", pathEnv); ok {
			info.Available = true
			info.Command = npx
			info.Args = []string{"-y", "@google/gemini-cli", "--acp"}
			info.ResolvedViaNPX = true
			info.Detail = "将通过 npx 按需启动 @google/gemini-cli"
			return info
		}
		info.Command = "gemini"
		info.Args = []string{"--acp"}
		info.Detail = "未检测到 gemini、agy 或 npx"
		return info

	case ProviderCodex:
		if bin, ok := lookPathIn("codex-acp", pathEnv); ok {
			info.Available = true
			info.Command = bin
			info.Args = []string{}
			info.Detail = "已检测到本机 codex-acp"
			return info
		}
		if npx, ok := lookPathIn("npx", pathEnv); ok {
			info.Available = true
			info.Command = npx
			info.Args = []string{"-y", "@agentclientprotocol/codex-acp"}
			info.ResolvedViaNPX = true
			info.Detail = "将通过 npx 按需启动 @agentclientprotocol/codex-acp"
			return info
		}
		info.Command = "codex-acp"
		info.Args = []string{}
		info.Detail = "未检测到 codex-acp 或 npx"
		return info
	}
	return info
}

func enrichedPath(current string) string {
	if runtime.GOOS == "windows" {
		return current
	}
	home, _ := os.UserHomeDir()
	var extras []string
	if home != "" {
		extras = append(extras,
			filepath.Join(home, ".local", "share", "mise", "shims"),
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, "go", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
		)
	}
	extras = append(extras, "/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/bin", "/bin")

	seen := make(map[string]bool)
	var parts []string
	for _, dir := range append(filepath.SplitList(current), extras...) {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		parts = append(parts, dir)
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

func withPath(environ []string, pathVal string) []string {
	out := make([]string, 0, len(environ)+1)
	replaced := false
	for _, entry := range environ {
		if strings.HasPrefix(entry, "PATH=") {
			out = append(out, "PATH="+pathVal)
			replaced = true
		} else {
			out = append(out, entry)
		}
	}
	if !replaced {
		out = append(out, "PATH="+pathVal)
	}
	return out
}

// resolveProxy determines the effective proxy for ACP subprocesses in order:
// 1. Explicit proxy configured in Leaf settings (cfg.Proxy)
// 2. Existing HTTP_PROXY / HTTPS_PROXY / ALL_PROXY environment variables
// 3. macOS System Proxy via /usr/sbin/scutil --proxy
func resolveProxy(environ []string, custom string) ProxyInfo {
	custom = strings.TrimSpace(custom)
	if custom != "" {
		if !strings.Contains(custom, "://") {
			custom = "http://" + custom
		}
		info := ProxyInfo{
			Active:  true,
			Source:  "custom",
			NoProxy: "127.0.0.1,localhost,::1",
		}
		if strings.HasPrefix(strings.ToLower(custom), "socks") {
			info.SOCKS = custom
		} else {
			info.HTTP = custom
			info.HTTPS = custom
		}
		info.Summary = "自定义代理 · " + custom
		return info
	}

	getEnv := func(keys ...string) string {
		for _, k := range keys {
			prefix := k + "="
			for _, entry := range environ {
				if strings.HasPrefix(entry, prefix) {
					if v := strings.TrimSpace(entry[len(prefix):]); v != "" {
						return v
					}
				}
			}
		}
		return ""
	}
	envHTTP := getEnv("HTTP_PROXY", "http_proxy")
	envHTTPS := getEnv("HTTPS_PROXY", "https_proxy")
	envAll := getEnv("ALL_PROXY", "all_proxy")
	envNo := getEnv("NO_PROXY", "no_proxy")
	if envHTTP != "" || envHTTPS != "" || envAll != "" {
		primary := firstNonEmpty(envHTTPS, envHTTP, envAll)
		return ProxyInfo{
			Active:  true,
			Source:  "env",
			HTTP:    firstNonEmpty(envHTTP, envHTTPS),
			HTTPS:   firstNonEmpty(envHTTPS, envHTTP),
			SOCKS:   envAll,
			NoProxy: firstNonEmpty(envNo, "127.0.0.1,localhost,::1"),
			Summary: "环境变量代理 · " + primary,
		}
	}

	if runtime.GOOS == "darwin" {
		scutil := "/usr/sbin/scutil"
		if _, err := os.Stat(scutil); err != nil {
			scutil = "scutil"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if raw, err := exec.CommandContext(ctx, scutil, "--proxy").Output(); err == nil {
			httpProxy, httpsProxy, socksProxy, exceptions := parseMacSystemProxy(string(raw))
			if httpProxy != "" || httpsProxy != "" || socksProxy != "" {
				primary := firstNonEmpty(httpsProxy, httpProxy, socksProxy)
				noProxy := mergeNoProxy(exceptions)
				return ProxyInfo{
					Active:  true,
					Source:  "system",
					HTTP:    firstNonEmpty(httpProxy, httpsProxy),
					HTTPS:   firstNonEmpty(httpsProxy, httpProxy),
					SOCKS:   socksProxy,
					NoProxy: noProxy,
					Summary: "已识别系统代理 · " + primary,
				}
			}
		}
	}

	return ProxyInfo{
		Active:  false,
		Source:  "none",
		Summary: "未检测到代理（直连）",
	}
}

// applyProxy injects proxy environment variables recognized by Go, Rust/Codex,
// Node.js 24 fetch (NODE_USE_ENV_PROXY), npm/npx, and curl/gRPC.
func applyProxy(environ []string, info ProxyInfo) []string {
	if !info.Active {
		return environ
	}
	set := func(env []string, key, val string) []string {
		if val == "" {
			return env
		}
		prefix := key + "="
		for i, entry := range env {
			if strings.HasPrefix(entry, prefix) {
				env[i] = prefix + val
				return env
			}
		}
		return append(env, prefix+val)
	}
	out := slices.Clone(environ)
	httpVal := firstNonEmpty(info.HTTP, info.HTTPS)
	httpsVal := firstNonEmpty(info.HTTPS, info.HTTP)
	allVal := firstNonEmpty(info.SOCKS, httpsVal, httpVal)

	out = set(out, "HTTP_PROXY", httpVal)
	out = set(out, "http_proxy", httpVal)
	out = set(out, "HTTPS_PROXY", httpsVal)
	out = set(out, "https_proxy", httpsVal)
	out = set(out, "ALL_PROXY", allVal)
	out = set(out, "all_proxy", allVal)
	out = set(out, "NO_PROXY", firstNonEmpty(info.NoProxy, "127.0.0.1,localhost,::1"))
	out = set(out, "no_proxy", firstNonEmpty(info.NoProxy, "127.0.0.1,localhost,::1"))
	// Node 24's built-in fetch/undici only honors HTTP(S)_PROXY when enabled.
	out = set(out, "NODE_USE_ENV_PROXY", "1")
	// Ensure npm / npx honor the proxy even without ~/.npmrc settings.
	out = set(out, "npm_config_proxy", httpVal)
	out = set(out, "npm_config_https_proxy", httpsVal)
	return out
}

func parseMacSystemProxy(text string) (httpURL, httpsURL, socksURL string, exceptions []string) {
	vals := make(map[string]string)
	inExceptions := false
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "ExceptionsList") {
			inExceptions = true
			continue
		}
		if inExceptions {
			if trimmed == "}" {
				inExceptions = false
				continue
			}
			if _, val, ok := strings.Cut(trimmed, ":"); ok {
				if v := strings.TrimSpace(val); v != "" && v != "<local>" {
					exceptions = append(exceptions, v)
				}
			}
			continue
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		k := strings.TrimSpace(key)
		v := strings.TrimSpace(val)
		if k != "" && v != "" {
			vals[k] = v
		}
	}
	if vals["HTTPEnable"] == "1" && vals["HTTPProxy"] != "" && vals["HTTPPort"] != "" {
		httpURL = "http://" + vals["HTTPProxy"] + ":" + vals["HTTPPort"]
	}
	if vals["HTTPSEnable"] == "1" && vals["HTTPSProxy"] != "" && vals["HTTPSPort"] != "" {
		httpsURL = "http://" + vals["HTTPSProxy"] + ":" + vals["HTTPSPort"]
	}
	if vals["SOCKSEnable"] == "1" && vals["SOCKSProxy"] != "" && vals["SOCKSPort"] != "" {
		socksURL = "socks5://" + vals["SOCKSProxy"] + ":" + vals["SOCKSPort"]
	}
	return httpURL, httpsURL, socksURL, exceptions
}

func mergeNoProxy(exceptions []string) string {
	seen := make(map[string]bool)
	var out []string
	for _, item := range append([]string{"127.0.0.1", "localhost", "::1"}, exceptions...) {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return strings.Join(out, ",")
}

func lookPathIn(file, pathEnv string) (string, bool) {
	if strings.ContainsRune(file, os.PathSeparator) || (runtime.GOOS == "windows" && strings.ContainsRune(file, '/')) {
		if info, err := os.Stat(file); err == nil && !info.IsDir() {
			return file, true
		}
		return "", false
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, file)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && (runtime.GOOS == "windows" || info.Mode()&0111 != 0) {
			return candidate, true
		}
	}
	if resolved, err := exec.LookPath(file); err == nil {
		return resolved, true
	}
	return "", false
}
