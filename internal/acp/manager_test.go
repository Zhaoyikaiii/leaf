package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCodexAdapterOverrides(t *testing.T) {
	cfg := CleanConfig(Config{Providers: map[string]ProviderConfig{
		ProviderCodex:  {SystemCodex: true, ModelProvider: " local "},
		ProviderGemini: {SystemCodex: true, ModelProvider: "other"},
	}})
	if len(cfg.Providers) != 1 || cfg.Providers[ProviderCodex].ModelProvider != "local" {
		t.Fatalf("unexpected adapter settings: %#v", cfg)
	}
	dir := t.TempDir()
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".cmd"
	}
	bin := filepath.Join(dir, name)
	if err := os.WriteFile(bin, nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	base := []string{"PATH=" + dir}
	env, err := codexEnvironment(base, cfg.Providers[ProviderCodex], dir)
	if err != nil || !slices.Contains(env, "CODEX_PATH="+bin) || !slices.Contains(env, "MODEL_PROVIDER=local") {
		t.Fatalf("unexpected adapter environment: %v %v", env, err)
	}
	if got, err := codexEnvironment(base, ProviderConfig{}, dir); err != nil || !slices.Equal(got, base) {
		t.Fatalf("unexpected default adapter environment: %v %v", got, err)
	}
	existing := []string{"PATH=" + dir, "codex_path=lower", "CODEX_PATH=old", "KEEP=1", "MODEL_PROVIDER=old", "Model_Provider=mixed", "CODEX_PATH=duplicate", "MODEL_PROVIDER=duplicate"}
	want := []string{"PATH=" + dir, "CODEX_PATH=" + bin, "KEEP=1", "MODEL_PROVIDER=local"}
	if runtime.GOOS != "windows" {
		want = slices.Insert(want, 1, "codex_path=lower")
		want = append(want, "Model_Provider=mixed")
	}
	env, err = codexEnvironment(existing, cfg.Providers[ProviderCodex], dir)
	if err != nil || !slices.Equal(env, want) || existing[2] != "CODEX_PATH=old" {
		t.Fatalf("replacing adapter variables: got %v, want %v, error %v", env, want, err)
	}
	for _, provider := range []string{"x\x00y", "x\r", "\ny"} {
		if _, err := codexEnvironment(base, ProviderConfig{ModelProvider: provider}, dir); err == nil {
			t.Fatalf("accepted model provider %q", provider)
		}
	}
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	if _, err := codexEnvironment(base, cfg.Providers[ProviderCodex], empty); err == nil {
		t.Fatal("missing system Codex must not silently use the bundled version")
	}
}

