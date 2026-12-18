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
	"testing"
	"time"
)

func TestHerdrAgyRejectsPrintFlags(t *testing.T) {
	for _, flag := range []string{"--print", "--print=foo", "--print=", "-p", "-p=foo"} {
		p := ProviderInfo{ID: "herdr:agy", Args: []string{"--flag", flag, "--", "data"}}
		if _, err := herdrTextParams(p, ".", "chosen", "prompt"); err == nil {
			t.Errorf("accepted incompatible flag %q", flag)
		}
		p.Args = []string{"--", flag}
		params, err := herdrTextParams(p, ".", "", "prompt")
		if err != nil || string(params["input"].([]byte)) != "prompt" ||
			!slices.Equal(params["argv"].([]string)[1:], []string{"--disable-slash-commands", "--", flag}) {
			t.Errorf("positional argument %q: %v, %v", flag, params, err)
		}
	}
}

func TestHerdrHandshakeHelper(t *testing.T) {
	switch os.Getenv("WUWEI_TEST_HERDR_HELLO") {
	case "eof":
		os.Exit(0)
	case "decode":
		fmt.Println("not JSON")
	case "error":
		fmt.Println(`{"error":{"code":-32000,"message":"hello rejected"}}`)
	case "unframed":
		fmt.Println(`{"result":{"framed":false}}`)
	case "timeout":
		// Leave the handshake pending until the caller cancels it.
	default:
		return
	}
	time.Sleep(30 * time.Second)
	os.Exit(1)
}

func TestHerdrFailedHandshakeReapsProcess(t *testing.T) {
	for _, mode := range []string{"eof", "decode", "error", "unframed", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			timeout := 5 * time.Second
			if mode == "timeout" {
				timeout = 500 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			cmd := exec.Command(os.Args[0], "-test.run=^TestHerdrHandshakeHelper$")
			cmd.Env = append(os.Environ(), "WUWEI_TEST_HERDR_HELLO="+mode)
			client, err := startHerdr(ctx, cmd)
			if client != nil {
				client.Close()
			}
			if err == nil || cmd.ProcessState == nil {
				t.Fatalf("failed handshake did not reap child: err=%v state=%v", err, cmd.ProcessState)
			}
			if (mode == "timeout") != (err == context.DeadlineExceeded) {
				t.Fatalf("unexpected handshake error: %v", err)
			}
		})
	}
}

