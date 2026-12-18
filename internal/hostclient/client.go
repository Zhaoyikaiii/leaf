// Package hostclient connects Wuwei to an external or privately started wuwei-hostd.
package hostclient

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	hostv1 "wuwei.local/app/internal/hostpb/wuwei/host/v1"
)

type Options struct {
	Addr        string
	Binary      string
	Env         []string // Child environment. A nil slice inherits the parent environment.
	DialTimeout time.Duration
}

type Client struct {
	addr, hookURL string
	conn          *grpc.ClientConn
	raw           hostv1.HostServiceClient
	child         *daemon
	closeOnce     sync.Once
	closeErr      error
}

// FindBinary searches the supplied PATH without changing the process environment.
func FindBinary(pathEnv string) (string, bool) {
	if bin := strings.TrimSpace(os.Getenv("WUWEI_HOSTD_BIN")); bin != "" {
		return lookPath(bin, pathEnv)
	}
	name := "wuwei-hostd"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		if path, err := exec.LookPath(filepath.Join(filepath.Dir(exe), name)); err == nil {
			return path, true
		}
	}
	if path, err := exec.LookPath(filepath.Join("bin", name)); err == nil {
		return path, true
	}
	return lookPath("wuwei-hostd", pathEnv)
}

func lookPath(name, pathEnv string) (string, bool) {
	if name != filepath.Base(name) || pathEnv == "" || pathEnv == os.Getenv("PATH") {
		path, err := exec.LookPath(name)
		return path, err == nil
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if filepath.IsAbs(dir) {
			if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				return path, true
			}
		}
	}
	return "", false
}

// Dial bounds both startup and the initial handshake. The caller's context
// controls only this operation, since later RPCs may belong to other requests.
func Dial(ctx context.Context, opts Options) (*Client, error) {
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, opts.DialTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &Client{addr: cmp.Or(strings.TrimSpace(opts.Addr), strings.TrimSpace(os.Getenv("WUWEI_HOSTD_ADDR")))}
	if c.addr == "" {
		if opts.Binary == "" {
			path := os.Getenv("PATH")
			for _, item := range opts.Env {
				key, value, ok := strings.Cut(item, "=")
				if ok && (key == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(key, "PATH")) {
					path = value
				}
			}
			var ok bool
			opts.Binary, ok = FindBinary(path)
			if !ok {
				return nil, errors.New("wuwei-hostd not found (set WUWEI_HOSTD_BIN or WUWEI_HOSTD_ADDR)")
			}
		}
		if err := c.start(ctx, opts); err != nil {
			c.Close()
			return nil, fmt.Errorf("start wuwei-hostd: %w", err)
		}
	}
	conn, err := grpc.NewClient(c.addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err == nil {
		c.conn, c.raw = conn, hostv1.NewHostServiceClient(conn)
		var info *hostv1.HostInfo
		info, err = c.GetHostInfo(ctx)
		c.hookURL = cmp.Or(c.hookURL, info.GetHookEndpoint())
	}
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("connect to wuwei-hostd at %s: %w", c.addr, cmp.Or(ctx.Err(), err))
	}
	return c, nil
}

type daemon struct {
	cmd    *exec.Cmd
	stdout io.ReadCloser
	done   chan struct{}
}

// Retain only a bounded diagnostic even if the daemon logs continuously.
type startupLog struct{ strings.Builder }

func (l *startupLog) Write(p []byte) (int, error) {
	l.Builder.Write(p[:min(len(p), 4096-l.Len())])
	return len(p), nil
}

