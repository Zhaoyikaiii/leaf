package acp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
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

func writeMockHerdrScripts(t *testing.T, dir, stateDir, vault string) (hcPath, appPath string) {
	t.Helper()
	_ = os.WriteFile(filepath.Join(stateDir, "status"), []byte("idle"), 0600)
	_ = os.WriteFile(filepath.Join(stateDir, "msg"), []byte(""), 0600)
	_ = os.WriteFile(filepath.Join(stateDir, "turn"), []byte("3"), 0600)
	_ = os.WriteFile(filepath.Join(stateDir, "screen"), []byte("baseline line\n"), 0600)

	hcPath = filepath.Join(dir, "hc")
	hcBody := `#!/bin/sh
SD="` + stateDir + `"
VAULT="` + vault + `"
echo "hc $*" >> "$SD/calls.log"
cmd="$1"
case "$cmd" in
  ls)
    printf '{"terminals":[{"address":"t5","agent":"codex","title":"Vault Codex","cwd":"%s/sub","where":"leaf / 1","state":"live","status":"idle","turn":3},{"address":"t8","agent":"claude","title":"Other","cwd":"/tmp","where":"other / 1","state":"live","status":"working","turn":1}]}\n' "$VAULT"
    ;;
  server)
    printf '{"core":{"name":"test-mac"},"version":"0.1.23"}\n'
    ;;
  run)
    printf 'blocked' > "$SD/status"
    printf 'Approve edit Note.md?' > "$SD/msg"
    printf '1' > "$SD/turn"
    printf '\033[32mThinking...\033[0m\n\033]7501;blocked\007Waiting for approval\n' > "$SD/screen"
    printf '{"address":"t9","agent":"codex","title":"Spawned Codex","state":"live","turn":1}\n'
    ;;
  get)
    for last; do :; done
    st=$(cat "$SD/status")
    msg=$(cat "$SD/msg")
    tn=$(cat "$SD/turn")
    printf '{"address":"%s","agent":"codex","title":"Herdr Codex","state":"live","cols":100,"rows":32,"turn":%s,"status":{"state":"%s","msg":"%s"}}\n' "$last" "$tn" "$st" "$msg"
    ;;
  attach)
    if [ "$2" != "--observe" ]; then
      test -t 0 && test -t 1 || exit 1
      stty -echo
      stty size
      IFS= read -r value
      printf 'received <%s>\n' "$value"
      stty size
      read -r unused
      exit 0
    fi
    cat "$SD/screen"
    printf '\033[H\033[2K重绘\r\n'
    read -r unused
    ;;
  keys)
    printf 'done' > "$SD/status"
    printf '2' > "$SD/turn"
    printf '\033[1mApproved and updated Note.md\033[0m\n' >> "$SD/screen"
    ;;
  send)
    for last; do :; done
    case "$last" in
      *HOLD_FOR_INTERRUPT*)
        printf 'working' > "$SD/status"
        printf 'Working on long task...\n' >> "$SD/screen"
        ;;
      *)
        printf 'idle' > "$SD/status"
        printf '4' > "$SD/turn"
        printf 'Attached reply ok\n' >> "$SD/screen"
        ;;
    esac
    ;;
  interrupt)
    printf 'idle' > "$SD/status"
    printf '5' > "$SD/turn"
    ;;
esac
`
	if err := os.WriteFile(hcPath, []byte(hcBody), 0755); err != nil {
		t.Fatal(err)
	}
	appPath = filepath.Join(dir, "herdr-app")
	appBody := "#!/bin/sh\necho \"app $*\" >> \"" + stateDir + "/calls.log\"\n"
	if err := os.WriteFile(appPath, []byte(appBody), 0755); err != nil {
		t.Fatal(err)
	}
	return hcPath, appPath
}

