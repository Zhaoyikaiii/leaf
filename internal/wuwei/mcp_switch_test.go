package wuwei

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"wuwei.local/app/internal/index"
)

func subscribeDynamicMCP(t *testing.T, h *libraryHost) (*mcp.ClientSession, <-chan string) {
	t.Helper()
	ctx := t.Context()
	updates := make(chan string, 32)
	c, s := mcp.NewInMemoryTransports()
	session, err := newDynamicMCPServer(h.activeApp, h.current.root).Connect(ctx, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	cli := mcp.NewClient(&mcp.Implementation{Name: "switch-test", Version: "1"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) {
			select {
			case updates <- r.Params.URI:
			default:
			}
		},
	})
	client, err := cli.Connect(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if err = client.Subscribe(ctx, &mcp.SubscribeParams{URI: diagnosticsResourceURI}); err != nil {
		t.Fatal(err)
	}
	return client, updates
}

func TestMCPSubscriptionAfterVaultSwitch(t *testing.T) {
	h := testLibrary(t, map[string]string{"A.md": "# A"}, "", false)
	client, updates := subscribeDynamicMCP(t, h)
	waitUpdate := func() {
		t.Helper()
		select {
		case uri := <-updates:
			if uri != diagnosticsResourceURI {
				t.Fatalf("unexpected resource %q", uri)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("did not receive diagnostics update")
		}
	}
	h.current.startIndex()
	waitForIndex(t, h.current)
	waitUpdate()
	next := t.TempDir()
	writeLibraryFile(t, next, "B.md", "# B")
	if _, err := h.open(next); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, h.current)
	waitUpdate()
	writeLibraryFile(t, next, "B.md", "[[missing]]")
	h.current.startIndex()
	waitForIndex(t, h.current)
	waitUpdate()
	res, err := client.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: diagnosticsResourceURI})
	if err != nil {
		t.Fatal(err)
	}
	var event DiagnosticsEvent
	if len(res.Contents) != 1 || json.Unmarshal([]byte(res.Contents[0].Text), &event) != nil || event.Root != h.current.root || len(event.Issues) != 1 || event.Issues[0].Path != "B.md" {
		t.Fatalf("stale diagnostics: %+v", event)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	d := h.current.subscriptions()
	deadline := time.Now().Add(3 * time.Second)
	for {
		d.mu.Lock()
		n := len(d.listeners)
		d.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("disconnected session retained by the vault")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMCPIncrementalWriteReadback(t *testing.T) {
	h := testLibrary(t, map[string]string{"schema.yaml": "lint: {enforce: true}\n", "Legacy.md": "# Legacy\n"}, "", false)
	a := h.current
	ctx := t.Context()
	client, _ := subscribeDynamicMCP(t, h)
	writeLibraryFile(t, a.root, "Legacy.md", "[[Missing]]")
	a.startIndex()
	if a.awaitIndex(ctx) == nil {
		t.Fatal("external change should fail")
	}
	proposal := "# Fresh\n"
	out, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "batch_edit", Arguments: index.BatchEditRequest{Operations: []index.BatchEditOp{{Path: "Fresh.md", Action: "create", Content: &proposal}}}})
	if err != nil || out.IsError {
		t.Fatalf("batch_edit: %+v %v", out, err)
	}
	for path, want := range map[string]string{"Legacy.md": "# Legacy\n", "Fresh.md": proposal} {
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "read_note", Arguments: noteInput{Path: path}})
		if err != nil || res.IsError {
			t.Fatalf("read_note %s: %+v %v", path, res, err)
		}
		var note indexedNote
		raw, _ := json.Marshal(res.StructuredContent)
		if json.Unmarshal(raw, &note) != nil || note.Content != want || !strings.Contains(note.IndexWarning, "Missing") {
			t.Fatalf("wrong snapshot for %q: %s", path, raw)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(a.root, "Legacy.md")); err != nil || string(raw) != "[[Missing]]" {
		t.Fatalf("external edit lost: %q %v", raw, err)
	}
}