func (c *Client) start(ctx context.Context, opts Options) error {
	cmd := exec.Command(opts.Binary, "daemon", "--listen", "127.0.0.1:0")
	cmd.Env = opts.Env
	cmd.WaitDelay = time.Second
	var stderr startupLog
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	d := &daemon{cmd: cmd, stdout: out, done: make(chan struct{})}
	c.child = d
	ready := make(chan string, 1)
	go func() {
		defer close(d.done)
		scanner := bufio.NewScanner(out)
		if scanner.Scan() {
			ready <- scanner.Text()
		}
		// Keep draining stdout after readiness so logs cannot stall the child.
		_, _ = io.Copy(io.Discard, out)
		_ = cmd.Wait()
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-d.done:
		return fmt.Errorf("daemon exited before ready (%s): %s", cmd.ProcessState, strings.TrimSpace(stderr.String()))
	case line := <-ready:
		var msg struct {
			Addr    string `json:"addr"`
			HookURL string `json:"hook_url"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil || msg.Addr == "" {
			return errors.New("invalid wuwei-hostd ready message")
		}
		c.addr, c.hookURL = msg.Addr, msg.HookURL
		return nil
	}
}

func (d *daemon) stop() error {
	select {
	case <-d.done:
		return nil
	default:
	}
	if err := d.cmd.Process.Signal(os.Interrupt); err == nil {
		select {
		case <-d.done:
			return nil
		case <-time.After(time.Second):
		}
	}
	// Windows doesn't support os.Interrupt. Also handle children ignoring it
	// and descendants that inherited the stdout pipe.
	err := d.cmd.Process.Kill()
	_ = d.stdout.Close()
	<-d.done
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// Closed reports permanent shutdown. External daemons can reconnect at the
// same address, but a replacement child must announce a new ephemeral port.
func (c *Client) Closed() bool {
	if c == nil || c.conn == nil || c.conn.GetState() == connectivity.Shutdown {
		return true
	}
	if c.child != nil {
		select {
		case <-c.child.done:
			return true
		default:
		}
	}
	return false
}

func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		if c.conn != nil {
			c.closeErr = c.conn.Close()
		}
		if c.child != nil {
			c.closeErr = errors.Join(c.closeErr, c.child.stop())
		}
	})
	return c.closeErr
}

func (c *Client) Addr() string {
	if c == nil {
		return ""
	}
	return c.addr
}

func (c *Client) HookURL() string {
	if c == nil {
		return ""
	}
	return c.hookURL
}

func (c *Client) Raw() hostv1.HostServiceClient {
	if c == nil {
		return nil
	}
	return c.raw
}

var errNoClient = errors.New("wuwei-hostd client is unavailable")

func call[Req, Res any](c *Client, ctx context.Context, req *Req, rpc func(hostv1.HostServiceClient, context.Context, *Req, ...grpc.CallOption) (Res, error)) (Res, error) {
	var zero Res
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if c.Raw() == nil {
		return zero, errNoClient
	}
	if req == nil {
		req = new(Req)
	}
	return rpc(c.raw, ctx, req)
}

func (c *Client) GetHostInfo(ctx context.Context) (*hostv1.HostInfo, error) {
	res, err := call(c, ctx, &hostv1.GetHostInfoRequest{}, hostv1.HostServiceClient.GetHostInfo)
	return res.GetHost(), err
}

func (c *Client) ListMachines(ctx context.Context) ([]*hostv1.MachineInfo, error) {
	res, err := call(c, ctx, &hostv1.ListMachinesRequest{}, hostv1.HostServiceClient.ListMachines)
	return res.GetMachines(), err
}

func (c *Client) AddMachine(ctx context.Context, req *hostv1.AddMachineRequest) (*hostv1.MachineInfo, error) {
	res, err := call(c, ctx, req, hostv1.HostServiceClient.AddMachine)
	return res.GetMachine(), err
}

func (c *Client) ConnectMachine(ctx context.Context, name string) (*hostv1.MachineInfo, error) {
	res, err := call(c, ctx, &hostv1.ConnectMachineRequest{Name: name}, hostv1.HostServiceClient.ConnectMachine)
	return res.GetMachine(), err
}

func (c *Client) RemoveMachine(ctx context.Context, name string) error {
	_, err := call(c, ctx, &hostv1.RemoveMachineRequest{Name: name}, hostv1.HostServiceClient.RemoveMachine)
	return err
}

func (c *Client) ListAgents(ctx context.Context, req *hostv1.ListAgentsRequest) (*hostv1.ListAgentsResponse, error) {
	return call(c, ctx, req, hostv1.HostServiceClient.ListAgents)
}

func (c *Client) GetAgent(ctx context.Context, id string) (*hostv1.AgentInstance, error) {
	res, err := call(c, ctx, &hostv1.GetAgentRequest{AgentId: id}, hostv1.HostServiceClient.GetAgent)
	return res.GetAgent(), err
}

func (c *Client) SpawnAgent(ctx context.Context, req *hostv1.SpawnAgentRequest) (*hostv1.AgentInstance, error) {
	res, err := call(c, ctx, req, hostv1.HostServiceClient.SpawnAgent)
	return res.GetAgent(), err
}

func (c *Client) KillAgent(ctx context.Context, id string) error {
	_, err := call(c, ctx, &hostv1.KillAgentRequest{AgentId: id}, hostv1.HostServiceClient.KillAgent)
	return err
}

func (c *Client) LabelAgent(ctx context.Context, id string, labels map[string]string) (*hostv1.AgentInstance, error) {
	res, err := call(c, ctx, &hostv1.LabelAgentRequest{AgentId: id, Labels: labels}, hostv1.HostServiceClient.LabelAgent)
	return res.GetAgent(), err
}

func (c *Client) SendPrompt(ctx context.Context, req *hostv1.SendPromptRequest) (*hostv1.SendPromptResponse, error) {
	return call(c, ctx, req, hostv1.HostServiceClient.SendPrompt)
}

func (c *Client) SendKeys(ctx context.Context, id string, keys []string) error {
	_, err := call(c, ctx, &hostv1.SendKeysRequest{AgentId: id, Keys: keys}, hostv1.HostServiceClient.SendKeys)
	return err
}

func (c *Client) InterruptAgent(ctx context.Context, id string) error {
	_, err := call(c, ctx, &hostv1.InterruptAgentRequest{AgentId: id}, hostv1.HostServiceClient.InterruptAgent)
	return err
}

func (c *Client) ReadOutput(ctx context.Context, req *hostv1.ReadOutputRequest) (*hostv1.ReadOutputResponse, error) {
	return call(c, ctx, req, hostv1.HostServiceClient.ReadOutput)
}

func (c *Client) RespondPermission(ctx context.Context, req *hostv1.RespondPermissionRequest) error {
	_, err := call(c, ctx, req, hostv1.HostServiceClient.RespondPermission)
	return err
}

func (c *Client) AttachTerminal(ctx context.Context) (hostv1.HostService_AttachTerminalClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.Raw() == nil {
		return nil, errNoClient
	}
	return c.raw.AttachTerminal(ctx)
}

func (c *Client) SubscribeEvents(ctx context.Context, req *hostv1.SubscribeEventsRequest) (hostv1.HostService_SubscribeEventsClient, error) {
	return call(c, ctx, req, hostv1.HostServiceClient.SubscribeEvents)
}

func (c *Client) ListRecentEvents(ctx context.Context, req *hostv1.ListRecentEventsRequest) (*hostv1.ListRecentEventsResponse, error) {
	return call(c, ctx, req, hostv1.HostServiceClient.ListRecentEvents)
}

func (c *Client) ReportHookEvent(ctx context.Context, req *hostv1.ReportHookEventRequest) error {
	_, err := call(c, ctx, req, hostv1.HostServiceClient.ReportHookEvent)
	return err
}

func (c *Client) DiscoverCapabilities(ctx context.Context, req *hostv1.DiscoverCapabilitiesRequest) (*hostv1.DiscoverCapabilitiesResponse, error) {
	return call(c, ctx, req, hostv1.HostServiceClient.DiscoverCapabilities)
}

func (c *Client) PreviewLaunchPlan(ctx context.Context, req *hostv1.PreviewLaunchPlanRequest) (*hostv1.LaunchPlan, error) {
	res, err := call(c, ctx, req, hostv1.HostServiceClient.PreviewLaunchPlan)
	return res.GetPlan(), err
}
