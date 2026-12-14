package acp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHerdrMCPHint(t *testing.T) {
	s := cardSession{mcpCmd: "/Applications/Leaf App/Leaf", vaultRoot: `/My "Notes"`, modelDir: "/local model"}
	_, encoded, ok := strings.Cut(s.herdrMCPHint(), "{")
	var cfg mcpServerStdio
	if !ok || json.Unmarshal([]byte("{"+encoded), &cfg) != nil || cfg.Command != s.mcpCmd ||
		!slices.Equal(cfg.Args, []string{"mcp", "-root", s.vaultRoot, "-model", s.modelDir}) {
		t.Fatalf("invalid MCP launch instructions: %s", s.herdrMCPHint())
	}
}

var (
	peerOnce sync.Once
	peerBin  string
	peerErr  error
)

func buildHerdrTestPeer(t *testing.T) string {
	t.Helper()
	peerOnce.Do(func() {
		dir, err := os.MkdirTemp("", "leaf-herdrpeer-*")
		if err != nil {
			peerErr = err
			return
		}
		name := "hc"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		out := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", out, "./testdata/herdrpeer")
		if raw, err := cmd.CombinedOutput(); err != nil {
			peerErr = &exec.Error{Name: string(raw), Err: err}
			return
		}
		peerBin = out
	})
	if peerErr != nil {
		t.Fatalf("build herdrpeer: %v", peerErr)
	}
	return peerBin
}

func setupHerdrTestEnv(t *testing.T, vault string) (hcPath, stateDir string) {
	t.Helper()
	hcPath = buildHerdrTestPeer(t)
	stateDir = t.TempDir()
	t.Setenv("LEAF_HERDR_BIN", hcPath)
	t.Setenv("LEAF_HERDR_APP_BIN", hcPath)
	t.Setenv("LEAF_TEST_HERDR_STATE", stateDir)
	t.Setenv("LEAF_TEST_HERDR_VAULT", vault)
	return hcPath, stateDir
}

func TestHerdrInteractiveAttach(t *testing.T) {
	vault := t.TempDir()
	setupHerdrTestEnv(t, vault)
	m := NewManager(Options{MCPTarget: func() (string, string, string, error) {
		return "/fake/leaf", vault, "", nil
	}})
	defer m.CloseAll()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	info, err := m.Start(ctx, StartRequest{CardID: "panel", Terminal: "t5", Provider: "herdr:terminal"})
	if err != nil {
		t.Fatal(err)
	}
	req := HerdrWatchRequest{CardID: info.CardID, Generation: info.Generation, WatchID: "preview", Cols: 80, Rows: 24}
	call := func(action string, wantError bool) HerdrFrame {
		t.Helper()
		req.Action = action
		frame, err := m.WatchHerdr(ctx, req)
		if (err != nil) != wantError {
			t.Fatalf("%s: got error %v, expected error %v", action, err, wantError)
		}
		return frame
	}
	if f := call("open", false); !f.CanControl || f.Cols != 100 {
		t.Fatalf("preview must keep the original dimensions: %+v", f)
	}
	req.Data = base64.StdEncoding.EncodeToString([]byte("中文\x1b[A\n"))
	call("input", true)
	call("resize", true)
	req.Control, req.WatchID, req.Cols = true, "interactive", 0
	call("open", true)
	req.Cols = 80
	if f := call("open", false); f.Cols != 80 || f.Rows != 24 || !f.CanControl {
		t.Fatalf("unexpected framed interactive dimensions: %+v", f)
	}
	var output strings.Builder
	readUntil := func(want string) {
		t.Helper()
		for !strings.Contains(output.String(), want) {
			frame := call("read", false)
			data, err := base64.StdEncoding.DecodeString(frame.Data)
			if err != nil || frame.Ended {
				t.Fatalf("ended before %q: %q (%v)", want, output.String(), err)
			}
			output.Write(data)
		}
	}
	readUntil("24 80")
	req.Control, req.WatchID = false, "preview"
	call("input", true)
	call("resize", true)
	call("close", false)
	req.WatchID = "interactive"
	req.Generation++
	call("input", true)
	req.Generation--
	req.Cols, req.Rows = 90, 33
	call("resize", false)
	call("input", false)
	readUntil("received <中文\x1b[A>")
	readUntil("33 90")
	req.Data = "bad encoding"
	call("input", true)
	req.Rows = -1
	call("resize", true)
	call("close", false)
	call("read", true)
}