func TestHelperACPServer(t *testing.T) {
	if os.Getenv("LEAF_TEST_ACP_SERVER") != "1" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	var writeMu sync.Mutex
	send := func(v any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = enc.Encode(v)
	}

	var mcpNames []string
	var mcpArgs []string
	var pendingMu sync.Mutex
	pending := map[string]chan json.RawMessage{}
	seq := 100
	var untilCancel json.RawMessage
	model := "fast"
	options := func() []any {
		choices := []any{
			map[string]string{"value": "fast", "name": "Fast"}, map[string]string{"value": "pro", "name": "Pro"},
			map[string]string{"value": "unavailable", "name": "Unavailable"},
		}
		if os.Getenv("LEAF_TEST_MODELS") == "grouped" {
			choices = []any{
				map[string]any{"group": "default", "name": "Default", "options": choices[:1]},
				map[string]any{"group": "other", "name": "Other", "options": choices[1:]},
			}
		}
		return []any{
			map[string]any{"id": "fast-mode", "currentValue": true},
			map[string]any{"id": "engine", "category": "model", "currentValue": model, "options": choices},
		}
	}

	for {
		line, err := reader.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			os.Exit(0)
		}
		var msg rpcMessage
		if json.Unmarshal(line, &msg) != nil {
			if err != nil {
				os.Exit(0)
			}
			continue
		}
		if msg.Method == "" && len(msg.ID) > 0 {
			key := canonicalID(msg.ID)
			pendingMu.Lock()
			ch := pending[key]
			delete(pending, key)
			pendingMu.Unlock()
			if ch != nil {
				ch <- msg.Result
			}
			continue
		}

		switch msg.Method {
		case "initialize":
			var p initializeParams
			_ = json.Unmarshal(msg.Params, &p)
			if p.ClientCapabilities.FS.WriteTextFile || p.ClientCapabilities.Terminal {
				send(map[string]any{
					"jsonrpc": "2.0", "id": msg.ID,
					"error": map[string]any{"code": -32000, "message": "fs/terminal must be disabled"},
				})
				continue
			}
			version := 1
			if os.Getenv("LEAF_TEST_ACP_ERROR") == "version" {
				version++
			}
			send(map[string]any{
				"jsonrpc": "2.0", "id": msg.ID,
				"result": map[string]any{
					"protocolVersion":   version,
					"agentCapabilities": map[string]any{"loadSession": true, "promptCapabilities": map[string]any{"image": true}},
					"authMethods":       []map[string]string{{"id": "login", "name": "CLI Login"}},
					"agentInfo":         map[string]any{"name": "mock-agent", "title": "Mock ACP Agent"},
				},
			})

		case "session/new":
			if os.Getenv("LEAF_TEST_ACP_ERROR") == "auth" {
				send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32000, "message": "login required"}})
				continue
			}
			var p newSessionParams
			_ = json.Unmarshal(msg.Params, &p)
			mcpNames = nil
			mcpArgs = nil
			for _, s := range p.MCPServers {
				mcpNames = append(mcpNames, s.Name)
				mcpArgs = append(mcpArgs, s.Args...)
			}
			result := map[string]any{"sessionId": "sess-mock-1"}
			switch os.Getenv("LEAF_TEST_MODELS") {
			case "options", "grouped":
				result["configOptions"] = options()
			case "legacy":
				result["models"] = map[string]any{"currentModelId": model, "availableModels": []any{
					map[string]string{"modelId": "fast"}, map[string]string{"modelId": "pro"},
				}}
			}
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})

			// Some agents stream notifications immediately after the handshake.
			send(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{"sessionId": "other", "update": map[string]any{
					"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "wrong session"},
				}},
			})

		case "session/set_config_option", "session/set_model":
			if os.Getenv("LEAF_TEST_ACP_ERROR") == "slow-model" {
				// Tell the test the switch arrived, then withhold its response.
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": "sess-mock-1",
					"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "switching"}},
				}})
				continue
			}
			var p map[string]string
			_ = json.Unmarshal(msg.Params, &p)
			if p["sessionId"] == "sess-mock-1" {
				if msg.Method == "session/set_config_option" && p["configId"] == "engine" && p["value"] != "unavailable" {
					model = p["value"]
				} else if msg.Method == "session/set_model" {
					model = p["modelId"]
				}
			}
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"configOptions": options()}})
		case "session/cancel":
			var p cancelParams
			if json.Unmarshal(msg.Params, &p) != nil || p.SessionID != "sess-mock-1" || len(untilCancel) == 0 || len(msg.ID) != 0 {
				continue
			}
			send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": p.SessionID,
				"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "late"}},
			}})
			send(map[string]any{"jsonrpc": "2.0", "id": untilCancel, "result": map[string]any{"stopReason": "cancelled"}})
			untilCancel = nil
		case "session/prompt":
			id := msg.ID
			if os.Getenv("LEAF_TEST_MODELS") != "" {
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]string{"stopReason": model}})
				continue
			}
			var p promptParams
			_ = json.Unmarshal(msg.Params, &p)
			promptText := ""
			if len(p.Prompt) > 0 {
				promptText = p.Prompt[0].Text
			}
			if strings.Contains(promptText, "WAIT_FOR_CANCEL") {
				untilCancel = id
				continue
			}
			go func() {
				send(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update": map[string]any{
							"sessionUpdate": "agent_thought_chunk",
							"content":       map[string]any{"type": "text", "text": "Checking Leaf schema"},
						},
					},
				})
				send(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    "tc-leaf",
							"name":          "mcp__leaf__edit_note",
							"title":         "leaf:edit_note",
							"kind":          "edit",
							"status":        "in_progress",
							"rawInput":      map[string]any{"path": "Note.md"},
						},
					},
				})

				askPerm := func(toolID, name, title, kind string) string {
					pendingMu.Lock()
					seq++
					reqID := json.RawMessage(jsonInt(seq))
					ch := make(chan json.RawMessage, 1)
					pending[canonicalID(reqID)] = ch
					pendingMu.Unlock()
					send(map[string]any{
						"jsonrpc": "2.0", "id": reqID, "method": "session/request_permission",
						"params": map[string]any{
							"sessionId": p.SessionID,
							"toolCall": map[string]any{
								"toolCallId": toolID,
								"name":       name,
								"title":      title,
								"kind":       kind,
							},
							"options": []PermissionOption{
								{OptionID: "allow-once", Name: "Allow once", Kind: "allow_once"},
								{OptionID: "reject-once", Name: "Reject", Kind: "reject_once"},
							},
						},
					})
					resRaw := <-ch
					var res requestPermissionResult
					_ = json.Unmarshal(resRaw, &res)
					if res.Outcome.Outcome == "selected" {
						return res.Outcome.OptionID
					}
					return "cancelled"
				}

				leafDecision := askPerm("tc-leaf", "mcp__leaf__edit_note", "leaf:edit_note", "edit")
				shellDecision := ""
				if strings.Contains(promptText, "NEED_SHELL") {
					shellDecision = askPerm("tc-shell", "run_shell", "Run shell command", "execute")
				}

				send(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "tc-leaf",
							"status":        "completed",
							"rawOutput":     map[string]any{"updated": true},
						},
					},
				})
				reply := "mcp=" + strings.Join(mcpNames, ",") + " args=" + strings.Join(mcpArgs, " ") + " leaf=" + leafDecision + " shell=" + shellDecision
				send(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": reply},
						},
					},
				})
				send(map[string]any{
					"jsonrpc": "2.0", "id": id,
					"result": map[string]any{"stopReason": "end_turn"},
				})
			}()
		}
		if err != nil {
			os.Exit(0)
		}
	}
}