func TestMCPWritesRequireReconnectAfterVaultSwitch(t *testing.T) {
	h := testLibrary(t, map[string]string{"A.md": "# A"}, "", false)
	original := h.current.root
	const token = "switch-test-only"
	server := httptest.NewTestServer(t, dynamicMCPHandler(h.activeApp, token))
	clientHTTP := server.Client()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	connect := func() *mcp.ClientSession {
		t.Helper()
		transport := &mcp.StreamableClientTransport{
			Endpoint:   server.URL + "/mcp",
			HTTPClient: &http.Client{Transport: bearerRoundTripper{token: token, base: clientHTTP.Transport}},
		}
		client, err := mcp.NewClient(&mcp.Implementation{Name: "switch-test", Version: "1"}, nil).Connect(ctx, transport, nil)
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	client := connect()
	defer client.Close()
	next := t.TempDir()
	writeLibraryFile(t, next, "B.md", "# B")
	body := "# From A"
	create := &mcp.CallToolParams{Name: "create_note", Arguments: index.CreateRequest{Path: "New.md", Content: &body}}
	batch := &mcp.CallToolParams{Name: "batch_edit", Arguments: index.BatchEditRequest{Operations: []index.BatchEditOp{{Path: "New.md", Action: "create", Content: &body}}}}
	for _, root := range []string{next, original} {
		if _, err := h.open(root); err != nil {
			t.Fatal(err)
		}
		waitForIndex(t, h.current)
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "describe_schema", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("read after switch: %+v %v", res, err)
		}
		for _, call := range []*mcp.CallToolParams{create, batch} {
			res, err := client.CallTool(ctx, call)
			if err != nil || !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "reconnect") {
				t.Fatalf("stale session %s: %+v %v", call.Name, res, err)
			}
		}
		if _, err := os.Stat(filepath.Join(root, "New.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected file in %s: %v", root, err)
		}
	}
	fresh := connect()
	defer fresh.Close()
	res, err := fresh.CallTool(ctx, batch)
	if err != nil || res.IsError {
		t.Fatalf("reconnected session: %+v %v", res, err)
	}
	if raw, err := os.ReadFile(filepath.Join(original, "New.md")); err != nil || string(raw) != body {
		t.Fatalf("new file: %q %v", raw, err)
	}
}

func TestLoadOrCreateMCPTokenPersistsAndWiresHost(t *testing.T) {
	t.Setenv("WUWEI_MCP_TOKEN", "")
	dataDir := t.TempDir()
	tok1 := loadOrCreateMCPToken(dataDir)
	if len(tok1) != 64 {
		t.Fatalf("expected 64-char hex token, got len=%d", len(tok1))
	}
	tok2 := loadOrCreateMCPToken(dataDir)
	if tok2 != tok1 {
		t.Fatalf("expected persisted token across restarts: %q != %q", tok2, tok1)
	}

	t.Setenv("WUWEI_MCP_PORT", "0")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lib := NewLibrary(ctx, dataDir, "")
	defer CloseLibrary(lib)
	info, err := StartDynamicMCP(ctx, lib)
	if err != nil {
		t.Fatalf("StartDynamicMCP: %v", err)
	}
	if info.Token != tok1 {
		t.Fatalf("StartDynamicMCP did not reuse persisted token")
	}
	hostInfo := lib.host.mcpInfo()
	if hostInfo == nil || hostInfo.Token != tok1 || hostInfo.Port != info.Port {
		t.Fatalf("StartDynamicMCP did not wire MCPInfo onto library host: %+v", hostInfo)
	}

	t.Setenv("WUWEI_MCP_TOKEN", "custom-env-override")
	if got := loadOrCreateMCPToken(dataDir); got != "custom-env-override" {
		t.Fatalf("expected WUWEI_MCP_TOKEN env override, got %q", got)
	}
}