func TestHerdrTextTurn(t *testing.T) {
	root := t.TempDir()
	bin, _ := setupHerdrTestEnv(t, root)
	events := make(chan Event, 12)
	m := NewManager(Options{
		HerdrOnly: true,
		MCPTarget: func() (string, string, string, error) { return "wuwei", root, "", nil },
		Config: func() Config {
			return Config{Providers: map[string]ProviderConfig{"herdr:codex": {Command: bin}}}
		},
		Emit: func(e Event) { events <- e },
	})
	defer m.CloseAll()
	req := PromptRequest{Provider: "codex", CardID: "workflow", Text: "## 中文\n\n**reply**"}
	if m.Prompt(t.Context(), req) == nil {
		t.Fatal("direct agent accepted")
	}
	req.Provider, req.HerdrText, req.Model = "  herdr:codex ", true, "custom-model"
	for _, turn := range []string{"first", "second"} {
		req.TurnID = turn
		if err := m.Prompt(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"status", "message_chunk", "turn_done"} {
			select {
			case ev := <-events:
				if ev.Type != kind || ev.TurnID != turn || ev.Runtime != "herdr" || ev.Terminal != "" {
					t.Fatalf("unexpected event %+v", ev)
				}
				if kind == "message_chunk" && ev.Text != req.Text {
					t.Fatalf("lost Markdown %q", ev.Text)
				}
				if kind == "turn_done" && ev.Model != req.Model {
					t.Fatalf("wrong model %q", ev.Model)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no Herdr event")
			}
		}
	}
}

func TestHerdrTextRetireBeforeDial(t *testing.T) {
	root := t.TempDir()
	bin, dir := setupHerdrTestEnv(t, root)
	t.Setenv("WUWEI_TEST_HERDR_HOLD", "hello")
	cfg := Config{Providers: map[string]ProviderConfig{"herdr:codex": {Command: bin}}}
	req := PromptRequest{CardID: "workflow", Provider: "herdr:codex", Text: "test", HerdrText: true}
	for _, stage := range []string{"before-prompt", "during-reserve", "before-dial"} {
		t.Run(stage, func(t *testing.T) {
			var m *Manager
			m = NewManager(Options{
				MCPTarget: func() (string, string, string, error) {
					if stage == "before-prompt" {
						t.Error("retired manager tried to reserve a session")
					}
					if stage == "during-reserve" {
						m.Retire()
					}
					return "wuwei", root, "", nil
				},
				Config: func() Config { return cfg },
				MCPInfo: func() *MCPInfo {
					m.Retire()
					return nil
				},
			})
			defer m.Retire()
			var err error
			if stage == "before-dial" {
				_, err = m.herdrText(t.Context(), cfg, root, req)
			} else {
				if stage == "before-prompt" {
					m.Retire()
				}
				err = m.Prompt(t.Context(), req)
			}
			if !errors.Is(err, errHerdrRetired) {
				t.Fatalf("expected retirement error, got %v", err)
			}
			if log, err := os.ReadFile(filepath.Join(dir, "calls.log")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected Herdr connection: %s, err=%v", log, err)
			}
		})
	}
}

func TestHerdrTextRetireInFlight(t *testing.T) {
	for _, stage := range []string{"hello", "machine.exec"} {
		t.Run(stage, func(t *testing.T) {
			root := t.TempDir()
			bin, dir := setupHerdrTestEnv(t, root)
			t.Setenv("WUWEI_TEST_HERDR_HOLD", stage)
			m := NewManager(Options{})
			defer m.Retire()
			cfg := Config{Providers: map[string]ProviderConfig{"herdr:codex": {Command: bin}}}
			req := PromptRequest{Provider: "herdr:codex", Text: "test", HerdrText: true}
			result := make(chan error, 1)
			go func() {
				// Exercise the dedicated connection independently of session teardown.
				_, err := m.herdrText(t.Context(), cfg, root, req)
				result <- err
			}()
			deadline := time.Now().Add(4 * time.Second)
			for {
				log, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
				if strings.Contains(string(log), stage) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("peer did not reach %s", stage)
				}
				time.Sleep(10 * time.Millisecond)
			}
			m.Retire()
			select {
			case err := <-result:
				if err == nil || errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("expected cancellation, got %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("retirement did not cancel the dedicated connection")
			}
		})
	}
}

func TestHerdrTextCancel(t *testing.T) {
	root := t.TempDir()
	bin, _ := setupHerdrTestEnv(t, root)
	events := make(chan Event, 8)
	var m *Manager
	m = NewManager(Options{
		MCPTarget: func() (string, string, string, error) { return "wuwei", root, "", nil },
		Config: func() Config {
			return Config{Providers: map[string]ProviderConfig{"herdr:codex": {Command: bin}}}
		},
		MCPInfo: func() *MCPInfo {
			// Cancel deterministically inside herdrText while it builds the request.
			if err := m.Cancel("workflow", "first"); err != nil {
				t.Error(err)
			}
			return nil
		},
		Emit: func(e Event) { events <- e },
	})
	defer m.CloseAll()
	req := PromptRequest{CardID: "workflow", TurnID: "first", Provider: "herdr:codex", Text: "cancel me", HerdrText: true}
	if err := m.Prompt(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if ev := nextACPEvent(t, events, "turn_done"); ev.StopReason != "cancelled" || ev.TurnID != req.TurnID {
		t.Fatal(ev)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[req.CardID] != nil {
		t.Fatal("cancelled text turn retained its session")
	}
}

func TestHerdrTextPreservesInteractiveCard(t *testing.T) {
	root := t.TempDir()
	setupHerdrTestEnv(t, root)
	m := NewManager(Options{
		HerdrOnly: true,
		MCPTarget: func() (string, string, string, error) { return "wuwei", root, "", nil },
	})
	defer m.CloseAll()
	if p := m.config().DefaultProvider; p != "" && !strings.HasPrefix(p, "herdr:") {
		t.Fatalf("direct default for Herdr-only manager: %q", p)
	}
	info, err := m.Start(t.Context(), StartRequest{CardID: "panel", Provider: "herdr:codex", Terminal: "t5"})
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"herdr:codex", "herdr:agy"} {
		req := PromptRequest{CardID: info.CardID, Provider: provider, HerdrText: true, Text: "don't replace the terminal"}
		if m.Prompt(t.Context(), req) == nil {
			t.Fatal("accepted text turn on an interactive card")
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[info.CardID]
	if s == nil || s.generation != info.Generation || s.terminal != "t5" || s.herdrTurn != 3 || s.turn != nil {
		t.Fatal("interactive card changed after rejected text turn")
	}
}

func TestHerdrModels(t *testing.T) {
	bin, dir := setupHerdrTestEnv(t, t.TempDir())
	m := NewManager(Options{HerdrOnly: true, Config: func() Config {
		return Config{Providers: map[string]ProviderConfig{
			"herdr:codex": {Command: bin}, "herdr:agy": {Command: bin},
		}}
	}})
	defer m.CloseAll()
	// The real test peer echoes stdin. Catalog calls must send none.
	for _, id := range []string{"herdr:codex", "herdr:agy"} {
		if _, err := m.HerdrModels(t.Context(), id); err == nil {
			t.Fatal("accepted an empty catalog")
		}
	}
	m.closeHerdrClient()
	log, err := os.ReadFile(filepath.Join(dir, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(log)), "\n")
	if len(calls) != 2 {
		t.Fatalf("catalog calls: %s", log)
	}
	for i, args := range [][]string{{bin, "debug", "models"}, {bin, "models"}} {
		var p struct {
			Argv       []string
			Input, Env json.RawMessage
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(calls[i], "rpc machine.exec ")), &p) != nil ||
			!slices.Equal(p.Argv, args) || p.Input != nil || p.Env != nil {
			t.Fatalf("unexpected catalog request: %s", calls[i])
		}
	}
	installHerdrTestResponder(m, bin, func(_ string, params json.RawMessage) (any, error) {
		raw := "model-a\tName A\textra\r\n--bad\tUnsafe\nmodel-b\t\n"
		if strings.Contains(string(params), `"debug"`) {
			raw = `{"models":[{"slug":"model-a","display_name":"Name A"},{"slug":"model-a"},{"slug":"bad&command"},{"slug":"model-b"}]}`
		}
		return map[string]any{"code": 0, "stdout": []byte(raw)}, nil
	})
	for _, id := range []string{"herdr:codex", "herdr:agy"} {
		catalog, err := m.HerdrModels(t.Context(), id)
		if err != nil || !slices.Equal(catalog, []ModelChoice{{"model-a", "Name A"}, {"model-b", "model-b"}}) {
			t.Fatalf("%s: %v, %v", id, catalog, err)
		}
	}
}

func TestHerdrModelArgs(t *testing.T) {
	for _, invalid := range []string{"--help", "-m", "a b", "a&b", "a|b", "x\n", " x", "x%", "x\x00", "/foo", "模型", strings.Repeat("a", 129)} {
		if args, err := herdrModelArgs(nil, invalid); err == nil || args != nil {
			t.Errorf("accepted model %q: %v", invalid, args)
		}
		if _, err := herdrTextParams(ProviderInfo{ID: "herdr:agy"}, ".", invalid, "prompt"); err == nil {
			t.Errorf("text accepted model %q", invalid)
		}
	}
	for _, tc := range []struct{ in, want []string }{
		{[]string{"--", "-m", "positional"}, []string{"--model", "new", "--", "-m", "positional"}},
		{[]string{"--flag", "--model", "--", "data"}, []string{"--flag", "--model", "new", "--", "data"}},
		{[]string{"--model=old", "--"}, []string{"--model=new", "--"}},
		{[]string{"-m"}, []string{"-m", "new"}},
	} {
		args, err := herdrModelArgs(tc.in, "new")
		if err != nil || !slices.Equal(args, tc.want) {
			t.Fatalf("args: %v, want %v (%v)", args, tc.want, err)
		}
	}
	for _, valid := range []string{"", "org/vendor_a.b-c:1@v+2", strings.Repeat("a", 128)} {
		if _, err := herdrModelArgs(nil, valid); err != nil {
			t.Fatalf("model %q: %v", valid, err)
		}
	}
}

func TestHerdrInteractiveRejectsUnsafeModelBeforeSpawn(t *testing.T) {
	root := t.TempDir()
	bin, dir := setupHerdrTestEnv(t, root)
	events := make(chan Event, 8)
	m := NewManager(Options{
		MCPTarget: func() (string, string, string, error) { return "wuwei", root, "", nil },
		Config: func() Config {
			return Config{Providers: map[string]ProviderConfig{"herdr:codex": {Command: bin}}}
		},
		Emit: func(e Event) { events <- e },
	})
	defer m.CloseAll()
	req := PromptRequest{CardID: "panel", Provider: "herdr:codex", Model: "--help", Text: "hello"}
	if err := m.Prompt(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if ev := nextACPEvent(t, events, "error"); ev.Error == "" {
		t.Fatal("missing model validation error")
	}
	if _, err := os.Stat(filepath.Join(dir, "calls.log")); !os.IsNotExist(err) {
		t.Fatalf("unexpected Herdr call for an invalid model: %v", err)
	}
}

func TestHerdrModelAndTextParams(t *testing.T) {
	catalog, err := parseHerdrModels("herdr:codex", `{"models":[{"slug":"a","display_name":"Model A","visibility":"list"},{"slug":"b","visibility":"hide"}]}`)
	if err != nil || !slices.Equal(catalog, []ModelChoice{{ID: "a", Name: "Model A"}}) {
		t.Fatalf("codex models %v %v", catalog, err)
	}
	catalog, err = parseHerdrModels("herdr:agy", "Fetching...\nagent-a\tModel A\r\n")
	if err != nil || !slices.Equal(catalog, []ModelChoice{{ID: "agent-a", Name: "Model A"}}) {
		t.Fatalf("agy models %v %v", catalog, err)
	}
	args := []string{"-m", "old", "--flag"}
	if got, err := herdrModelArgs(args, "new"); err != nil || !slices.Equal(got, []string{"-m", "new", "--flag"}) || args[1] != "old" {
		t.Fatalf("args %v", got)
	}
	if _, err := herdrTextParams(ProviderInfo{ID: "herdr:shell"}, "root", "", "text"); err == nil {
		t.Fatal("sent prompt to a shell")
	}
	text := "--help & %PATH% | " + strings.Repeat("x", 40000)
	for _, id := range []string{"herdr:codex", "herdr:agy", "herdr:claude", "herdr:gemini"} {
		params, err := herdrTextParams(ProviderInfo{ID: id, Command: "bin.cmd"}, "root", "chosen", text)
		if err != nil {
			t.Fatal(err)
		}
		argv := params["argv"].([]string)
		if !slices.Equal(argv[:3], []string{"bin.cmd", "--model", "chosen"}) || slices.Contains(argv, text) || string(params["input"].([]byte)) != text {
			t.Fatalf("%s must pass the prompt on stdin", id)
		}
		if id == "herdr:agy" && !slices.Equal(argv[3:], []string{"--disable-slash-commands"}) {
			t.Fatalf("agy print mode: %v", argv)
		}
	}
	code := 1
	for _, result := range []herdrExecResult{{Code: &code, Stderr: []byte("error")}, {TimedOut: true}, {Truncated: true}, {}} {
		if _, err := result.reply(); err == nil {
			t.Fatal("unexpected successful response")
		}
	}
}
