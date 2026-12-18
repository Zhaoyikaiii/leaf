package acp

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wuwei.local/app/internal/mcptools"
)

type rpcResponse struct {
	result json.RawMessage
	err    error
}

type requestHandler func(context.Context, string, json.RawMessage) (any, *rpcError)

type connection struct {
	cmd                       *exec.Cmd
	stdin                     io.WriteCloser
	stdout, stderr            io.ReadCloser
	writeMu, pendingMu, errMu sync.Mutex
	nextID                    atomic.Int64
	pending                   map[string]chan rpcResponse
	stderrBuf                 []string
	onNotification            func(string, json.RawMessage)
	bindRequest               func() requestHandler
	ctx                       context.Context
	cancel                    context.CancelFunc
	done                      chan struct{}
	exit                      error
}

func startConnection(parent context.Context, command string, args []string, cwd string, env []string, onNote func(string, json.RawMessage), bindReq func() requestHandler) (*connection, error) {
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir, cmd.Env = cwd, env
	stdin, err := cmd.StdinPipe()
	var stdout, stderr io.ReadCloser
	if err == nil {
		stdout, err = cmd.StdoutPipe()
	}
	if err == nil {
		stderr, err = cmd.StderrPipe()
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, fmt.Errorf("启动 ACP 进程失败 (%s): %w", command, err)
	}
	c := &connection{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr, pending: make(map[string]chan rpcResponse),
		onNotification: onNote, bindRequest: bindReq, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	context.AfterFunc(ctx, func() { _ = stdin.Close(); _ = stdout.Close(); _ = stderr.Close() })
	go func() {
		sc := bufio.NewScanner(c.stderr)
		for sc.Scan() {
			if t := strings.TrimSpace(sc.Text()); t != "" {
				c.errMu.Lock()
				c.stderrBuf = append(c.stderrBuf[max(0, len(c.stderrBuf)-24):], t)
				c.errMu.Unlock()
			}
		}
	}()
	go func() {
		defer func() {
			c.cancel()
			werr := cmp.Or(c.cmd.Wait(), c.ctx.Err())
			c.errMu.Lock()
			c.exit = werr
			c.errMu.Unlock()
			cerr := c.closedError(werr)
			c.pendingMu.Lock()
			for k, ch := range c.pending {
				delete(c.pending, k)
				ch <- rpcResponse{err: cerr}
			}
			c.pendingMu.Unlock()
			close(c.done)
		}()
		r := bufio.NewReaderSize(c.stdout, 64*1024)
		for {
			line, err := r.ReadBytes('\n')
			if t := bytes.TrimSpace(line); len(t) > 0 && t[0] == '{' {
				c.dispatchLine(t)
			}
			if err != nil {
				return
			}
		}
	}()
	return c, nil
}

func (c *connection) stderrTail() string {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return strings.Join(c.stderrBuf[max(0, len(c.stderrBuf)-6):], "\n")
}

func (c *connection) exitError() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.exit
}

func (c *connection) closedError(werr error) error {
	tail := c.stderrTail()
	if werr != nil && !errors.Is(werr, context.Canceled) {
		if tail != "" {
			return fmt.Errorf("ACP 进程已退出 (%v): %s", werr, tail)
		}
		return fmt.Errorf("ACP 进程已退出: %w", werr)
	}
	if tail != "" {
		return fmt.Errorf("ACP 连接已关闭: %s", tail)
	}
	return errors.New("ACP 连接已关闭")
}

func (c *connection) dispatchLine(line []byte) {
	var msg rpcMessage
	if json.Unmarshal(line, &msg) != nil {
		return
	}
	switch {
	case msg.Method == "" && len(msg.ID) > 0:
		key := canonicalID(msg.ID)
		c.pendingMu.Lock()
		ch := c.pending[key]
		delete(c.pending, key)
		c.pendingMu.Unlock()
		if ch != nil {
			if msg.Error != nil {
				ch <- rpcResponse{err: msg.Error}
			} else {
				ch <- rpcResponse{result: msg.Result}
			}
		}
	case msg.Method != "" && len(msg.ID) == 0:
		if c.onNotification != nil {
			c.onNotification(msg.Method, msg.Params)
		}
	case msg.Method != "" && len(msg.ID) > 0:
		id, method, params := slices.Clone(msg.ID), msg.Method, slices.Clone(msg.Params)
		handle := c.bindRequest()
		go func() {
			if res, rpcErr := handle(c.ctx, method, params); rpcErr != nil {
				_ = c.writeUntil(nil, rpcMessage{JSONRPC: "2.0", ID: id, Error: rpcErr})
			} else if raw, err := json.Marshal(res); err == nil {
				_ = c.writeUntil(nil, rpcMessage{JSONRPC: "2.0", ID: id, Result: raw})
			}
		}()
	}
}

