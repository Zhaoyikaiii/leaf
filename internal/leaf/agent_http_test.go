package leaf

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"leaf.local/app/internal/acp"
)

func TestAgentHTTPRoutesAndSSEStream(t *testing.T) {
	h := testLibrary(t, map[string]string{"Note.md": "# Note\n"}, "", false)
	binDir, stateDir := t.TempDir(), t.TempDir()
	hcPath := filepath.Join(binDir, "hc")
	appPath := filepath.Join(binDir, "herdr-app")
	hcBody := `#!/bin/sh
case "$1" in
  ls) printf '{"terminals":[{"address":"t3","agent":"codex","title":"Vault","cwd":"` + h.current.root + `","state":"live","status":"idle","turn":2}]}\n' ;;
  server) printf '{"core":{"name":"mac-host"}}\n' ;;
  get) printf '{"address":"t3","agent":"codex","title":"Vault","state":"live","cols":90,"rows":24,"turn":2,"status":"idle"}\n' ;;
  attach) printf '\033[31mready\033[0m\n' ;;
  send|keys|interrupt) exit 0 ;;
esac
`
	if err := os.WriteFile(hcPath, []byte(hcBody), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appPath, []byte("#!/bin/sh\necho \"$*\" >> \""+stateDir+"/app.log\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEAF_HERDR_BIN", hcPath)
	t.Setenv("LEAF_HERDR_APP_BIN", appPath)

	server := httptest.NewServer(h.handler("4317", ""))
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	evReq, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	evReq.Host = "127.0.0.1:4317"
	evResp, err := server.Client().Do(evReq)
	if err != nil {
		t.Fatal(err)
	}
	defer evResp.Body.Close()
	sseReader := bufio.NewReader(evResp.Body)
	// Consume initial status event
	for range 3 {
		if _, err := sseReader.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}

	call := func(method, route, body string, out any) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+route, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "127.0.0.1:4317"
		if method == http.MethodPost {
			req.Header.Set("X-Leaf-Request", "1")
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 {
			t.Fatalf("%s %s => %d", method, route, res.StatusCode)
		}
		if out != nil {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}

	var provs []acp.ProviderInfo
	call(http.MethodGet, "/api/agent/providers", "", &provs)
	if len(provs) < 3 {
		t.Fatalf("expected ACP + Herdr providers, got %+v", provs)
	}
	var proxy acp.ProxyInfo
	call(http.MethodGet, "/api/agent/proxy", "", &proxy)

	var cfg acp.Config
	call(http.MethodPost, "/api/agent/config", `{"default_provider":"herdr:codex","default_policy":"yolo"}`, &cfg)
	if cfg.DefaultProvider != "herdr:codex" || cfg.DefaultPolicy != acp.PolicyYOLO {
		t.Fatalf("unexpected saved config: %+v", cfg)
	}
	call(http.MethodGet, "/api/agent/config", "", &cfg)
	if cfg.DefaultProvider != "herdr:codex" {
		t.Fatalf("config not persisted: %+v", cfg)
	}

	var herdr acp.HerdrStatus
	call(http.MethodGet, "/api/agent/herdr", "", &herdr)
	if !herdr.Available || !herdr.AppAvailable || len(herdr.Terminals) != 1 || !herdr.Terminals[0].InVault {
		t.Fatalf("unexpected herdr status: %+v", herdr)
	}
	call(http.MethodPost, "/api/agent/herdr/focus", `{"terminal":"t3","mode":"peek"}`, nil)
	call(http.MethodPost, "/api/agent/herdr/keys", `{"terminal":"t3","keys":["Enter"]}`, nil)

	var sess acp.SessionInfo
	call(http.MethodPost, "/api/agent/start", `{"card_id":"web-1","terminal":"t3"}`, &sess)
	if sess.Runtime != "herdr" || sess.Terminal != "t3" {
		t.Fatalf("unexpected attached session: %+v", sess)
	}
	preview := func(action string) acp.HerdrFrame {
		var frame acp.HerdrFrame
		call(http.MethodPost, "/api/agent/herdr/watch", fmt.Sprintf(`{"card_id":"web-1","watch_id":"w1","generation":%d,"action":%q}`, sess.Generation, action), &frame)
		return frame
	}
	if f := preview("open"); f.Cols != 90 || f.Rows != 24 {
		t.Fatalf("wrong terminal size: %+v", f)
	}
	if b, err := base64.StdEncoding.DecodeString(preview("read").Data); err != nil || string(b) != "\x1b[31mready\x1b[0m\n" {
		t.Fatalf("unexpected terminal bytes: %q %v", b, err)
	}
	if !preview("read").Ended {
		t.Fatal("observer did not signal EOF")
	}
	preview("close")

	// Verify SSE streamed `event: agent` frames!
	eventLine, err := sseReader.ReadString('\n')
	if err != nil || eventLine != "event: agent\n" {
		t.Fatalf("expected SSE event: agent, got %q (%v)", eventLine, err)
	}
	dataLine, err := sseReader.ReadString('\n')
	if err != nil || !strings.Contains(dataLine, `"card_id":"web-1"`) {
		t.Fatalf("unexpected SSE agent data: %q (%v)", dataLine, err)
	}

	call(http.MethodPost, "/api/agent/policy", `{"card_id":"web-1","policy":"mcp"}`, nil)
	call(http.MethodPost, "/api/agent/cancel", `{"card_id":"web-1","turn_id":"none"}`, nil)
	call(http.MethodPost, "/api/agent/permission", `{"request_id":"none","option_id":""}`, nil)
	call(http.MethodPost, "/api/agent/close", `{"card_id":"web-1"}`, nil)
}
