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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"leaf.local/app/internal/acp"
)

func buildLeafHerdrPeer(t *testing.T) string {
	t.Helper()
	name := "hc"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	out := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", out, "../acp/testdata/herdrpeer")
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build herdrpeer: %v\n%s", err, raw)
	}
	return out
}

func TestAgentHTTPRoutesDynamicMCPAndSSEStream(t *testing.T) {
	h := testLibrary(t, map[string]string{"Note.md": "# Note\n"}, "", false)
	if err := os.MkdirAll(filepath.Join(h.current.root, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	peer := buildLeafHerdrPeer(t)
	stateDir := t.TempDir()
	t.Setenv("LEAF_HERDR_BIN", peer)
	t.Setenv("LEAF_HERDR_APP_BIN", peer)
	t.Setenv("LEAF_TEST_HERDR_STATE", stateDir)
	t.Setenv("LEAF_TEST_HERDR_VAULT", h.current.root)

	server := httptest.NewServer(h.handler("4317", ""))
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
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

	var mcpInfo acp.MCPInfo
	call(http.MethodGet, "/api/mcp", "", &mcpInfo)
	if mcpInfo.URL != "http://127.0.0.1:4317/mcp" || mcpInfo.Token == "" || mcpInfo.Port != 4317 {
		t.Fatalf("unexpected /api/mcp info: %+v", mcpInfo)
	}

	// Sync workspace state including active machine and canvas terminal, then verify dynamic /mcp!
	wsPayload, _ := json.Marshal(WorkspaceStateSnapshot{
		Available:     true,
		Root:          h.current.root,
		SelectedGroup: "默认工作区",
		Groups: []WorkspaceGroupSnapshot{{
			ID: "g1", Name: "默认工作区", Selected: true, ActiveNote: "Note.md",
			Cards: []WorkspaceCardSnapshot{{Path: "Note.md"}},
		}},
		Machines:  []acp.HerdrMachine{{Name: "workspace", State: "connected"}},
		Terminals: []WorkspaceTerminalSnapshot{{Address: "workspace/t13", Machine: "workspace", Program: "agy"}},
	})
	call(http.MethodPost, "/api/workspace/state", string(wsPayload), nil)

	// Unauthorized /mcp call must return 401.
	unauthReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/mcp", strings.NewReader(`{}`))
	unauthReq.Host = "127.0.0.1:4317"
	if res, err := server.Client().Do(unauthReq); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /mcp, got err=%v status=%v", err, res)
	}

	// Authorized Streamable HTTP MCP client inspects live workspace state.
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-remote-agent", Version: "0.1.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: server.URL + "/mcp",
		HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			r2 := r.Clone(r.Context())
			r2.Host = "127.0.0.1:4317"
			r2.Header.Set("Authorization", "Bearer "+mcpInfo.Token)
			return http.DefaultTransport.RoundTrip(r2)
		})},
	}
	mcpSess, err := mcpClient.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("connect dynamic /mcp: %v", err)
	}
	defer mcpSess.Close()
	wsRes, err := mcpSess.CallTool(ctx, &mcp.CallToolParams{Name: "inspect_workspace"})
	if err != nil || wsRes.IsError {
		t.Fatalf("inspect_workspace over dynamic /mcp failed: %+v %v", wsRes, err)
	}
	rawWS, _ := json.Marshal(wsRes.StructuredContent)
	if !strings.Contains(string(rawWS), `"workspace/t13"`) || !strings.Contains(string(rawWS), `"Note.md"`) {
		t.Fatalf("dynamic /mcp inspect_workspace missing terminal or note: %s", rawWS)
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

	var herdr acp.HerdrStatus
	call(http.MethodGet, "/api/agent/herdr?group=g1", "", &herdr)
	if !herdr.Available || !herdr.AppAvailable || len(herdr.Machines) != 2 || len(herdr.Terminals) != 1 || !herdr.Terminals[0].InVault {
		t.Fatalf("unexpected scoped herdr status: %+v", herdr)
	}
	var external []acp.HerdrTerminal
	call(http.MethodGet, "/api/agent/herdr/external?group=g1", "", &external)
	if len(external) != 1 || external[0].Address != "workspace/t13" {
		t.Fatalf("unexpected external terminals: %+v", external)
	}
	call(http.MethodPost, "/api/agent/herdr/bind", `{"terminal":"workspace/t13","group_id":"g1"}`, nil)
	call(http.MethodPost, "/api/agent/herdr/unbind", `{"terminal":"workspace/t13"}`, nil)
	var spawned acp.HerdrTerminal
	call(http.MethodPost, "/api/agent/herdr/spawn", `{"machine":"workspace","cwd":"/data/workspace/app"}`, &spawned)
	if spawned.Address != "workspace/t9" || spawned.Machine != "workspace" {
		t.Fatalf("unexpected spawned terminal: %+v", spawned)
	}
	call(http.MethodPost, "/api/agent/herdr/kill", `{"terminal":"workspace/t9"}`, nil)
	call(http.MethodPost, "/api/agent/herdr/machine/add", `{"target":"box2","name":"box2"}`, nil)
	call(http.MethodPost, "/api/agent/herdr/machine/connect", `{"name":"box2"}`, nil)
	call(http.MethodPost, "/api/agent/herdr/machine/remove", `{"name":"box2"}`, nil)
	call(http.MethodPost, "/api/agent/herdr/focus", `{"terminal":"t5","mode":"peek"}`, nil)
	call(http.MethodPost, "/api/agent/herdr/keys", `{"terminal":"t5","keys":["Enter"]}`, nil)

	var sess acp.SessionInfo
	call(http.MethodPost, "/api/agent/start", `{"card_id":"web-1","terminal":"t5"}`, &sess)
	if sess.Runtime != "herdr" || sess.Terminal != "t5" {
		t.Fatalf("unexpected attached session: %+v", sess)
	}
	preview := func(action string) acp.HerdrFrame {
		var frame acp.HerdrFrame
		call(http.MethodPost, "/api/agent/herdr/watch", fmt.Sprintf(`{"card_id":"web-1","watch_id":"w1","generation":%d,"action":%q}`, sess.Generation, action), &frame)
		return frame
	}
	if f := preview("open"); f.Cols != 100 || f.Rows != 32 || !f.CanControl {
		t.Fatalf("wrong terminal size: %+v", f)
	}
	if b, err := base64.StdEncoding.DecodeString(preview("read").Data); err != nil || !strings.Contains(string(b), "Approved and updated Note.md") {
		t.Fatalf("unexpected terminal bytes: %q %v", b, err)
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
