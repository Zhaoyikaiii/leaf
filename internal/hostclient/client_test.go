package hostclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	hostv1 "wuwei.local/app/internal/hostpb/wuwei/host/v1"
)

type testHost struct {
	hostv1.UnimplementedHostServiceServer
}

func serveHost(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	hostv1.RegisterHostServiceServer(server, testHost{})
	go server.Serve(ln)
	t.Cleanup(server.Stop)
	return ln.Addr().String()
}

func (testHost) GetHostInfo(context.Context, *hostv1.GetHostInfoRequest) (*hostv1.GetHostInfoResponse, error) {
	return &hostv1.GetHostInfoResponse{Host: &hostv1.HostInfo{Hostname: "test", HookEndpoint: "http://localhost/hook"}}, nil
}

func (testHost) ListMachines(context.Context, *hostv1.ListMachinesRequest) (*hostv1.ListMachinesResponse, error) {
	return &hostv1.ListMachinesResponse{Machines: []*hostv1.MachineInfo{{Name: "local", Local: true}}}, nil
}

func (testHost) AddMachine(_ context.Context, r *hostv1.AddMachineRequest) (*hostv1.AddMachineResponse, error) {
	return &hostv1.AddMachineResponse{Machine: &hostv1.MachineInfo{Name: r.Name, Target: r.Target}}, nil
}

func (testHost) ConnectMachine(_ context.Context, r *hostv1.ConnectMachineRequest) (*hostv1.ConnectMachineResponse, error) {
	return &hostv1.ConnectMachineResponse{Machine: &hostv1.MachineInfo{Name: r.Name, State: "connected"}}, nil
}

func (testHost) RemoveMachine(_ context.Context, r *hostv1.RemoveMachineRequest) (*hostv1.RemoveMachineResponse, error) {
	if r.Name != "remote" {
		return nil, status.Error(codes.NotFound, "machine not found")
	}
	return &hostv1.RemoveMachineResponse{}, nil
}

func (testHost) GetAgent(_ context.Context, r *hostv1.GetAgentRequest) (*hostv1.GetAgentResponse, error) {
	return &hostv1.GetAgentResponse{Agent: &hostv1.AgentInstance{AgentId: r.AgentId}}, nil
}

func (testHost) LabelAgent(_ context.Context, r *hostv1.LabelAgentRequest) (*hostv1.LabelAgentResponse, error) {
	return &hostv1.LabelAgentResponse{Agent: &hostv1.AgentInstance{AgentId: r.AgentId, Labels: r.Labels}}, nil
}

func (testHost) SendKeys(_ context.Context, r *hostv1.SendKeysRequest) (*hostv1.SendKeysResponse, error) {
	if r.AgentId != "term" || !slices.Equal(r.Keys, []string{"test", "Enter"}) {
		return nil, status.Error(codes.InvalidArgument, "wrong keystrokes")
	}
	return &hostv1.SendKeysResponse{}, nil
}

func (testHost) InterruptAgent(_ context.Context, r *hostv1.InterruptAgentRequest) (*hostv1.InterruptAgentResponse, error) {
	if r.AgentId != "term" {
		return nil, status.Error(codes.NotFound, "agent not found")
	}
	return &hostv1.InterruptAgentResponse{}, nil
}

func (testHost) ReadOutput(_ context.Context, r *hostv1.ReadOutputRequest) (*hostv1.ReadOutputResponse, error) {
	return &hostv1.ReadOutputResponse{Text: fmt.Sprintf("%s-%d", r.AgentId, r.Lines)}, nil
}

func (testHost) SubscribeEvents(r *hostv1.SubscribeEventsRequest, s hostv1.HostService_SubscribeEventsServer) error {
	event := &hostv1.HostEvent{AgentId: r.AgentId, Seq: r.AfterSeq + 1}
	if err := s.Send(&hostv1.SubscribeEventsResponse{Event: event}); err != nil {
		return err
	}
	<-s.Context().Done()
	return s.Context().Err()
}