func jsonInt(n int) []byte {
	b, _ := json.Marshal(n)
	return b
}

func newMockManager(t *testing.T, policy PermissionPolicy, onEvent func(Event)) *Manager {
	t.Helper()
	t.Setenv("LEAF_TEST_ACP_SERVER", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	vault := t.TempDir()
	return NewManager(Options{
		MCPTarget: func() (string, string, string, error) {
			return "/fake/leaf", vault, "", nil
		},
		Config: func() Config {
			return Config{
				DefaultProvider: ProviderGemini,
				DefaultPolicy:   policy,
				Providers: map[string]ProviderConfig{
					ProviderGemini: {
						Command: exe,
						Args:    []string{"-test.run=^TestHelperACPServer$"},
					},
				},
			}
		},
		Emit: onEvent,
	})
}

func TestACPModelSwitch(t *testing.T) {
	for _, mode := range []string{"options", "grouped", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("LEAF_TEST_MODELS", mode)
			done := make(chan Event, 1)
			mgr := newMockManager(t, PolicyAsk, func(ev Event) {
				if ev.Type == "turn_done" || ev.Type == "error" {
					done <- ev
				}
			})
			defer mgr.CloseAll()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			session, err := mgr.Start(ctx, StartRequest{CardID: "models", Provider: ProviderGemini})
			if err != nil || session.Capabilities.DefaultModel != "fast" || len(session.Capabilities.Models) < 2 {
				t.Fatalf("model discovery: %+v %v", session.Capabilities, err)
			}
			for _, model := range []string{"pro", "unknown", "unavailable", ""} {
				if err := mgr.Prompt(ctx, PromptRequest{CardID: "models", Model: model, Text: "test"}); err != nil {
					t.Fatal(err)
				}
				select {
				case ev := <-done:
					if ev.Generation != session.Generation {
						t.Fatal("replaced an existing conversation")
					}
					if model == "unavailable" || model == "unknown" {
						if ev.Type != "error" || ev.StopReason != "end_turn" {
							t.Fatalf("dispatched a rejected model: %+v", ev)
						}
						mgr.mu.Lock()
						current := mgr.sessions["models"].model
						mgr.mu.Unlock()
						want := "pro"
						if model == "unavailable" && mode != "legacy" {
							want = "" // The agent did not confirm the RPC.
						}
						if current != want {
							t.Fatalf("after %q: model %q, want %q", model, current, want)
						}
					} else if want := firstNonEmpty(model, "fast"); ev.Model != want || ev.StopReason != want {
						t.Fatalf("expected model %s, got %+v", want, ev)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
		})
	}
}

func TestCancelDuringACPModelSwitch(t *testing.T) {
	t.Setenv("LEAF_TEST_MODELS", "grouped")
	t.Setenv("LEAF_TEST_ACP_ERROR", "slow-model")
	events := make(chan Event, 16)
	mgr := newMockManager(t, PolicyAsk, func(ev Event) { events <- ev })
	defer mgr.CloseAll()
	req := PromptRequest{CardID: "models", TurnID: "slow", Model: "pro", Text: "test"}
	if err := mgr.Prompt(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if ev := nextACPEvent(t, events, "message_chunk"); ev.Text != "switching" {
		t.Fatal(ev)
	}
	if err := mgr.Cancel(req.CardID, req.TurnID); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Status == "cancelling" {
				continue
			}
			if ev.Type != "turn_done" || ev.StopReason != "cancelled" || ev.SessionID == "" {
				t.Fatalf("unexpected model cancellation: %+v", ev)
			}
			return
		case <-timeout:
			t.Fatal("cancel waited for the session watchdog")
		}
	}
}

func TestACPManagerMCPInjectionAndPermissionPolicies(t *testing.T) {
	var (
		mu     sync.Mutex
		events []Event
		doneCh = make(chan Event, 4)
		permCh = make(chan PermissionRequest, 4)
	)
	mgr := newMockManager(t, PolicyMCPAuto, func(ev Event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		if ev.Type == "permission" && ev.Permission != nil {
			permCh <- *ev.Permission
		}
		if ev.Type == "turn_done" || ev.Type == "error" {
			doneCh <- ev
		}
	})
	defer mgr.CloseAll()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// PolicyMCPAuto: leaf:edit_note auto-approves, while run_shell asks user.
	if err := mgr.Prompt(ctx, PromptRequest{
		CardID:      "card-1",
		Provider:    ProviderGemini,
		Text:        "NEED_SHELL edit Note.md",
		ActiveNote:  "Note.md",
		SendContext: true,
	}); err != nil {
		t.Fatalf("Prompt failed: %v", err)
	}

	var perm PermissionRequest
	select {
	case perm = <-permCh:
	case <-ctx.Done():
		t.Fatal("timed out waiting for non-MCP permission request")
	}
	if perm.IsLeafMCP {
		t.Fatalf("expected non-MCP tool permission, got leaf MCP: %+v", perm)
	}
	if err := mgr.RespondPermission(perm.RequestID, "reject-once"); err != nil {
		t.Fatalf("RespondPermission failed: %v", err)
	}

	var done Event
	select {
	case done = <-doneCh:
	case <-ctx.Done():
		t.Fatal("timed out waiting for turn_done")
	}
	if done.Type != "turn_done" {
		t.Fatalf("expected turn_done, got %+v", done)
	}

	mu.Lock()
	var fullText strings.Builder
	var sawLeafTool bool
	for _, ev := range events {
		if ev.Type == "message_chunk" {
			fullText.WriteString(ev.Text)
		}
		if ev.Type == "tool_call" && ev.Tool != nil && ev.Tool.IsLeafMCP {
			sawLeafTool = true
		}
	}
	mu.Unlock()

	if !sawLeafTool {
		t.Fatalf("expected at least one Leaf MCP tool_call event")
	}
	got := fullText.String()
	if !strings.Contains(got, "mcp=leaf") || !strings.Contains(got, "args=mcp -root ") {
		t.Fatalf("expected Leaf MCP injection in session/new, got %q", got)
	}
	if !strings.Contains(got, "leaf=allow-once") || !strings.Contains(got, "shell=reject-once") {
		t.Fatalf("unexpected permission decisions: %q", got)
	}

	// Switch live card to YOLO and verify shell tool auto-approves without prompting.
	if err := mgr.SetPolicy("card-1", string(PolicyYOLO)); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	if err := mgr.Prompt(ctx, PromptRequest{
		CardID:   "card-1",
		Provider: ProviderGemini,
		Text:     "NEED_SHELL yolo check",
	}); err != nil {
		t.Fatalf("second Prompt failed: %v", err)
	}
	select {
	case p := <-permCh:
		t.Fatalf("expected no permission prompt in YOLO mode, got %+v", p)
	case done = <-doneCh:
		if done.Type != "turn_done" {
			t.Fatalf("expected turn_done in YOLO mode, got %+v", done)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for YOLO turn_done")
	}
}

func TestLeafToolClassification(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		leaf        bool
	}{
		{"mcp__leaf__query_vault", "", true}, {"leaf:edit_note", "", true},
		{"call_mcp_tool", `{"Arguments":{},"ServerName":"leaf","ToolName":"describe_schema"}`, true},
		{"call_mcp_tool", `{"serverName":"leaf","toolName":"edit_note"}`, true},
		{"call_mcp_tool", `{"ServerName":"other","ToolName":"read_note"}`, false},
		{"run_shell", `{"ServerName":"leaf","ToolName":"read_note"}`, false},
		{"mcp__leaf__read_note", `{"serverName":"other","toolName":"read_note"}`, false},
		{"mcp__other__read_note", "", false}, {"read_note", "", false}, {"leaf:unknown", "", false},
	} {
		if got := identifyTool(tc.name, json.RawMessage(tc.input), toolMetadata{}); got.leaf() != tc.leaf {
			t.Fatalf("%+v => %+v", tc, got)
		}
	}
}

func TestParseMacSystemProxy(t *testing.T) {
	sample := `<dictionary> {
  ExceptionsList : <array> {
    0 : 127.0.0.1
    1 : 192.168.0.0/16
    2 : localhost
    3 : <local>
  }
  HTTPEnable : 1
  HTTPPort : 7897
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7897
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 1
  SOCKSPort : 7897
  SOCKSProxy : 127.0.0.1
}`
	httpURL, httpsURL, socksURL, exceptions := parseMacSystemProxy(sample)
	if httpURL != "http://127.0.0.1:7897" || httpsURL != "http://127.0.0.1:7897" || socksURL != "socks5://127.0.0.1:7897" {
		t.Fatalf("unexpected parsed proxy: %q %q %q", httpURL, httpsURL, socksURL)
	}
	noProxy := mergeNoProxy(exceptions)
	if !strings.Contains(noProxy, "192.168.0.0/16") || !strings.Contains(noProxy, "localhost") {
		t.Fatalf("unexpected NO_PROXY: %q", noProxy)
	}
	env := applyProxy([]string{"PATH=/usr/bin"}, ProxyInfo{
		Active: true, Source: "system", HTTP: httpURL, HTTPS: httpsURL, SOCKS: socksURL, NoProxy: noProxy,
	})
	joined := strings.Join(env, "\n")
	for _, want := range []string{
		"HTTP_PROXY=http://127.0.0.1:7897",
		"HTTPS_PROXY=http://127.0.0.1:7897",
		"ALL_PROXY=socks5://127.0.0.1:7897",
		"NODE_USE_ENV_PROXY=1",
		"npm_config_https_proxy=http://127.0.0.1:7897",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in env:\n%s", want, joined)
		}
	}
}
