package wuwei

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"wuwei.local/app/internal/acp"
	hostv1 "wuwei.local/app/internal/hostpb/wuwei/host/v1"
)

type mockHostService struct {
	hostv1.UnimplementedHostServiceServer
	requests  chan proto.Message
	stopped   chan struct{}
	infos     atomic.Int32
	blockInfo atomic.Bool
}

func installMockHost(t *testing.T) *mockHostService {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mock := &mockHostService{requests: make(chan proto.Message, 16), stopped: make(chan struct{}, 2)}
	server := grpc.NewServer()
	hostv1.RegisterHostServiceServer(server, mock)
	go server.Serve(ln)
	t.Cleanup(server.Stop)
	t.Setenv("WUWEI_HOSTD_DISABLE", "")
	t.Setenv("WUWEI_HOSTD_ADDR", ln.Addr().String())
	return mock
}

func (s *mockHostService) check(t *testing.T, want proto.Message) {
	t.Helper()
	select {
	case got := <-s.requests:
		if !proto.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	default:
		t.Fatalf("missing %T", want)
	}
}

func (s *mockHostService) GetHostInfo(ctx context.Context, req *hostv1.GetHostInfoRequest) (*hostv1.GetHostInfoResponse, error) {
	s.infos.Add(1)
	if s.blockInfo.Load() {
		s.requests <- req
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &hostv1.GetHostInfoResponse{Host: &hostv1.HostInfo{MachineId: "desk"}}, nil
}

func (s *mockHostService) ListMachines(_ context.Context, r *hostv1.ListMachinesRequest) (*hostv1.ListMachinesResponse, error) {
	s.requests <- r
	return &hostv1.ListMachinesResponse{Machines: []*hostv1.MachineInfo{{Name: "desk", Local: true}, {Name: "devbox"}}}, nil
}

func (s *mockHostService) AddMachine(_ context.Context, r *hostv1.AddMachineRequest) (*hostv1.AddMachineResponse, error) {
	s.requests <- r
	return &hostv1.AddMachineResponse{Machine: &hostv1.MachineInfo{Name: r.Name, Target: r.Target, Temporary: r.Temporary}}, nil
}

func (s *mockHostService) ConnectMachine(_ context.Context, r *hostv1.ConnectMachineRequest) (*hostv1.ConnectMachineResponse, error) {
	s.requests <- r
	return &hostv1.ConnectMachineResponse{Machine: &hostv1.MachineInfo{Name: r.Name, State: "connected"}}, nil
}

func (s *mockHostService) RemoveMachine(_ context.Context, r *hostv1.RemoveMachineRequest) (*hostv1.RemoveMachineResponse, error) {
	s.requests <- r
	return &hostv1.RemoveMachineResponse{}, nil
}

func (s *mockHostService) ListAgents(_ context.Context, r *hostv1.ListAgentsRequest) (*hostv1.ListAgentsResponse, error) {
	s.requests <- r
	return &hostv1.ListAgentsResponse{
		Agents: []*hostv1.AgentInstance{{AgentId: "term"}}, Machines: []*hostv1.MachineInfo{{Name: r.Machine}},
	}, nil
}

func (s *mockHostService) SpawnAgent(_ context.Context, r *hostv1.SpawnAgentRequest) (*hostv1.SpawnAgentResponse, error) {
	s.requests <- r
	return &hostv1.SpawnAgentResponse{Agent: &hostv1.AgentInstance{AgentId: "term", Kind: r.Kind}}, nil
}

func (s *mockHostService) KillAgent(_ context.Context, r *hostv1.KillAgentRequest) (*hostv1.KillAgentResponse, error) {
	s.requests <- r
	if r.AgentId == "missing" {
		return nil, status.Error(codes.NotFound, "missing agent")
	}
	return &hostv1.KillAgentResponse{}, nil
}

func (s *mockHostService) SendPrompt(_ context.Context, r *hostv1.SendPromptRequest) (*hostv1.SendPromptResponse, error) {
	s.requests <- r
	return &hostv1.SendPromptResponse{Accepted: true, Turn: 13, ReplyText: r.Text}, nil
}

func (s *mockHostService) RespondPermission(_ context.Context, r *hostv1.RespondPermissionRequest) (*hostv1.RespondPermissionResponse, error) {
	s.requests <- r
	return &hostv1.RespondPermissionResponse{}, nil
}

func (s *mockHostService) ReportHookEvent(_ context.Context, r *hostv1.ReportHookEventRequest) (*hostv1.ReportHookEventResponse, error) {
	s.requests <- r
	return &hostv1.ReportHookEventResponse{}, nil
}

func mockHostEvent(seq uint64) *hostv1.HostEvent {
	return &hostv1.HostEvent{Seq: seq, AgentId: "term", Payload: &hostv1.HostEvent_Message{Message: &hostv1.MessageEvent{Role: "assistant", Text: "line\ntwo"}}}
}

func (s *mockHostService) ListRecentEvents(_ context.Context, r *hostv1.ListRecentEventsRequest) (*hostv1.ListRecentEventsResponse, error) {
	s.requests <- r
	return &hostv1.ListRecentEventsResponse{Events: []*hostv1.HostEvent{mockHostEvent(r.AfterSeq + 1)}}, nil
}

func (s *mockHostService) SubscribeEvents(r *hostv1.SubscribeEventsRequest, stream hostv1.HostService_SubscribeEventsServer) error {
	s.requests <- r
	defer func() { s.stopped <- struct{}{} }()
	for i := uint64(1); i <= 2; i++ {
		if err := stream.Send(&hostv1.SubscribeEventsResponse{Event: mockHostEvent(r.AfterSeq + i)}); err != nil {
			return err
		}
	}
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (s *mockHostService) PreviewLaunchPlan(_ context.Context, r *hostv1.PreviewLaunchPlanRequest) (*hostv1.PreviewLaunchPlanResponse, error) {
	s.requests <- r
	return &hostv1.PreviewLaunchPlanResponse{Plan: &hostv1.LaunchPlan{Agent: r.Agent, AllowedServers: r.Rule.GetServers()}}, nil
}

func (s *mockHostService) DiscoverCapabilities(_ context.Context, r *hostv1.DiscoverCapabilitiesRequest) (*hostv1.DiscoverCapabilitiesResponse, error) {
	s.requests <- r
	if r.Machine == "offline" {
		return nil, status.Error(codes.Unavailable, "peer disconnected")
	}
	return &hostv1.DiscoverCapabilitiesResponse{Catalogs: map[string]*hostv1.AgentCapabilityCatalog{
		"codex": {Servers: []string{"host-docs"}}, "claude": {Skills: []string{"host-review"}}, "extra": {},
	}}, nil
}

func TestHostHTTPRoutes(t *testing.T) {
	mock := installMockHost(t)
	h := testLibrary(t, nil, "", false)
	root := h.activeRoot()
	_, err := h.setAgentConfig(acp.Config{Capabilities: []acp.CapabilityRule{
		{Workspace: "metadata"},
		{Agent: "codex", MCP: "only", Servers: []string{"docs"}, Tools: map[string][]string{"docs": {"lookup"}}},
		{Root: root, Group: "g", Agent: "codex", Skills: "off"},
		{Root: root, Workflow: "flow", Node: "n", Agent: "codex", Skills: "only", SkillNames: []string{"review"}},
		{Root: root, Group: "other", MCP: "only", Servers: []string{"unrelated"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.handler("4317", "")
	call := func(path, body string, want int, contains ...string) {
		t.Helper()
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		r := httptest.NewRequestWithContext(t.Context(), method, "http://127.0.0.1:4317/api/host/"+path, strings.NewReader(body))
		r.Header.Set("X-Wuwei-Request", "1")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || !json.Valid(w.Body.Bytes()) || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		for _, part := range contains {
			if !strings.Contains(w.Body.String(), part) {
				t.Fatalf("%s: missing %s in %s", path, part, w.Body)
			}
		}
	}
	call("info", "", 200, `"machine_id":"desk"`)
	call("machines", "", 200, `[{"name":"desk","local":true},{"name":"devbox"}]`)
	mock.check(t, &hostv1.ListMachinesRequest{})
	call("machines/add", `{"name":"devbox","target":"user@dev","session":"work","temporary":true}`, 201, `"name":"devbox"`, `"target":"user@dev"`, `"temporary":true`)
	mock.check(t, &hostv1.AddMachineRequest{Name: "devbox", Target: "user@dev", Session: "work", Temporary: true})
	call("machines/connect", `{"name":"devbox"}`, 200, `"name":"devbox"`, `"state":"connected"`)
	mock.check(t, &hostv1.ConnectMachineRequest{Name: "devbox"})
	call("machines/remove", `{"name":"devbox"}`, 200, `"ok":true`)
	mock.check(t, &hostv1.RemoveMachineRequest{Name: "devbox"})
	call("agents?machine=local&group=g&unmanaged=1&finished=true", "", 200, `"agents":[{"agent_id":"term"}]`, `"machines":[{"name":"local"}]`)
	mock.check(t, &hostv1.ListAgentsRequest{Machine: "local", GroupId: "g", VaultRoot: root, IncludeUnmanaged: true, IncludeFinished: true})
	call("agents?root=elsewhere", "", 200)
	mock.check(t, &hostv1.ListAgentsRequest{VaultRoot: "elsewhere"})
	call("agents/spawn", `{"kind":"codex","group_id":"g","args":["--test"]}`, 201, `"agent_id":"term"`)
	codex := acp.CapabilityRule{Workspace: "metadata", MCP: "only", Servers: []string{"docs"}, Tools: map[string][]string{"docs": {"lookup"}}, Skills: "off"}
	workspace := acp.CapabilityRuleToProto(acp.CapabilityRule{Workspace: "metadata"})
	mock.check(t, &hostv1.SpawnAgentRequest{Kind: "codex", GroupId: "g", VaultRoot: root, Args: []string{"--test"},
		CapabilityRules: map[string]*hostv1.CapabilityRule{"codex": acp.CapabilityRuleToProto(codex), "claude": workspace, "agy": workspace}})
	call("agents/spawn", `{"kind":"shell","groupId":"g","capabilityRules":{"claude":{"skills":"SKILL_FILTER_MODE_OFF"}}}`, 201)
	mock.check(t, &hostv1.SpawnAgentRequest{Kind: "shell", GroupId: "g", VaultRoot: root,
		CapabilityRules: map[string]*hostv1.CapabilityRule{"claude": {Skills: hostv1.SkillFilterMode_SKILL_FILTER_MODE_OFF}}})
	call("prompt", `{"agent_id":"term","text":"hello","timeout_seconds":10,"wait":true}`, 200, `"turn":"13"`, `"reply_text":"hello"`)
	mock.check(t, &hostv1.SendPromptRequest{AgentId: "term", Text: "hello", TimeoutSeconds: 10, Wait: true})
	call("permission", `{"agent_id":"term","request_id":"q","option_id":"once","allow":true}`, 200, `"ok":true`)
	mock.check(t, &hostv1.RespondPermissionRequest{AgentId: "term", RequestId: "q", OptionId: "once", Allow: true})
	call("hook", `{"agent_id":"term","agent_kind":"claude","hook_name":"PreToolUse","tool_name":"Read","input_json":"{}","metadata":{"key":"value"}}`, 200, `"ok":true`)
	mock.check(t, &hostv1.ReportHookEventRequest{AgentId: "term", AgentKind: "claude", HookName: "PreToolUse", ToolName: "Read", InputJson: "{}", Metadata: map[string]string{"key": "value"}})
	call("events?machine=desk&agent_id=term&after_seq=11&limit=5", "", 200, `"seq":"12"`, `"message":{`, `"text":"line\ntwo"`)
	mock.check(t, &hostv1.ListRecentEventsRequest{Machine: "desk", AgentId: "term", AfterSeq: 11, Limit: 5})
	call("launch-plan", `{"agent":"codex","group":"g","workflow":"flow","node":"n"}`, 200, `"allowed_servers":["docs"]`)
	codex.Skills, codex.SkillNames = "only", []string{"review"}
	mock.check(t, &hostv1.PreviewLaunchPlanRequest{Agent: "codex", Root: root, WorkspaceScoped: true, Rule: acp.CapabilityRuleToProto(codex)})
	call("agents/kill", `{"agent_id":"term"}`, 200, `"ok":true`)
	mock.check(t, &hostv1.KillAgentRequest{AgentId: "term"})
	call("agents/kill", `{"agent_id":"missing"}`, 404, "missing agent")
	mock.check(t, &hostv1.KillAgentRequest{AgentId: "missing"})
	call("events?limit=-1", "", 400, "error")
	call("hook", `{"unknown":1}`, 400, "error")
	call("prompt", `{}{}`, 400, "error")
	call("hook", strings.Repeat(" ", 256<<10)+"{}", 413, "error")
	if mock.infos.Load() != 2 {
		t.Fatalf("expected a single handshake plus /info, got %d calls", mock.infos.Load())
	}
}

func TestHostHTTPRemoteCapabilities(t *testing.T) {
	mock := installMockHost(t)
	h := testLibrary(t, nil, "", false)
	handler := h.handler("4317", "")
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:4317/api/"+path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := get("host/machines"); w.Code != 200 {
		t.Fatalf("list machines: %d %s", w.Code, w.Body)
	}
	mock.check(t, &hostv1.ListMachinesRequest{})
	w := get("agent/capabilities?machine=devbox&kind=skill")
	var catalog map[string]acp.CapabilityCatalog
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || !slices.Equal(catalog["claude"].Skills, []string{"host-review"}) {
		t.Fatalf("remote skills: %d %s", w.Code, w.Body)
	}
	mock.check(t, &hostv1.DiscoverCapabilitiesRequest{Machine: "devbox", Kind: hostv1.CapabilityKind_CAPABILITY_KIND_SKILL, Root: h.activeRoot()})
	w = get("agent/capabilities?kind=mcp&machine=offline")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "wuwei-hostd") || !strings.Contains(w.Body.String(), "peer disconnected") {
		t.Fatalf("offline machine: %d %s", w.Code, w.Body)
	}
	mock.check(t, &hostv1.DiscoverCapabilitiesRequest{Machine: "offline", Kind: hostv1.CapabilityKind_CAPABILITY_KIND_MCP, Root: h.activeRoot()})
	if n := mock.infos.Load(); n != 1 {
		t.Fatalf("expected discovery to reuse the machine connection, got %d handshakes", n)
	}
	t.Setenv("WUWEI_HOSTD_DISABLE", "1")
	if got, err := acp.DiscoverCapabilitiesForMachine(t.Context(), "mcp", h.activeRoot(), "devbox"); err == nil || !strings.Contains(err.Error(), "wuwei-hostd") || got != nil {
		t.Fatalf("disabled hostd must not return a local catalog: %v %v", got, err)
	}
}

func TestHostHTTPEventStream(t *testing.T) {
	mock := installMockHost(t)
	h := &libraryHost{ctx: t.Context()}
	t.Cleanup(h.close)
	server := httptest.NewTestServer(t, h.handler("0", ""))
	client := server.Client()
	for _, viaHeader := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/host/events?machine=desk&agent=term&after_seq=41&unmanaged=true", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "127.0.0.1:0"
		if viaHeader {
			req.Header.Set("Accept", "application/json, text/event-stream")
		} else {
			req.URL.RawQuery += "&stream=1"
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			t.Fatalf("unexpected SSE response %s %v", res.Status, res.Header)
		}
		scanner := bufio.NewScanner(res.Body)
		for _, seq := range []uint64{42, 43} {
			if !scanner.Scan() || !strings.HasPrefix(scanner.Text(), "data: ") {
				t.Fatalf("expected data: %q %v", scanner.Text(), scanner.Err())
			}
			var ev hostv1.HostEvent
			if err := protojson.Unmarshal(scanner.Bytes()[len("data: "):], &ev); err != nil || !proto.Equal(&ev, mockHostEvent(seq)) {
				t.Fatalf("wrong SSE event %s: %v", scanner.Text(), err)
			}
			if !scanner.Scan() || scanner.Text() != "" {
				t.Fatal("missing SSE frame delimiter")
			}
		}
		mock.check(t, &hostv1.SubscribeEventsRequest{Machine: "desk", AgentId: "term", AfterSeq: 41, IncludeUnmanaged: true})
		res.Body.Close()
		select {
		case <-mock.stopped:
		case <-ctx.Done():
			t.Fatal("gRPC subscription survived HTTP disconnect")
		}
		cancel()
	}
}

func TestHostUnavailableAndRecovery(t *testing.T) {
	h := &libraryHost{ctx: t.Context()}
	t.Cleanup(h.close)
	t.Setenv("WUWEI_HOSTD_DISABLE", "")
	t.Setenv("WUWEI_HOSTD_ADDR", "")
	t.Setenv("WUWEI_HOSTD_BIN", filepath.Join(t.TempDir(), "absent"))
	handler := h.handler("0", "")
	req := httptest.NewRequestWithContext(t.Context(), "GET", "http://127.0.0.1:0/api/host/info", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	var problem struct{ Error string }
	if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || w.Code != 503 || !strings.Contains(problem.Error, "wuwei-hostd") {
		t.Fatalf("expected hostd error, got %d %s", w.Code, w.Body)
	}
	installMockHost(t)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("failed to retry dial: %s", w.Body)
	}
}

func TestHostManagerLifecycle(t *testing.T) {
	mock := installMockHost(t)
	m := acp.NewManager(acp.Options{})
	t.Cleanup(m.Retire)
	ctx := t.Context()
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			if _, err := m.HostClient(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	c, err := m.HostClient(ctx)
	if err != nil || mock.infos.Load() != 1 {
		t.Fatalf("handshakes=%d error=%v", mock.infos.Load(), err)
	}
	m.CloseAll()
	if _, err := c.GetHostInfo(ctx); err == nil {
		t.Fatal("client survived CloseAll")
	}
	again, err := m.HostClient(ctx)
	if err != nil || again == c {
		t.Fatalf("manager did not reconnect: %v", err)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	replacement, err := m.HostClient(ctx)
	if err != nil || replacement == again {
		t.Fatalf("manager reused a closed client: %v", err)
	}
	m.Retire()
	if _, err := replacement.GetHostInfo(ctx); err == nil {
		t.Fatal("client survived retirement")
	}
	if _, err := m.HostClient(ctx); err == nil {
		t.Fatal("retired manager reconnected")
	}
}

func TestHostRetireDuringDial(t *testing.T) {
	mock := installMockHost(t)
	mock.blockInfo.Store(true)
	m := acp.NewManager(acp.Options{})
	t.Cleanup(m.Retire)
	result := make(chan error, 1)
	go func() {
		_, err := m.HostClient(t.Context())
		result <- err
	}()
	select {
	case <-mock.requests:
	case <-time.After(5 * time.Second):
		t.Fatal("handshake did not start")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.HostClient(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("second caller: %v", err)
	}
	m.Retire()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("in-flight dial returned %v", err)
	}
}

func TestHostCapabilityConversion(t *testing.T) {
	for _, rule := range []acp.CapabilityRule{
		{Root: "a", Group: "g", Agent: "codex", Workflow: "w", Node: "n", Workspace: "metadata", MCP: "only", Servers: []string{"docs"}, Tools: map[string][]string{"docs": {"lookup", "read"}}, Skills: "except", SkillNames: []string{"deploy"}},
		{Workspace: "read", MCP: "default", Skills: "only", SkillNames: []string{"review"}},
		{Workspace: "off", Skills: "off"},
		{Skills: "default"},
		{},
	} {
		p := acp.CapabilityRuleToProto(rule)
		if got := acp.CapabilityRuleFromProto(p); !reflect.DeepEqual(got, rule) {
			t.Fatalf("got %+v want %+v", got, rule)
		}
		if rule.Tools != nil {
			if p.Mcp != hostv1.McpFilterMode_MCP_FILTER_MODE_ONLY || p.Workspace != hostv1.WorkspaceAccessMode_WORKSPACE_ACCESS_MODE_METADATA || p.Skills != hostv1.SkillFilterMode_SKILL_FILTER_MODE_EXCEPT {
				t.Fatalf("incorrect modes: %v", p)
			}
			p.Tools["docs"].Tools[0] = "changed"
			if rule.Tools["docs"][0] != "lookup" {
				t.Fatal("conversion shared config storage")
			}
		}
	}
	g := acp.WorkspaceGrantToProto(&acp.WorkspaceGrant{URL: "http://localhost/mcp/workspace", Token: "test"}, "g", "root")
	if g.McpToken != "test" || g.WorkspaceId != "g" || g.VaultRoot != "root" || g.ContextUrl != "http://localhost/mcp/workspace/context" || acp.WorkspaceGrantToProto(nil, "", "") != nil {
		t.Fatal("unexpected workspace grant")
	}
}

func TestHostCapabilityDiscovery(t *testing.T) {
	mock := installMockHost(t)
	for kind, mode := range map[string]hostv1.CapabilityKind{"mcp": hostv1.CapabilityKind_CAPABILITY_KIND_MCP, "skill": hostv1.CapabilityKind_CAPABILITY_KIND_SKILL} {
		catalog, err := acp.DiscoverCapabilities(t.Context(), kind, "root")
		if err != nil || len(catalog) != 3 || !slices.Equal(catalog["codex"].Servers, []string{"host-docs"}) || !slices.Equal(catalog["claude"].Skills, []string{"host-review"}) || catalog["agy"].Skills == nil || catalog["agy"].Servers == nil {
			t.Fatalf("catalog: %+v %v", catalog, err)
		}
		mock.check(t, &hostv1.DiscoverCapabilitiesRequest{Root: "root", Kind: mode})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := acp.DiscoverCapabilities(ctx, "skill", "root"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled discovery: %v", err)
	}
}

func TestHostCapabilityPythonFallback(t *testing.T) {
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python.exe"
	}
	if _, err := exec.LookPath(python); err != nil {
		t.Skip("Python unavailable")
	}
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(key, home)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[mcp_servers.python_docs]\ncommand='test'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mock := installMockHost(t)
	t.Setenv("WUWEI_HOSTD_DISABLE", "1")
	check := func() {
		t.Helper()
		got, err := acp.DiscoverCapabilities(t.Context(), "mcp", home)
		if err != nil || !slices.Equal(got["codex"].Servers, []string{"python_docs"}) {
			t.Fatalf("expected Python fallback: %v %v", got, err)
		}
	}
	check()
	if mock.infos.Load() != 0 {
		t.Fatal("disabled discovery still contacted the daemon")
	}
	t.Setenv("WUWEI_HOSTD_DISABLE", "")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WUWEI_HOSTD_ADDR", ln.Addr().String())
	ln.Close()
	check()
}