func (c *connection) call(ctx context.Context, method string, params, dst any) error {
	return c.callSent(ctx, method, params, dst, nil)
}

func (c *connection) callSent(ctx context.Context, method string, params, dst any, sent chan<- struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	idRaw := json.RawMessage(strconv.FormatInt(c.nextID.Add(1), 10))
	key := canonicalID(idRaw)
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	ch := make(chan rpcResponse, 1)
	c.pendingMu.Lock()
	select {
	case <-c.done:
		c.pendingMu.Unlock()
		return c.closedError(c.exitError())
	default:
		c.pending[key] = ch
	}
	c.pendingMu.Unlock()
	if err := c.writeUntil(nil, rpcMessage{JSONRPC: "2.0", ID: idRaw, Method: method, Params: rawParams}); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		return err
	}
	if sent != nil {
		close(sent)
	}
	select {
	case resp := <-ch:
		if resp.err != nil {
			return resp.err
		}
		if dst != nil && len(resp.result) > 0 && json.Unmarshal(resp.result, dst) != nil {
			return fmt.Errorf("解析 %s 响应失败", method)
		}
		return nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		return ctx.Err()
	case <-c.done:
		return c.closedError(c.exitError())
	}
}

func (c *connection) notifyUntil(done <-chan struct{}, method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.writeUntil(done, rpcMessage{JSONRPC: "2.0", Method: method, Params: raw})
}

func (c *connection) writeUntil(done <-chan struct{}, msg rpcMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-done:
		return nil
	default:
		_, err = c.stdin.Write(append(data, '\n'))
		return err
	}
}

func canonicalID(raw json.RawMessage) string {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(t, &s) == nil {
		return "s:" + s
	}
	return "n:" + string(t)
}

func resolveProvider(id, name string, custom ProviderConfig, pathEnv string) ProviderInfo {
	hint := "npm i -g @agentclientprotocol/codex-acp"
	if id == ProviderGemini {
		hint = "npm i -g @google/gemini-cli"
	}
	info := ProviderInfo{ID: id, Name: name, Runtime: "acp", InstallHint: hint, CustomCommand: strings.TrimSpace(custom.Command), CustomArgs: slices.Clone(custom.Args)}
	if info.CustomCommand != "" {
		info.Command, info.Args = info.CustomCommand, slices.Clone(custom.Args)
		if bin, ok := lookPathIn(info.CustomCommand, pathEnv); ok {
			info.Command, info.Available, info.Detail = bin, true, "使用自定义命令"
		} else {
			info.Detail = "未找到自定义命令: " + info.CustomCommand
		}
		return info
	}
	type cand struct {
		bin  string
		args []string
		npx  bool
		desc string
	}
	var cands []cand
	if id == ProviderGemini {
		cands = []cand{{"gemini", []string{"--acp"}, false, "已检测到本机 gemini"}, {"agy", []string{"acp"}, false, "已检测到本机 agy (Gemini / Antigravity ACP)"}, {"npx", []string{"-y", "@google/gemini-cli", "--acp"}, true, "将通过 npx 按需启动 @google/gemini-cli"}}
		info.Command, info.Args, info.Detail = "gemini", []string{"--acp"}, "未检测到 gemini、agy 或 npx"
	} else {
		cands = []cand{{"codex-acp", []string{}, false, "已检测到本机 codex-acp"}, {"npx", []string{"-y", "@agentclientprotocol/codex-acp"}, true, "将通过 npx 按需启动 @agentclientprotocol/codex-acp"}}
		info.Command, info.Args, info.Detail = "codex-acp", []string{}, "未检测到 codex-acp 或 npx"
	}
	for _, c := range cands {
		if bin, ok := lookPathIn(c.bin, pathEnv); ok {
			info.Available, info.Command, info.Args, info.ResolvedViaNPX, info.Detail = true, bin, c.args, c.npx, c.desc
			break
		}
	}
	return info
}