func (testHost) AttachTerminal(s hostv1.HostService_AttachTerminalServer) error {
	init, err := s.Recv()
	if err != nil {
		return err
	}
	ready := &hostv1.TerminalAttachReady{Cols: init.GetInit().GetCols(), Agent: &hostv1.AgentInstance{AgentId: init.GetInit().GetAgentId()}}
	if err := s.Send(&hostv1.AttachTerminalResponse{Frame: &hostv1.AttachTerminalResponse_Ready{Ready: ready}}); err != nil {
		return err
	}
	data, err := s.Recv()
	if err != nil {
		return err
	}
	return s.Send(&hostv1.AttachTerminalResponse{Frame: &hostv1.AttachTerminalResponse_OutputData{OutputData: data.GetInputData()}})
}

func TestDirectDial(t *testing.T) {
	addr := serveHost(t)
	t.Setenv("WUWEI_HOSTD_ADDR", "127.0.0.1:1")
	ctx, cancel := context.WithCancel(t.Context())
	c, err := Dial(ctx, Options{Addr: addr, Binary: "missing"})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Raw() == nil || c.Addr() != addr || c.HookURL() != "http://localhost/hook" {
		t.Fatalf("addr=%q hook=%q", c.Addr(), c.HookURL())
	}
	if _, err := c.ListMachines(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call: %v", err)
	}
	ctx = t.Context()
	if info, err := c.GetHostInfo(ctx); err != nil || info.GetHostname() != "test" {
		t.Fatalf("info: %v %v", info, err)
	}
	if ms, err := c.ListMachines(ctx); err != nil || len(ms) != 1 || !ms[0].Local {
		t.Fatalf("machines: %v %v", ms, err)
	}
	if m, err := c.AddMachine(ctx, &hostv1.AddMachineRequest{Name: "remote", Target: "server"}); err != nil || m.GetTarget() != "server" {
		t.Fatalf("add: %v %v", m, err)
	}
	if m, err := c.ConnectMachine(ctx, "remote"); err != nil || m.GetName() != "remote" || m.State != "connected" {
		t.Fatalf("connect: %v %v", m, err)
	}
	if err := c.RemoveMachine(ctx, "remote"); err != nil {
		t.Fatal(err)
	}
	if a, err := c.GetAgent(ctx, "term"); err != nil || a.GetAgentId() != "term" {
		t.Fatalf("get: %v %v", a, err)
	}
	if a, err := c.LabelAgent(ctx, "term", map[string]string{"label": "test"}); err != nil || a.GetLabels()["label"] != "test" {
		t.Fatalf("label: %v %v", a, err)
	}
	if err := c.SendKeys(ctx, "term", []string{"test", "Enter"}); err != nil {
		t.Fatal(err)
	}
	if err := c.InterruptAgent(ctx, "term"); err != nil {
		t.Fatal(err)
	}
	if res, err := c.ReadOutput(ctx, &hostv1.ReadOutputRequest{AgentId: "term", Lines: 4}); err != nil || res.GetText() != "term-4" {
		t.Fatalf("output: %v %v", res, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetHostInfo(ctx); err == nil {
		t.Fatal("closed client still connected")
	}
	t.Setenv("WUWEI_HOSTD_ADDR", addr)
	again, err := Dial(ctx, Options{})
	if err != nil {
		t.Fatalf("external server was not reusable: %v", err)
	}
	again.Close()
}

func TestHostStreams(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, Options{Addr: serveHost(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	subCtx, stop := context.WithCancel(ctx)
	defer stop()
	sub, err := c.SubscribeEvents(subCtx, &hostv1.SubscribeEventsRequest{AgentId: "term", AfterSeq: 41})
	if err != nil {
		t.Fatal(err)
	}
	if msg, err := sub.Recv(); err != nil || msg.GetEvent().GetSeq() != 42 || msg.Event.AgentId != "term" {
		t.Fatalf("event: %v %v", msg, err)
	}
	stop()
	if _, err := sub.Recv(); status.Code(err) != codes.Canceled {
		t.Fatalf("expected canceled stream: %v", err)
	}
	term, err := c.AttachTerminal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	init := &hostv1.TerminalAttachInit{AgentId: "term", Cols: 80}
	if err := term.Send(&hostv1.AttachTerminalRequest{Frame: &hostv1.AttachTerminalRequest_Init{Init: init}}); err != nil {
		t.Fatal(err)
	}
	if r, err := term.Recv(); err != nil || r.GetReady().GetCols() != 80 || r.GetReady().GetAgent().GetAgentId() != "term" {
		t.Fatalf("ready: %v %v", r, err)
	}
	if err := term.Send(&hostv1.AttachTerminalRequest{Frame: &hostv1.AttachTerminalRequest_InputData{InputData: []byte("ls\n")}}); err != nil {
		t.Fatal(err)
	}
	if err := term.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if r, err := term.Recv(); err != nil || string(r.GetOutputData()) != "ls\n" {
		t.Fatalf("echo: %v %v", r, err)
	}
	if _, err := term.Recv(); err != io.EOF {
		t.Fatalf("end: %v", err)
	}
}

func TestNilClientAndCanceledDial(t *testing.T) {
	var c *Client
	if c.Close() != nil || c.Addr() != "" || c.HookURL() != "" || c.Raw() != nil {
		t.Fatal("unexpected nil client state")
	}
	if _, err := c.GetHostInfo(t.Context()); err == nil {
		t.Fatal("nil unary call succeeded")
	}
	if _, err := c.AttachTerminal(t.Context()); err == nil {
		t.Fatal("nil stream call succeeded")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Dial(ctx, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("dial: %v", err)
	}
}

func TestFindBinary(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("WUWEI_HOSTD_BIN", "")
	name := "wuwei-hostd"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, sub := range []string{"path", "bin", "override"} {
		if err := os.Mkdir(sub, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, sub, name)
		if err := os.WriteFile(path, []byte("stub"), 0700); err != nil {
			t.Fatal(err)
		}
		if sub == "override" {
			t.Setenv("WUWEI_HOSTD_BIN", path)
		}
		got, ok := FindBinary(filepath.Join(dir, "path"))
		abs, err := filepath.Abs(got)
		if !ok || err != nil || abs != path {
			t.Fatalf("expected %q, got %q (%v)", path, got, err)
		}
	}
}

// Re-exec the test binary to exercise real pipes, deadlines and process cleanup
// on both Windows and Unix without requiring wuwei-hostd on PATH.
func TestMain(m *testing.M) {
	if mode := os.Getenv("WUWEI_TEST_HOSTD_CHILD"); mode != "" && len(os.Args) > 1 && os.Args[1] == "daemon" {
		if !slices.Equal(os.Args[1:], []string{"daemon", "--listen", "127.0.0.1:0"}) {
			os.Exit(2)
		}
		switch mode {
		case "timeout":
		case "invalid":
			fmt.Println("not JSON")
		case "exit":
			fmt.Fprintln(os.Stderr, "test startup error")
			os.Exit(2)
		default:
			fmt.Printf(`{"addr":%q,"hook_url":"http://127.0.0.1:1234","pid":%d}`+"\n", mode, os.Getpid())
			fmt.Println(strings.Repeat("log", 65536))
		}
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestChildDaemon(t *testing.T) {
	t.Setenv("WUWEI_HOSTD_ADDR", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dial := func(mode string, timeout time.Duration) (*Client, error) {
		return Dial(t.Context(), Options{Binary: exe, Env: append(os.Environ(), "WUWEI_TEST_HOSTD_CHILD="+mode), DialTimeout: timeout})
	}
	c, err := dial(serveHost(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil || c.HookURL() != "http://127.0.0.1:1234" || c.child.cmd.ProcessState == nil {
		t.Fatalf("daemon not reaped or unexpected hook URL: %s %v", c.HookURL(), err)
	}
	if _, err := dial("invalid", 0); err == nil || !strings.Contains(err.Error(), "ready") {
		t.Fatalf("malformed readiness: %v", err)
	}
	if _, err := dial("exit", 0); err == nil || !strings.Contains(err.Error(), "test startup error") {
		t.Fatalf("early exit: %v", err)
	}
	if _, err := dial("timeout", 150*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("startup timeout: %v", err)
	}
}