func TestHerdrStatusProvidersSpawnAttachAndMachines(t *testing.T) {
	oldPoll := herdrPollInterval
	herdrPollInterval = 25 * time.Millisecond
	defer func() { herdrPollInterval = oldPoll }()

	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	_, stateDir := setupHerdrTestEnv(t, vault)

	var (
		mu      sync.Mutex
		events  []Event
		blocked = make(chan Event, 4)
		doneCh  = make(chan Event, 4)
	)
	mgr := NewManager(Options{
		MCPTarget: func() (string, string, string, error) { return "/fake/leaf", vault, "", nil },
		MCPInfo:   func() *MCPInfo { return &MCPInfo{URL: "http://127.0.0.1:4318/mcp", Token: "tok", Port: 4318, VaultRoot: vault} },
		Config:    func() Config { return Config{DefaultProvider: "herdr:codex", DefaultPolicy: PolicyMCPAuto} },
		Emit: func(ev Event) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev.Type == "status" && ev.Status == "blocked" {
				blocked <- ev
			}
			if ev.Type == "turn_done" || ev.Type == "error" {
				doneCh <- ev
			}
		},
	})
	defer mgr.CloseAll()

	var sawShell bool
	for _, p := range mgr.Providers() {
		if p.ID == "herdr:shell" && p.Runtime == "herdr" && p.Available {
			sawShell = true
		}
	}
	if !sawShell {
		t.Fatalf("expected available herdr:shell provider")
	}

	hst := mgr.Herdr(vault, "g1")
	if !hst.Available || !hst.AppAvailable || hst.CoreName != "test-host" || len(hst.Machines) != 2 || len(hst.Terminals) != 1 || len(hst.Templates) != 1 {
		t.Fatalf("unexpected scoped HerdrStatus: %+v", hst)
	}
	if !hst.Machines[0].Local || hst.Machines[1].Name != "workspace" {
		t.Fatalf("unexpected machines: %+v", hst.Machines)
	}
	if !hst.Terminals[0].InVault || hst.Terminals[0].Address != "t5" {
		t.Fatalf("expected only bound t5 in g1, got: %+v", hst.Terminals)
	}
	if other := mgr.Herdr(vault, "g2"); len(other.Terminals) != 0 {
		t.Fatalf("expected 0 terminals in unrelated group g2, got: %+v", other.Terminals)
	}
	ext, err := mgr.ExternalHerdr(vault, "g1")
	if err != nil || len(ext) != 1 || ext[0].Address != "workspace/t13" || ext[0].Machine != "workspace" {
		t.Fatalf("unexpected external terminals: %+v %v", ext, err)
	}
	if hst.MCP == nil || hst.MCP.URL != "http://127.0.0.1:4318/mcp" {
		t.Fatalf("expected MCP info in HerdrStatus, got %+v", hst.MCP)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Bind external remote terminal into g1, verify visibility, then unbind.
	bound, err := mgr.BindHerdr(ctx, BindHerdrRequest{Terminal: "workspace/t13", VaultRoot: vault, GroupID: "g1"})
	if err != nil || bound.Address != "workspace/t13" || bound.GroupID != "g1" {
		t.Fatalf("BindHerdr failed: %+v %v", bound, err)
	}
	if afterBind := mgr.Herdr(vault, "g1"); len(afterBind.Terminals) != 2 {
		t.Fatalf("expected 2 terminals in g1 after bind, got %+v", afterBind.Terminals)
	}
	if err := mgr.UnbindHerdr(ctx, "workspace/t13"); err != nil {
		t.Fatalf("UnbindHerdr failed: %v", err)
	}
	if afterUnbind := mgr.Herdr(vault, "g1"); len(afterUnbind.Terminals) != 1 {
		t.Fatalf("expected 1 terminal in g1 after unbind, got %+v", afterUnbind.Terminals)
	}

	// Verify spawning on remote machine and machine add/connect/remove.
	remoteTerm, err := mgr.SpawnHerdr(ctx, SpawnHerdrRequest{VaultRoot: vault, Machine: "workspace", Cwd: "/data/workspace/app"})
	if err != nil || remoteTerm.Address != "workspace/t9" || remoteTerm.Machine != "workspace" {
		t.Fatalf("SpawnHerdr remote failed: %+v %v", remoteTerm, err)
	}
	added, err := mgr.AddHerdrMachine(ctx, AddMachineRequest{Target: "devbox", Name: "devbox"})
	if err != nil || added.Name != "devbox" {
		t.Fatalf("AddHerdrMachine failed: %+v %v", added, err)
	}
	if _, err := mgr.ConnectHerdrMachine(ctx, "devbox"); err != nil {
		t.Fatalf("ConnectHerdrMachine failed: %v", err)
	}
	if err := mgr.RemoveHerdrMachine(ctx, "devbox"); err != nil {
		t.Fatalf("RemoveHerdrMachine failed: %v", err)
	}

	if err := mgr.FocusHerdr("t5", "peek"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Prompt(ctx, PromptRequest{CardID: "card-h1", Provider: "herdr:reviewer", Text: "Summarize vault"}); err != nil {
		t.Fatal(err)
	}
	select {
	case bev := <-blocked:
		if bev.Runtime != "herdr" || bev.Terminal != "t9" {
			t.Fatalf("unexpected blocked event: %+v", bev)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for blocked Herdr status")
	}
	mu.Lock()
	gen := events[len(events)-1].Generation
	mu.Unlock()
	watch := HerdrWatchRequest{CardID: "card-h1", Action: "open", Generation: gen, WatchID: "first"}
	frame, err := mgr.WatchHerdr(ctx, watch)
	if err != nil || frame.Cols != 100 || frame.Rows != 32 {
		t.Fatalf("initial size: %+v %v", frame, err)
	}
	watch.Action = "read"
	var raw strings.Builder
	for !strings.Contains(raw.String(), "重绘\r\n") {
		frame, err = mgr.WatchHerdr(ctx, watch)
		if err != nil || frame.Ended {
			t.Fatalf("observer ended early: %v", err)
		}
		bytes, err := base64.StdEncoding.DecodeString(frame.Data)
		if err != nil {
			t.Fatal(err)
		}
		raw.Write(bytes)
	}
	if !strings.Contains(raw.String(), "\x1b[32mThinking...\x1b[0m") || !strings.Contains(raw.String(), "\x1b[H\x1b[2K重绘") {
		t.Fatalf("lost terminal controls: %q", raw.String())
	}
	if err := mgr.SendHerdrKeys("t9", []string{"Enter", "Escape"}); err != nil {
		t.Fatal(err)
	}
	select {
	case dev := <-doneCh:
		if dev.Type != "turn_done" || dev.Terminal != "t9" || dev.Runtime != "herdr" {
			t.Fatalf("unexpected turn_done: %+v", dev)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for Herdr turn_done")
	}

	info, err := mgr.Start(ctx, StartRequest{CardID: "card-h2", Terminal: "t5"})
	if err != nil || info.Runtime != "herdr" || info.Terminal != "t5" {
		t.Fatalf("Attach Start failed: %+v %v", info, err)
	}
	if err := mgr.Prompt(ctx, PromptRequest{CardID: "card-h2", TurnID: "turn-int", Terminal: "t5", Text: "HOLD_FOR_INTERRUPT"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if err := mgr.Cancel("card-h2", "turn-int"); err != nil {
		t.Fatal(err)
	}
	select {
	case dev := <-doneCh:
		if dev.StopReason != "cancelled" {
			t.Fatalf("expected cancelled turn_done, got %+v", dev)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for cancelled Herdr turn")
	}
	if err := mgr.Close("card-h2"); err != nil {
		t.Fatal(err)
	}

	var logText string
	deadline := time.Now().Add(2 * time.Second)
	for {
		rawCalls, err := os.ReadFile(filepath.Join(stateDir, "calls.log"))
		if err == nil {
			logText = string(rawCalls)
			if strings.Contains(logText, "rpc terminal.interrupt") {
				break
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, want := range []string{"rpc terminal.run", `"on":"workspace"`, "rpc terminal.attach", "rpc terminal.keys", "rpc terminal.interrupt", "rpc machine.add", "rpc machine.connect", "rpc machine.rm"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("missing %q in Herdr RPC log:\n%s", want, logText)
		}
	}
	if strings.Contains(logText, "rpc terminal.kill") {
		t.Fatalf("Close/Cancel must not kill persistent Herdr terminal:\n%s", logText)
	}
}
