package wuwei

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"wuwei.local/app/internal/acp"
)

func TestShellWorkspaceMCP(t *testing.T) {
	h := testLibrary(t, map[string]string{"A.md": "# A\n", "B.md": "# Private B\n", "C.md": "# C\n"}, "", false)
	h.setMCPInfo(4317, "admin")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	root := h.current.root
	a := WorkspaceGroupSnapshot{ID: "a", Name: "Alpha", ActiveNote: "A.md", Selected: true, Cards: []WorkspaceCardSnapshot{{Path: "A.md"}}}
	b := WorkspaceGroupSnapshot{ID: "b", Name: "Bravo", ActiveNote: "B.md", Cards: []WorkspaceCardSnapshot{{Path: "B.md"}}}
	publish := func(groups ...WorkspaceGroupSnapshot) {
		t.Helper()
		if err := h.syncWorkspace(WorkspaceStateSnapshot{Root: root, Available: true, Groups: groups}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.IssueWorkspace(root, a.ID, ""); err == nil {
		t.Fatal("authorized without live workspace")
	}
	publish(a, b)
	if _, err := h.IssueWorkspace(t.TempDir(), a.ID, ""); err == nil {
		t.Fatal("authorized different vault")
	}
	mux := http.NewServeMux()
	h.workspaceRoutes(mux)
	mux.Handle("/mcp", dynamicMCPHandler(h.activeApp, "admin"))
	srv := httptest.NewTestServer(t, mux)
	clientHTTP := srv.Client()
	endpoint := srv.URL + "/mcp/workspace"
	issueWithAccess := func(group, access string) *acp.WorkspaceGrant {
		t.Helper()
		g, err := h.IssueWorkspace(root, group, access)
		if err != nil {
			t.Fatal(err)
		}
		if !g.Activate("t-"+group, func(context.Context) ([]acp.HerdrTerminal, error) {
			return []acp.HerdrTerminal{{Address: "t-a", GroupID: "a"}, {Address: "t-b", GroupID: "b", Title: "Private B"}}, nil
		}) {
			t.Fatal("activation failed")
		}
		return g
	}
	issue := func(group string) *acp.WorkspaceGrant { return issueWithAccess(group, "") }
	ga, gb := issue("a"), issue("b")
	if ga.Token == gb.Token || ga.Token == "admin" || !strings.HasSuffix(ga.URL, "/mcp/workspace") {
		t.Fatal("expected distinct credentials")
	}
	client := func(g *acp.WorkspaceGrant, updates chan string) *mcp.ClientSession {
		t.Helper()
		cli := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{
			ResourceUpdatedHandler: func(_ context.Context, r *mcp.ResourceUpdatedNotificationRequest) {
				if updates != nil {
					updates <- r.Params.URI
				}
			},
		})
		s, err := cli.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerRoundTripper{token: g.Token, base: clientHTTP.Transport}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	updates := make(chan string, 32)
	ca, cb := client(ga, updates), client(gb, nil)
	defer ca.Close()
	defer cb.Close()
	get := func(url, token string, want int) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := clientHTTP.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("HTTP %d want %d", res.StatusCode, want)
		}
		if want == 200 {
			var v workspaceView
			if json.NewDecoder(res.Body).Decode(&v) != nil || v.GroupID != "a" || len(v.Terminals) != 1 || v.Terminals[0].Address != "t-a" {
				t.Fatalf("unexpected snapshot %+v", v)
			}
		}
	}
	get(endpoint+"/context", ga.Token, 200)
	// A forwarded port cannot be used with another valid group's token or
	// as a proxy to the full vault endpoint.
	h.current.workspace.mu.Lock()
	forwarded := h.tunnelHandler(h.current.workspace.grants[ga.Token])
	h.current.workspace.mu.Unlock()
	for _, tc := range []struct {
		path, token string
		want        int
	}{
		{"/mcp/workspace/context", ga.Token, 200},
		{"/mcp/workspace/context", gb.Token, 401},
		{"/mcp/workspace/context", "admin", 401},
		{"/mcp", ga.Token, 404},
		{"/api/mcp", ga.Token, 404},
	} {
		request := httptest.NewRequest("GET", tc.path, nil)
		request.Header.Set("Authorization", "Bearer "+tc.token)
		result := httptest.NewRecorder()
		forwarded.ServeHTTP(result, request)
		if result.Code != tc.want {
			t.Fatalf("forwarding %s returned %d", tc.path, result.Code)
		}
	}
	w := &h.current.workspace
	w.mu.Lock()
	w.freshUntil = time.Now().Add(-time.Second)
	w.mu.Unlock()
	get(endpoint+"/context", ga.Token, 503)
	if _, err := h.IssueWorkspace(root, a.ID, ""); err == nil {
		t.Fatal("expired snapshot allowed spawn")
	}
	publish(a, b)
	get(endpoint+"/context", ga.Token, 200)
	get(endpoint+"/context", "admin", 401)
	req, _ := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	req.Header.Set("Authorization", "Bearer "+gb.Token)
	req.Header.Set("Mcp-Session-Id", ca.ID())
	req.Header.Set("Accept", "text/event-stream")
	res, err := clientHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatalf("cross-grant session response %d", res.StatusCode)
	}
	if _, err := h.PromptWorkspace(ctx, root, "b", "t-a"); err == nil {
		t.Fatal("accepted mismatched prompt")
	}

	get(srv.URL+"/mcp", ga.Token, 401)
	tool := func(c *mcp.ClientSession, name string, in, out any) {
		t.Helper()
		res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
		if out == nil {
			if err == nil && !res.IsError {
				t.Fatalf("%s unexpectedly allowed", name)
			}
			return
		}
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
		data, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
		if c == ca && (strings.Contains(string(data), "Bravo") || strings.Contains(string(data), "Private B") || strings.Contains(string(data), "B.md")) {
			t.Fatalf("leak: %s", data)
		}
	}
	inspect := func(c *mcp.ClientSession) workspaceView {
		t.Helper()
		var v workspaceView
		tool(c, "inspect_workspace", inspectWorkspaceInput{}, &v)
		return v
	}
	before := inspect(ca)
	if before.ActiveNote != "A.md" || len(before.Cards) != 1 || before.Cards[0].ContentHash == "" || inspect(cb).ActiveNote != "B.md" {
		t.Fatal("incorrect starting state")
	}
	for _, p := range []string{"B.md", "../B.md", "A.md/../B.md", "a.md", "C.md", ""} {
		tool(ca, "read_note", noteInput{Path: p}, nil)
	}
	tool(cb, "read_note", noteInput{Path: "A.md"}, nil)
	tools, err := ca.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatalf("tool surface %v %v", tools, err)
	}
	if err := ca.Subscribe(ctx, &mcp.SubscribeParams{URI: workspaceURI}); err != nil {
		t.Fatal(err)
	}
	wait := func() {
		t.Helper()
		select {
		case uri := <-updates:
			if uri != workspaceURI {
				t.Fatalf("uri %s", uri)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing context update")
		}
	}
	a.Selected, b.Selected = false, true
	b.Name = "Beta"
	publish(a, b)
	if inspect(ca).Version != before.Version {
		t.Fatal("other group's change leaked")
	}
	select {
	case <-updates:
		t.Fatal("spurious notification")
	case <-time.After(120 * time.Millisecond):
	}
	a.Name = "Renamed"
	a.Cards[0].Pinned = true
	a.Cards = append(a.Cards, WorkspaceCardSnapshot{Path: "C.md"})
	a.ActiveNote = "C.md"
	publish(a, b)
	wait()
	v := inspect(ca)
	prompt, err := h.PromptWorkspace(ctx, root, "a", "t-a")
	if err != nil || !strings.Contains(prompt, "C.md") || strings.Contains(prompt, "B.md") {
		t.Fatalf("wrong prompt %q: %v", prompt, err)
	}
	if v.ActiveNote != "C.md" || !v.Cards[0].Pinned || v.Name != "Renamed" || v.Version == before.Version {
		t.Fatalf("stale %+v", v)
	}
	writeLibraryFile(t, root, "C.md", "# Fresh\n")
	h.current.startIndex()
	waitForIndex(t, h.current)
	wait()
	var n workspaceNote
	tool(ca, "read_note", noteInput{Path: "C.md"}, &n)
	if n.Content != "# Fresh\n" || n.Version == v.Version || n.ContentHash == v.Cards[1].ContentHash {
		t.Fatalf("stale body %+v", n)
	}
	a.Cards = a.Cards[:1]
	a.Cards[0].Minimized = true
	publish(a, b)
	wait()
	tool(ca, "read_note", noteInput{Path: "C.md"}, nil)
	resource, err := ca.ReadResource(ctx, &mcp.ReadResourceParams{URI: workspaceURI})
	var minimized workspaceView
	if err != nil || json.Unmarshal([]byte(resource.Contents[0].Text), &minimized) != nil || minimized.ActiveNote != "" || !minimized.Cards[0].Minimized {
		t.Fatalf("stale resource %+v %v", minimized, err)
	}
	publish(b)
	publish(a, b)
	get(endpoint+"/context", ga.Token, 401)
	tool(ca, "inspect_workspace", inspectWorkspaceInput{}, nil)
	if inspect(cb).Name != "Beta" {
		t.Fatal("unrelated grant revoked")
	}
	meta := issueWithAccess("a", "metadata")
	restricted := client(meta, nil)
	defer restricted.Close()
	allowed, err := restricted.ListTools(ctx, nil)
	if err != nil || len(allowed.Tools) != 1 || allowed.Tools[0].Name != "inspect_workspace" {
		t.Fatalf("metadata tools: %v %v", allowed, err)
	}
	tool(restricted, "read_note", noteInput{Path: "A.md"}, nil)
	off := issueWithAccess("a", "off")
	get(endpoint+"/context", off.Token, 401)
	if prompt, err := h.PromptWorkspace(ctx, root, "a", "t-a"); err != nil || prompt != "" {
		t.Fatalf("disabled prompt %q %v", prompt, err)
	}
	fresh := issue("a")
	h.RevokeTerminal("t-a")
	get(endpoint+"/context", fresh.Token, 401)
	if _, err := h.open(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	get(endpoint+"/context", gb.Token, 401)
	tool(cb, "inspect_workspace", inspectWorkspaceInput{}, nil)
}

func TestShellRejectsGlobalStdio(t *testing.T) {
	t.Setenv("WUWEI_WORKSPACE_ID", "a")
	if err := Run([]string{"mcp", "-root", t.TempDir()}); err == nil || !strings.Contains(err.Error(), "WUWEI_MCP_URL") {
		t.Fatalf("unexpected result %v", err)
	}
}