func TestHerdrInteractiveAttach(t *testing.T) {
	if !canControlHerdr {
		t.Skip("no interactive PTY")
	}
	vault := t.TempDir()
	bin, _ := writeMockHerdrScripts(t, t.TempDir(), t.TempDir(), vault)
	t.Setenv("LEAF_HERDR_BIN", bin)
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
	if f := call("open", false); f.Cols != 80 || f.Rows != 24 {
		t.Fatalf("unexpected PTY dimensions: %+v", f)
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

func TestHerdrStatusProvidersSpawnAttachAndInterrupt(t *testing.T) {
	oldPoll := herdrPollInterval
	herdrPollInterval = 25 * time.Millisecond
	defer func() { herdrPollInterval = oldPoll }()

	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	binDir, stateDir := t.TempDir(), t.TempDir()
	hcScript, appScript := writeMockHerdrScripts(t, binDir, stateDir, vault)
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("LEAF_HERDR_BIN", hcScript)
	t.Setenv("LEAF_HERDR_APP_BIN", appScript)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var (
		mu      sync.Mutex
		events  []Event
		blocked = make(chan Event, 4)
		doneCh  = make(chan Event, 4)
	)
	mgr := NewManager(Options{
		MCPTarget: func() (string, string, string, error) { return "/fake/leaf", vault, "", nil },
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

	var sawHerdrCodex bool
	for _, p := range mgr.Providers() {
		if p.ID == "herdr:codex" && p.Runtime == "herdr" && p.Available {
			sawHerdrCodex = true
		}
	}
	if !sawHerdrCodex {
		t.Fatalf("expected available herdr:codex provider")
	}

	hst := mgr.Herdr(vault)
	if !hst.Available || !hst.AppAvailable || hst.CoreName != "test-mac" || len(hst.Terminals) != 2 || !hst.Terminals[0].InVault || hst.Terminals[1].InVault {
		t.Fatalf("unexpected HerdrStatus: %+v", hst)
	}
	if err := mgr.FocusHerdr("t5", "peek"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.FocusHerdr("t5", "focus"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := mgr.Prompt(ctx, PromptRequest{CardID: "card-h1", Provider: "herdr:codex", Text: "Summarize vault"}); err != nil {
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
	stale := watch
	stale.Generation++
	if _, err := mgr.WatchHerdr(ctx, stale); err == nil {
		t.Fatal("stale generation received terminal data")
	}
	next := watch
	next.Action, next.WatchID = "open", "second"
	if _, err := mgr.WatchHerdr(ctx, next); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WatchHerdr(ctx, watch); err == nil {
		t.Fatal("previous observer read from replacement")
	}
	watch.Action = "close"
	_, _ = mgr.WatchHerdr(ctx, watch)
	next.Action = "read"
	if frame, err := mgr.WatchHerdr(ctx, next); err != nil || frame.Data == "" {
		t.Fatalf("stale close interfered with new observer: %v", err)
	}
	next.Action = "close"
	if _, err := mgr.WatchHerdr(ctx, next); err != nil {
		t.Fatal(err)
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

	mu.Lock()
	var chunks strings.Builder
	for _, ev := range events {
		if ev.CardID == "card-h1" && ev.Type == "message_chunk" {
			chunks.WriteString(ev.Text)
		}
	}
	mu.Unlock()
	if chunks.Len() != 0 {
		t.Fatal("terminal screen leaked into Markdown events")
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

	time.Sleep(50 * time.Millisecond)
	rawCalls, err := os.ReadFile(filepath.Join(stateDir, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	logText := string(rawCalls)
	for _, want := range []string{"hc run --json --bg --keep", "hc attach --observe --history 300 -- t9", "<leaf-workspace>", "app do terminal.peek --terminal t5", "hc keys t9 enter esc", "hc interrupt t5"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("missing %q in Herdr CLI log:\n%s", want, logText)
		}
	}
	if strings.Contains(logText, "hc read") || strings.Contains(logText, "hc kill") {
		t.Fatalf("Close/Cancel must not kill persistent Herdr terminal:\n%s", logText)
	}
}