func enrichedPath(current string) string {
	if runtime.GOOS == "windows" {
		return current
	}
	extras := []string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/bin", "/bin"}
	if home, _ := os.UserHomeDir(); home != "" {
		var homeDirs []string
		for _, sub := range []string{".local/share/mise/shims", ".local/bin", ".volta/bin", ".bun/bin", ".cargo/bin", "go/bin", ".npm-global/bin"} {
			homeDirs = append(homeDirs, filepath.Join(home, filepath.FromSlash(sub)))
		}
		extras = append(homeDirs, extras...)
	}
	seen, parts := map[string]bool{}, []string{}
	for _, d := range append(filepath.SplitList(current), extras...) {
		if d != "" && !seen[d] {
			seen[d], parts = true, append(parts, d)
		}
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

// codex-acp normally starts its own bundled Codex. Scope overrides to this
// adapter process, leaving the desktop, shell and other providers unchanged.
func codexEnvironment(env []string, cfg ProviderConfig, pathEnv string) ([]string, error) {
	if strings.ContainsAny(cfg.ModelProvider, "\x00\r\n") {
		return nil, errors.New("Codex 模型提供商包含不支持的字符")
	}
	env = slices.Clone(env)
	set := func(key, value string) {
		found := false
		out := env[:0]
		for _, entry := range env {
			name, _, ok := strings.Cut(entry, "=")
			if ok && (name == key || runtime.GOOS == "windows" && strings.EqualFold(name, key)) {
				if found {
					continue
				}
				entry, found = key+"="+value, true
			}
			out = append(out, entry)
		}
		if !found {
			out = append(out, key+"="+value)
		}
		env = out
	}
	if cfg.SystemCodex {
		var path string
		if runtime.GOOS == "windows" {
			path, _ = exec.LookPath("codex")
			if strings.ContainsAny(path, "\"%\r\n") {
				return nil, errors.New("系统 Codex 路径包含不支持的字符")
			}
		} else {
			path, _ = lookPathIn("codex", pathEnv)
		}
		if !filepath.IsAbs(path) {
			return nil, errors.New("未找到系统 Codex CLI，请检查 PATH 或在 AI 设置中改用适配器自带的 Codex")
		}
		set("CODEX_PATH", path)
	}
	if provider := strings.TrimSpace(cfg.ModelProvider); provider != "" {
		set("MODEL_PROVIDER", provider)
	}
	return env, nil
}

func withPath(environ []string, pathVal string) []string {
	out, ok := slices.Clone(environ), false
	for i, e := range out {
		if strings.HasPrefix(e, "PATH=") {
			out[i], ok = "PATH="+pathVal, true
		}
	}
	if !ok {
		out = append(out, "PATH="+pathVal)
	}
	return out
}

func resolveProxy(environ []string, custom string) ProxyInfo {
	const defNo = "127.0.0.1,localhost,::1"
	if custom = strings.TrimSpace(custom); custom != "" {
		if !strings.Contains(custom, "://") {
			custom = "http://" + custom
		}
		info := ProxyInfo{Active: true, Source: "custom", NoProxy: defNo, Summary: "自定义代理 · " + custom}
		if strings.HasPrefix(strings.ToLower(custom), "socks") {
			info.SOCKS = custom
		} else {
			info.HTTP, info.HTTPS = custom, custom
		}
		return info
	}
	getEnv := func(keys ...string) string {
		for _, k := range keys {
			for _, e := range environ {
				if v, ok := strings.CutPrefix(e, k+"="); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
		}
		return ""
	}
	if eh, ehs, ea := getEnv("HTTP_PROXY", "http_proxy"), getEnv("HTTPS_PROXY", "https_proxy"), getEnv("ALL_PROXY", "all_proxy"); eh != "" || ehs != "" || ea != "" {
		return ProxyInfo{Active: true, Source: "env", HTTP: firstNonEmpty(eh, ehs), HTTPS: firstNonEmpty(ehs, eh), SOCKS: ea, NoProxy: firstNonEmpty(getEnv("NO_PROXY", "no_proxy"), defNo), Summary: "环境变量代理 · " + firstNonEmpty(ehs, eh, ea)}
	}
	if runtime.GOOS == "darwin" {
		scutil := "/usr/sbin/scutil"
		if _, err := os.Stat(scutil); err != nil {
			scutil = "scutil"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if raw, err := exec.CommandContext(ctx, scutil, "--proxy").Output(); err == nil {
			if hp, hsp, sp, exc := parseMacSystemProxy(string(raw)); hp != "" || hsp != "" || sp != "" {
				return ProxyInfo{Active: true, Source: "system", HTTP: firstNonEmpty(hp, hsp), HTTPS: firstNonEmpty(hsp, hp), SOCKS: sp, NoProxy: mergeNoProxy(exc), Summary: "已识别系统代理 · " + firstNonEmpty(hsp, hp, sp)}
			}
		}
	}
	return ProxyInfo{Source: "none", Summary: "未检测到代理（直连）"}
}

func applyProxy(environ []string, info ProxyInfo) []string {
	if !info.Active {
		return environ
	}
	out := slices.Clone(environ)
	hv, hsv := firstNonEmpty(info.HTTP, info.HTTPS), firstNonEmpty(info.HTTPS, info.HTTP)
	av, np := firstNonEmpty(info.SOCKS, hsv, hv), firstNonEmpty(info.NoProxy, "127.0.0.1,localhost,::1")
	for _, kv := range [][2]string{{"HTTP_PROXY", hv}, {"http_proxy", hv}, {"HTTPS_PROXY", hsv}, {"https_proxy", hsv}, {"ALL_PROXY", av}, {"all_proxy", av}, {"NO_PROXY", np}, {"no_proxy", np}, {"NODE_USE_ENV_PROXY", "1"}, {"npm_config_proxy", hv}, {"npm_config_https_proxy", hsv}} {
		if kv[1] == "" {
			continue
		}
		idx := slices.IndexFunc(out, func(e string) bool { return strings.HasPrefix(e, kv[0]+"=") })
		if idx >= 0 {
			out[idx] = kv[0] + "=" + kv[1]
		} else {
			out = append(out, kv[0]+"="+kv[1])
		}
	}
	return out
}

func parseMacSystemProxy(text string) (httpURL, httpsURL, socksURL string, exceptions []string) {
	vals, inExc := map[string]string{}, false
	for line := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "ExceptionsList"):
			inExc = true
		case inExc && t == "}":
			inExc = false
		case inExc:
			if _, val, ok := strings.Cut(t, ":"); ok {
				if v := strings.TrimSpace(val); v != "" && v != "<local>" {
					exceptions = append(exceptions, v)
				}
			}
		default:
			if k, v, ok := strings.Cut(t, ":"); ok && strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				vals[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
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
	return
}

func mergeNoProxy(exceptions []string) string {
	seen, out := map[string]bool{}, []string{}
	for _, it := range append([]string{"127.0.0.1", "localhost", "::1"}, exceptions...) {
		if it = strings.TrimSpace(it); it != "" && !seen[it] {
			seen[it], out = true, append(out, it)
		}
	}
	return strings.Join(out, ",")
}

func lookPathIn(file, pathEnv string) (string, bool) {
	if strings.ContainsRune(file, os.PathSeparator) || (runtime.GOOS == "windows" && strings.ContainsRune(file, '/')) {
		info, err := os.Stat(file)
		return file, err == nil && !info.IsDir()
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir != "" {
			c := filepath.Join(dir, file)
			if info, err := os.Stat(c); err == nil && !info.IsDir() && (runtime.GOOS == "windows" || info.Mode()&0111 != 0) {
				return c, true
			}
		}
	}
	r, err := exec.LookPath(file)
	return r, err == nil
}

func buildPromptText(userText, vaultRoot, mcpHint string, firstTurn, sendContext bool, activeNote string, openNotes []string) string {
	var b strings.Builder
	writeCtx := func() {
		if activeNote == "" {
			b.WriteString("No focused note on canvas.\n")
		} else {
			b.WriteString("Currently focused note on canvas: " + activeNote + "\n")
		}
		if len(openNotes) == 0 {
			b.WriteString("No open notes in current workspace group.\n")
		} else {
			b.WriteString("Open notes in current workspace group: " + strings.Join(openNotes[:min(len(openNotes), 12)], ", ") + "\n")
		}
	}
	if firstTurn {
		b.WriteString("<wuwei-workspace>\nYou are collaborating inside Wuwei, an AI-native Markdown knowledge base.\nVault root: " + vaultRoot + "\nIMPORTANT: Always use the Wuwei tools (" + mcptools.Summary() + ") for reading, searching, creating, editing, moving, and validating notes. Call `describe_schema` before your first write or schema-aware query. Do NOT bypass Wuwei with raw filesystem edits.\n")
		if mcpHint != "" {
			b.WriteString(mcpHint + "\n")
		}
		if sendContext {
			writeCtx()
		}
		b.WriteString("</wuwei-workspace>\n\n")
	} else if sendContext {
		b.WriteString("<wuwei-canvas-context>\n")
		writeCtx()
		b.WriteString("</wuwei-canvas-context>\n\n")
	}
	b.WriteString(userText)
	return b.String()
}

func extractContentText(raw json.RawMessage) string {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return ""
	}
	type node struct {
		Text    string                 `json:"text"`
		Content *struct{ Text string } `json:"content"`
	}
	var list []node
	if t[0] == '[' {
		_ = json.Unmarshal(raw, &list)
	} else {
		var n node
		if json.Unmarshal(raw, &n) == nil {
			list = []node{n}
		}
	}
	var parts []string
	for _, it := range list {
		if it.Text != "" {
			parts = append(parts, it.Text)
		} else if it.Content != nil && it.Content.Text != "" {
			parts = append(parts, it.Content.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func compactJSON(raw json.RawMessage, maxLen int) string {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" || t == "{}" || t == "[]" {
		return ""
	}
	var v any
	if json.Unmarshal(raw, &v) == nil {
		if p, err := json.Marshal(v); err == nil {
			t = string(p)
		}
	}
	if len(t) <= maxLen {
		return t
	}
	return t[:maxLen] + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
