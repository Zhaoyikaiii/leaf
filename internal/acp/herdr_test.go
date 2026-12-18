package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	hostv1 "wuwei.local/app/internal/hostpb/wuwei/host/v1"
)

func TestFindHerdrPrefersHostd(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	stub := func(name string) string {
		t.Helper()
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	override, hostd, hc := stub("custom-herdr"), stub("wuwei-hostd"), stub("hc")
	for _, tc := range []struct{ name, herdr, hostd, disable, want string }{
		{"override", override, hostd, "", override},
		{"embedded", "", hostd, "", hostd},
		{"disabled", "", hostd, "1", hc},
		{"missing", "", filepath.Join(dir, "missing"), "", hc},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WUWEI_HERDR_BIN", tc.herdr)
			t.Setenv("WUWEI_HOSTD_BIN", tc.hostd)
			t.Setenv("WUWEI_HOSTD_DISABLE", tc.disable)
			if got, ok := findHerdr(dir); !ok || got != tc.want {
				t.Fatalf("findHerdr = (%q, %v), want (%q, true)", got, ok, tc.want)
			}
		})
	}
}

func TestWorkspaceSpawnCleanupChecksBinding(t *testing.T) {
	_, stateDir := setupHerdrTestEnv(t, t.TempDir())
	m := NewManager(Options{})
	defer m.CloseAll()
	c, err := m.herdrClient(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	started := herdrTermSnap{Address: "t9"}
	if _, err := c.labelTerminal(t.Context(), started.Address, map[string]string{"wuwei_binding": "new"}); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWorkspaceSpawn(c, started, "old"); err == nil {
		t.Fatal("accepted a reused address")
	}
	if err := cleanupWorkspaceSpawn(c, started, ""); err == nil {
		t.Fatal("accepted an empty binding")
	}
	if err := cleanupWorkspaceSpawn(c, started, "new"); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(stateDir, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(log), "rpc terminal.kill"); n != 1 {
		t.Fatalf("expected exactly one cleanup, got %d", n)
	}
}

func TestHerdrMCPHint(t *testing.T) {
	s := cardSession{mcpCmd: "/Applications/Wuwei App/Wuwei", vaultRoot: `/My "Notes"`, modelDir: "/local model"}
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
		dir, err := os.MkdirTemp("", "wuwei-herdrpeer-*")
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
	t.Setenv("WUWEI_HERDR_BIN", hcPath)
	t.Setenv("WUWEI_HERDR_APP_BIN", hcPath)
	t.Setenv("WUWEI_TEST_HERDR_STATE", stateDir)
	t.Setenv("WUWEI_TEST_HERDR_VAULT", vault)
	return hcPath, stateDir
}

// Reply to framed requests in-process for states the echo peer can't simulate.
type herdrTestResponder func(method string, params json.RawMessage) (any, error)

// A delayed reply leaves the frame writer free for subsequent RPCs.
type heldHerdrReply chan struct{}

type herdrTestInput struct {
	client  *herdrRPC
	respond herdrTestResponder
}

func (in herdrTestInput) Close() error { return nil }

func (in herdrTestInput) Write(data []byte) (int, error) {
	if data[0] == 0 { // Channel zero frame header, followed by the JSON payload.
		return len(data), nil
	}
	var req rpcMessage
	if err := json.Unmarshal(data, &req); err != nil {
		return 0, err
	}
	result, err := in.respond(req.Method, req.Params)
	wait, delayed := result.(heldHerdrReply)
	if delayed {
		result = nil
	}
	resp := map[string]any{"id": req.ID, "result": result}
	if err != nil {
		resp["error"] = map[string]any{"code": -32000, "message": err.Error()}
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return 0, err
	}
	if delayed {
		go func() {
			<-wait
			in.client.handleRPC(raw)
		}()
	} else {
		in.client.handleRPC(raw)
	}
	return len(data), nil
}

func installHerdrTestResponder(m *Manager, bin string, respond herdrTestResponder) {
	c := &herdrRPC{cmd: &exec.Cmd{}, pending: make(map[int64]chan herdrRPCResponse), done: make(chan struct{})}
	c.stdin = herdrTestInput{c, respond}
	m.herdrBin, m.herdrConn = bin, c
}

func TestSpawnHerdrPromptArgv(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	m := NewManager(Options{})
	defer m.CloseAll()
	var run struct{ Argv []string }
	installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
		if method != "terminal.run" {
			t.Fatalf("unexpected %s", method)
		}
		return herdrTermSnap{Address: "t9"}, json.Unmarshal(params, &run)
	})
	for _, tc := range []struct {
		args []string
		sep  bool
	}{
		{nil, true}, {[]string{"--model", "one"}, true},
		{[]string{"--", "arg"}, false}, {[]string{"-i"}, false}, {[]string{"-p"}, false},
		{[]string{"--prompt"}, false}, {[]string{"--print"}, false}, {[]string{"--prompt-interactive"}, false},
	} {
		req := SpawnHerdrRequest{Name: "wf-test", Command: "agent", Args: tc.args, Prompt: " --yolo "}
		if _, err := m.SpawnHerdr(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		want := append([]string{"agent"}, tc.args...)
		if tc.sep {
			want = append(want, "--")
		}
		if want = append(want, "--yolo"); !slices.Equal(run.Argv, want) {
			t.Fatalf("argv = %q, want %q", run.Argv, want)
		}
	}
}

func TestSpawnHerdrCancelledAfterSend(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	for _, mode := range []string{
		"local", "remote", "timeout", "retire", "reused-name", "finished", "lookup-error", "kill-not-found", "interactive",
	} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := NewManager(Options{})
				defer m.CloseAll()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				req := SpawnHerdrRequest{Name: "wf-test", Command: "agent"}
				prefix := ""
				if mode == "remote" {
					req.Machine, prefix = "remote", "remote/"
				} else if mode == "interactive" {
					req.Name = "panel"
				}
				reply := make(heldHerdrReply)
				defer close(reply)
				var run struct{ Labels map[string]string }
				var calls []string
				installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
					var in struct{ Terminal string }
					if err := json.Unmarshal(params, &in); err != nil {
						return nil, err
					}
					calls = append(calls, method+" "+in.Terminal)
					switch method {
					case "terminal.run":
						return reply, json.Unmarshal(params, &run)
					case "terminal.get":
						if len(calls) == 2 {
							return nil, errors.New("terminal not found")
						}
						snap := herdrTermSnap{Address: prefix + "t9", Name: req.Name, State: "live", Labels: run.Labels}
						switch mode {
						case "reused-name":
							snap.Labels = map[string]string{"wuwei_dispatch": "other"}
						case "finished":
							snap.State = "finished"
						case "lookup-error":
							return nil, errors.New("lookup failed")
						}
						return snap, nil
					case "terminal.kill":
						if mode == "kill-not-found" {
							return nil, errors.New("terminal not found")
						}
						return nil, nil
					}
					return nil, errors.New("unexpected " + method)
				})
				conn := m.herdrConn
				done := make(chan error, 1)
				go func() {
					_, err := m.SpawnHerdr(ctx, req)
					done <- err
				}()
				synctest.Wait()
				wantErr := context.Canceled
				switch mode {
				case "timeout":
					wantErr = context.DeadlineExceeded
				case "retire":
					m.Retire()
				default:
					cancel()
				}
				err := <-done
				if !errors.Is(err, wantErr) {
					t.Fatalf("dispatch error = %v, want %v", err, wantErr)
				}
				wantUncertain := mode != "interactive"
				if errors.Is(err, ErrWorkflowDispatchUncertain) != wantUncertain {
					t.Fatalf("want uncertain=%t, got %v", wantUncertain, err)
				}
				want := []string{"terminal.run "}
				if mode != "interactive" {
					lookup := "terminal.get " + prefix + req.Name
					want = append(want, lookup, lookup)
					if mode != "reused-name" && mode != "finished" && mode != "lookup-error" {
						want = append(want, "terminal.kill "+prefix+"t9")
					}
				}
				if !slices.Equal(calls, want) {
					t.Fatalf("calls = %q, want %q", calls, want)
				}
				if mode == "retire" {
					select {
					case <-conn.Done():
					default:
						t.Fatal("retired connection still open after dispatch cleanup")
					}
				}
			})
		})
	}
}

func TestSpawnHerdrRejected(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	m := NewManager(Options{})
	defer m.CloseAll()
	installHerdrTestResponder(m, bin, func(method string, _ json.RawMessage) (any, error) {
		if method != "terminal.run" {
			t.Fatalf("unexpected cleanup after rejection: %s", method)
		}
		return nil, errors.New("run rejected")
	})
	check := func(ctx context.Context) {
		t.Helper()
		_, err := m.SpawnHerdr(ctx, SpawnHerdrRequest{Name: "wf-test", Command: "agent"})
		if err == nil || !strings.Contains(err.Error(), "run rejected") || errors.Is(err, ErrWorkflowDispatchUncertain) {
			t.Fatalf("rejected dispatch: %v", err)
		}
	}
	check(t.Context())

	// A rejection already received must survive cancellation and a pipe
	// error reported alongside the final bytes of the request.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input := m.herdrConn.stdin
	m.herdrConn.stdin = herdrTestWriteFunc(func(p []byte) (int, error) {
		n, err := input.Write(p)
		if p[0] != 0 {
			cancel()
			return n, io.ErrClosedPipe
		}
		return n, err
	})
	check(ctx)
}

func TestSpawnHerdrDispatchNotFound(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	for _, mode := range []string{"cancel", "timeout", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := NewManager(Options{})
				defer m.CloseAll()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				reply := make(heldHerdrReply)
				defer close(reply)
				runs, lookups := 0, 0
				respond := func(method string, _ json.RawMessage) (any, error) {
					switch method {
					case "terminal.run":
						runs++
						return reply, nil
					case "terminal.get":
						lookups++
						return nil, errors.New("terminal not found")
					}
					t.Errorf("unexpected %s", method)
					return nil, nil
				}
				installHerdrTestResponder(m, bin, respond)
				done := make(chan error, 1)
				go func() {
					_, err := m.SpawnHerdr(ctx, SpawnHerdrRequest{Name: "wf-test", Command: "agent"})
					done <- err
				}()
				synctest.Wait() // The complete frame has been written, but Herdr has not replied.
				wantErr := context.DeadlineExceeded
				switch mode {
				case "cancel":
					wantErr = context.Canceled
					cancel()
				case "disconnect":
					wantErr = io.EOF
					original := m.herdrConn
					installHerdrTestResponder(m, bin, respond) // Connection for cleanup.
					original.shutdown(wantErr)
				}
				err := <-done
				if runs != 1 || lookups < 2 || !errors.Is(err, wantErr) || !errors.Is(err, ErrWorkflowDispatchUncertain) {
					t.Fatalf("missing terminal: runs=%d lookups=%d err=%v", runs, lookups, err)
				}
			})
		})
	}
}

func TestCleanupHerdrDispatchRequiresMatchingLabel(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	for _, tc := range []struct {
		name, dispatch string
		labels         map[string]string
	}{
		{"nil", "expected", nil},
		{"missing", "expected", map[string]string{"wuwei_group": "g1"}},
		{"mismatched", "expected", map[string]string{"wuwei_dispatch": "other"}},
		{"empty", "", map[string]string{"wuwei_dispatch": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManager(Options{})
			defer m.CloseAll()
			installHerdrTestResponder(m, bin, func(method string, _ json.RawMessage) (any, error) {
				if method != "terminal.get" {
					t.Fatalf("unverified terminal received %s", method)
				}
				return herdrTermSnap{Address: "t9", Name: "wf-test", State: "live", Labels: tc.labels}, nil
			})
			err := m.cleanupHerdrDispatch(m.herdrConn, "", "wf-test", tc.dispatch)
			if err == nil || !strings.Contains(err.Error(), "identity mismatch") {
				t.Fatalf("cleanup error = %v", err)
			}
		})
	}
}

func TestSpawnHerdrCancelledBeforeWrite(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		m := NewManager(Options{})
		defer m.CloseAll()
		installHerdrTestResponder(m, bin, func(method string, _ json.RawMessage) (any, error) {
			t.Errorf("unexpected call for unsent dispatch: %s", method)
			return nil, nil
		})
		c := m.herdrConn
		c.writing = make(chan struct{}, 1)
		c.writing <- struct{}{}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := m.SpawnHerdr(ctx, SpawnHerdrRequest{Name: "wf-test", Command: "agent"})
			done <- err
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		<-c.writing
		if err := <-done; !errors.Is(err, context.Canceled) || errors.Is(err, ErrWorkflowDispatchUncertain) || c.closed {
			t.Fatalf("queued dispatch: err=%v closed=%t", err, c.closed)
		}
	})
}

type herdrTestWriteFunc func([]byte) (int, error)

func (write herdrTestWriteFunc) Write(p []byte) (int, error) { return write(p) }
func (herdrTestWriteFunc) Close() error                      { return nil }

func TestHerdrRPCDeliveryOnWriteError(t *testing.T) {
	for _, tc := range []struct {
		name     string
		missing  int
		writeErr error
		wantErr  error
	}{
		{"partial", 1, io.ErrClosedPipe, io.ErrClosedPipe},
		{"short", 1, nil, io.ErrShortWrite},
		{"complete", 0, io.ErrClosedPipe, io.ErrClosedPipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &herdrRPC{pending: make(map[int64]chan herdrRPCResponse), done: make(chan struct{})}
			c.stdin = herdrTestWriteFunc(func(p []byte) (int, error) {
				if p[0] == 0 { // Frame header.
					return len(p), nil
				}
				return len(p) - tc.missing, tc.writeErr
			})
			sent, err := c.callWithDelivery(t.Context(), "terminal.run", nil, nil)
			if sent != (tc.missing == 0) || !errors.Is(err, tc.wantErr) || !c.closed || len(c.pending) != 0 {
				t.Fatalf("sent=%t err=%v closed=%t pending=%d", sent, err, c.closed, len(c.pending))
			}
		})
	}
}

func TestHerdrRPCCloseDuringStreamSend(t *testing.T) {
	for _, kind := range []byte{herdrFrameData, herdrFrameClose} {
		synctest.Test(t, func(t *testing.T) {
			c := &herdrRPC{
				cmd: &exec.Cmd{}, stderr: &boundedTail{}, done: make(chan struct{}),
				channels: make(map[uint32]*herdrStream),
			}
			st, err := c.registerChannel(1, herdrTermSnap{})
			if err != nil {
				t.Fatal(err)
			}
			// Fill the stream, then block the real read loop on one more send.
			frame := []byte{1, 0, 0, 0, herdrFrameData, 0, 0, 0, 0}
			frames := bytes.Repeat(frame, cap(st.events))
			frame[4] = kind
			go c.readLoop(bufio.NewReader(bytes.NewReader(append(frames, frame...))))
			synctest.Wait()
			if len(st.events) != cap(st.events) {
				t.Fatal("reader did not fill the stream")
			}
			c.Close()
			c.Close()
			synctest.Wait()
			for range cap(st.events) {
				<-st.events
			}
			select {
			case _, ok := <-st.events:
				if ok {
					t.Fatal("sent another frame after shutdown")
				}
			default:
				t.Fatal("stream was not closed by the reader")
			}
		})
	}
}

func TestHerdrRPCCancelBlockedWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer reader.Close()
		c := &herdrRPC{stdin: writer, pending: make(map[int64]chan herdrRPCResponse), done: make(chan struct{})}
		defer c.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		result := make(chan error, 1)
		go func() { result <- c.call(ctx, "machine.exec", nil, nil) }()
		// Consume only the header. The payload write cannot finish on its own.
		if _, err := io.ReadFull(reader, make([]byte, 9)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		// Cancelling a queued send must leave the active writer alone.
		queued, cancelQueued := context.WithCancel(t.Context())
		next := make(chan error, 1)
		go func() { next <- c.call(queued, "terminal.send", nil, nil) }()
		synctest.Wait()
		cancelQueued()
		synctest.Wait()
		select {
		case err := <-next:
			if !errors.Is(err, context.Canceled) || c.closed || len(c.pending) != 1 {
				t.Fatalf("queued cancellation: %v, closed=%t pending=%d", err, c.closed, len(c.pending))
			}
		default:
			t.Fatal("queued send ignored cancellation")
		}
		cancel()
		synctest.Wait()
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) || !c.closed || len(c.pending) != 0 {
				t.Fatalf("cancelled write: %v, closed=%t pending=%d", err, c.closed, len(c.pending))
			}
		default:
			t.Fatal("cancelled RPC remains blocked in Write")
		}
	})
}

func TestHerdrStreamWriteTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		write   func(*herdrStream)
	}{
		{"data", 5 * time.Second, func(s *herdrStream) {
			if err := s.WriteData([]byte("input")); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("stalled stream write returned %v", err)
			}
		}},
		{"resize", 5 * time.Second, func(s *herdrStream) { _ = s.Resize(80, 24) }},
		{"focus", 5 * time.Second, func(s *herdrStream) { _ = s.Focus(true) }},
		{"credit", 2 * time.Second, func(s *herdrStream) { s.AckCredit(32) }},
		{"close", 2 * time.Second, (*herdrStream).Close},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reader, writer := io.Pipe()
				defer reader.Close()
				c := &herdrRPC{stdin: writer, pending: make(map[int64]chan herdrRPCResponse), done: make(chan struct{})}
				defer c.Close()
				stream := &herdrStream{client: c, channel: 1, closed: make(chan struct{})}
				done := make(chan struct{})
				go func() {
					tc.write(stream)
					close(done)
				}()
				if _, err := io.ReadFull(reader, make([]byte, 9)); err != nil {
					t.Fatal(err)
				}
				// Leave the payload blocked and queue an unrelated RPC behind it.
				next := make(chan error, 1)
				go func() { next <- c.call(t.Context(), "terminal.get", nil, nil) }()
				synctest.Wait()
				time.Sleep(tc.timeout - time.Millisecond)
				select {
				case <-c.Done():
					t.Fatal("connection closed before the stream write deadline")
				default:
				}
				time.Sleep(time.Millisecond)
				synctest.Wait()
				select {
				case <-done:
				default:
					t.Fatal("stream write still blocked after deadline")
				}
				select {
				case err := <-next:
					if err == nil || !c.closed || len(c.pending) != 0 {
						t.Fatalf("queued RPC: %v, closed=%t, pending=%d", err, c.closed, len(c.pending))
					}
				default:
					t.Fatal("queued RPC still blocked after deadline")
				}
			})
		})
	}
}

func TestHerdrClientRetire(t *testing.T) {
	setupHerdrTestEnv(t, t.TempDir())
	dials := 0
	m := NewManager(Options{Config: func() Config {
		dials++
		return Config{}
	}})
	defer m.CloseAll()
	for range 2 {
		if _, err := m.herdrClient(t.Context()); err != nil {
			t.Fatal(err)
		}
		m.CloseAll()
	}
	m.Retire()
	m.CloseAll()
	if c, err := m.herdrClient(t.Context()); !errors.Is(err, errHerdrRetired) || c != nil || dials != 2 {
		t.Fatalf("retired client = %p, err = %v, dials = %d", c, err, dials)
	}
}

func TestHerdrClientCloseAllDuringDial(t *testing.T) {
	setupHerdrTestEnv(t, t.TempDir())
	t.Run("close", func(t *testing.T) { testHerdrClientDuringDial(t, (*Manager).CloseAll, context.Canceled) })
	t.Run("retire", func(t *testing.T) { testHerdrClientDuringDial(t, (*Manager).Retire, errHerdrRetired) })
}

func testHerdrClientDuringDial(t *testing.T, shutdown func(*Manager), want error) {
	dialing, proceed := make(chan struct{}), make(chan struct{})
	m := NewManager(Options{
		Config: func() Config {
			// Configuration is read outside herdrMu during the dial.
			close(dialing)
			<-proceed
			return Config{}
		},
		OnHerdrChange: func() { t.Error("started watcher after CloseAll") },
	})
	defer m.CloseAll()
	result := make(chan error, 1)
	go func() {
		_, err := m.herdrClient(t.Context())
		result <- err
	}()
	select {
	case <-dialing:
	case err := <-result:
		t.Fatalf("dial returned before reading config: %v", err)
	}
	shutdown(m)
	close(proceed)
	if err := <-result; !errors.Is(err, want) {
		t.Fatalf("retired dial returned %v", err)
	}
	m.herdrMu.Lock()
	defer m.herdrMu.Unlock()
	if m.herdrConn != nil || m.herdrWatchCancel != nil {
		t.Fatal("retired dial installed a connection or watcher")
	}
}

func TestWorkflowPauseLostTerminal(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	for _, mode := range []string{"get-error", "release-error", "resume-exited", "shutdown-exited"} {
		t.Run(mode, func(t *testing.T) {
			m := NewManager(Options{})
			defer m.CloseAll()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			term := HerdrTerminal{Address: "workspace/wf-test", Machine: "workspace", Name: "wf-test"}
			control := NewHerdrTraceControl(term)
			stops, resumes, lookups := 0, 0, 0
			installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
				switch method {
				case "terminal.read":
					return map[string]string{"text": "last output"}, nil
				case "terminal.get":
					state := "live"
					if stops > 0 {
						lookups++
						if mode == "get-error" {
							return nil, errors.New("terminal deleted")
						}
						if mode == "release-error" && lookups == 2 {
							return nil, errors.New("release lookup failed")
						}
						state = "finished"
					}
					return map[string]any{"address": term.Address, "name": term.Name, "pid": 1234, "state": state}, nil
				case "machine.exec":
					if strings.Contains(string(params), "-STOP") {
						stops++
					} else {
						resumes++
					}
					return map[string]int{"code": 0}, nil
				}
				return nil, errors.New("unexpected method " + method)
			})
			var updates []HerdrTraceUpdate
			go m.TrackHerdrTrace(ctx, control, func(u HerdrTraceUpdate) { updates = append(updates, u) })
			if err := control.SetPaused(ctx, true); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "resume-exited":
				if err := control.SetPaused(ctx, false); !errors.Is(err, errWorkflowAgentExited) {
					t.Fatalf("resume after exit: %v", err)
				}
			case "shutdown-exited":
				cancel()
			}
			select {
			case <-control.done:
			case <-time.After(3 * time.Second):
				t.Fatal("trace hung after losing the paused terminal")
			}
			wantLookups := 1
			if mode == "get-error" || mode == "release-error" {
				wantLookups++ // Release rechecks identity after the poll.
			}
			if mode == "release-error" {
				wantLookups++ // A transient failure is retried before giving up.
			}
			if stops != 1 || resumes != 0 || lookups != wantLookups {
				t.Fatalf("stops=%d resumes=%d lookups=%d", stops, resumes, lookups)
			}
			want := HerdrTraceUpdate{Status: "stopped", Output: "last output", Done: true}
			if len(updates) != 3 || updates[1].Status != "paused" || updates[2] != want {
				t.Fatalf("unexpected updates: %+v", updates)
			}
		})
	}
}

func TestHerdrTracePausedTransientLookup(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		m := NewManager(Options{})
		defer m.CloseAll()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		term := HerdrTerminal{Address: "remote/wf-test", Machine: "remote", Name: "wf-test", PID: 1234}
		control := NewHerdrTraceControl(term)
		stops, resumes, polls := 0, 0, 0
		installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
			switch method {
			case "terminal.get":
				if stops > 0 {
					polls++
					if polls == 1 {
						return nil, errors.New("transport temporarily unavailable")
					}
				}
				return herdrTermSnap{Address: term.Address, Name: term.Name, PID: term.PID, State: "live"}, nil
			case "machine.exec":
				if strings.Contains(string(params), "-STOP") {
					stops++
				} else {
					resumes++
				}
				return map[string]int{"code": 0}, nil
			}
			return nil, nil
		})
		var statuses []string
		go m.TrackHerdrTrace(ctx, control, func(u HerdrTraceUpdate) { statuses = append(statuses, u.Status) })
		if err := control.SetPaused(ctx, true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2500 * time.Millisecond)
		synctest.Wait()
		if polls != 2 || resumes != 0 || !slices.Equal(statuses, []string{"paused"}) {
			t.Fatalf("lost pause after a transient lookup: polls=%d resumes=%d states=%v", polls, resumes, statuses)
		}
		if err := control.SetPaused(ctx, false); err != nil {
			t.Fatal(err)
		}
		cancel()
		<-control.done
		if stops != 1 || resumes != 1 || !slices.Equal(statuses, []string{"paused", "running", "stopped"}) {
			t.Fatalf("stops=%d resumes=%d states=%v", stops, resumes, statuses)
		}
	})
}

func TestWorkflowPauseIdentityAndLostStopReply(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	m := NewManager(Options{})
	defer m.CloseAll()
	snap := herdrTermSnap{Address: "remote/wf-test", Name: "wf-test", PID: 1234, State: "live"}
	control := NewHerdrTraceControl(toHerdrTerminal(snap, ""))
	if control.terminal.PID != snap.PID || control.dispatchedAt.IsZero() {
		t.Fatal("missing dispatch identity")
	}
	var signals []string
	failRecovery := false
	installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
		if method == "terminal.get" {
			return snap, nil
		}
		if method == "terminal.read" {
			return nil, nil
		}
		var req struct{ Argv []string }
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		signals = append(signals, req.Argv[1])
		if req.Argv[1] == "-STOP" {
			return nil, errors.New("lost stop reply")
		}
		if failRecovery {
			return nil, errors.New("recovery unavailable")
		}
		return map[string]int{"code": 0}, nil
	})
	snap.PID++
	if _, err := m.pauseWorkflowAgent(t.Context(), control); !errors.Is(err, errWorkflowTerminalChanged) || len(signals) != 0 {
		t.Fatalf("PID change: %v, signals=%v", err, signals)
	}
	snap.PID--
	if agent, err := m.pauseWorkflowAgent(t.Context(), control); agent != nil || err == nil || err.Error() != "lost stop reply" ||
		!slices.Equal(signals, []string{"-STOP", "-CONT"}) {
		t.Fatalf("failed STOP: %v, signals=%v", err, signals)
	}
	signals, failRecovery = nil, true
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var statuses []string
	go m.TrackHerdrTrace(ctx, control, func(u HerdrTraceUpdate) { statuses = append(statuses, u.Status) })
	if err := control.SetPaused(ctx, true); err == nil || !strings.Contains(err.Error(), "recovery unavailable") {
		t.Fatalf("expected failed pause and rollback: %v", err)
	}
	if err := control.SetPaused(ctx, true); err == nil {
		t.Fatal("another pause replaced pending recovery")
	}
	if err := control.SetPaused(ctx, false); err == nil || !strings.Contains(err.Error(), "recovery unavailable") {
		t.Fatalf("expected failed resume during outage: %v", err)
	}
	failRecovery = false
	if err := control.SetPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(signals, []string{"-STOP", "-CONT", "-CONT", "-CONT", "-CONT", "-CONT"}) {
		t.Fatalf("resume did not retry CONT after the outage: %v", signals)
	}
	cancel()
	<-control.done
	if len(signals) != 6 || !slices.Equal(statuses, []string{"stopped"}) {
		t.Fatalf("uncertain stop after failed rollback: signals=%v states=%v", signals, statuses)
	}
}

func TestHerdrTraceUncertainPause(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	for _, mode := range []string{"screen", "turn", "idle", "blocked", "finished", "cancel", "retire", "lookup-error", "permanent"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := NewManager(Options{})
				defer m.CloseAll()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				snap := herdrTermSnap{Address: "remote/wf-test", Name: "wf-test", PID: 1234, State: "live", Turn: 2, Status: json.RawMessage(`"working"`)}
				control := NewHerdrTraceControl(toHerdrTerminal(snap, ""))
				lostReply := make(heldHerdrReply)
				defer close(lostReply)
				resumes, polls := 0, 0
				installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
					switch method {
					case "machine.exec":
						if strings.Contains(string(params), "-STOP") {
							if mode == "cancel" {
								return lostReply, nil // Let the STOP RPC itself time out.
							}
							return nil, errors.New("lost stop reply")
						}
						resumes++
						if resumes < 6 || mode == "permanent" {
							return nil, errors.New("recovery unavailable")
						}
						return map[string]int{"code": 0}, nil
					case "terminal.get":
						if resumes == 3 {
							polls++
							switch mode {
							case "turn":
								snap.Turn++
							case "idle", "blocked":
								// A later turn is only evidence of progress while working.
								if polls == 2 {
									snap.Turn++
									snap.Status = json.RawMessage(`"` + mode + `"`)
								}
							case "finished":
								snap.State = "finished"
							case "lookup-error":
								if polls <= traceMaxGetFailures {
									return nil, errors.New("lookup failed")
								}
							}
						}
						return snap, nil
					case "terminal.read":
						text := "before STOP"
						if resumes > 0 {
							text = "at STOP"
						}
						if polls >= 2 && mode == "screen" {
							text = "after STOP"
						}
						return map[string]string{"text": text}, nil
					}
					return nil, errors.New("unexpected " + method)
				})
				conn := m.herdrConn
				var updates []HerdrTraceUpdate
				go m.TrackHerdrTrace(ctx, control, func(u HerdrTraceUpdate) { updates = append(updates, u) })
				if err := control.SetPaused(ctx, true); err == nil || !strings.Contains(err.Error(), "recovery unavailable") {
					t.Fatalf("expected failed rollback: %v", err)
				}
				wantResumes, wantStatus := 6, "stopped"
				switch mode {
				case "finished":
					wantResumes, wantStatus = 3, "applied"
				case "idle":
					wantStatus = "applied"
				case "blocked":
					time.Sleep(2 * time.Second)
					synctest.Wait()
					cancel()
				case "lookup-error":
					wantStatus = "failed"
				case "retire":
					m.Retire()
				default:
					time.Sleep(time.Second)
					synctest.Wait()
					if mode == "screen" || mode == "turn" {
						// Even a higher turn on the first poll could predate STOP.
						if err := control.SetPaused(ctx, true); err == nil || !strings.Contains(err.Error(), "unconfirmed") {
							t.Fatalf("lost recovery at baseline: %v", err)
						}
						time.Sleep(time.Second)
						synctest.Wait()
						wantResumes = 3
						if err := control.SetPaused(ctx, false); err != nil {
							t.Fatalf("resume after progress: %v", err)
						}
					} else if mode == "permanent" {
						wantStatus = "failed"
					}
					cancel()
				}
				<-control.done
				if (mode == "screen" || mode == "turn") && polls != 2 {
					t.Fatalf("expected two working observations, got %d", polls)
				}
				if resumes != wantResumes || conn.workflows != 0 {
					t.Fatalf("resumes=%d, want %d, remaining holds=%d", resumes, wantResumes, conn.workflows)
				}
				for _, u := range updates {
					if u.Status == "paused" {
						t.Fatalf("unconfirmed pause reported: %+v", updates)
					}
				}
				if final := updates[len(updates)-1]; !final.Done || final.Status != wantStatus {
					t.Fatalf("unexpected final trace: %+v", updates)
				}
			})
		})
	}
}

func TestHerdrTraceUncertainPauseOnLiveIdle(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	for _, tc := range []struct {
		name    string
		turn    int
		advance bool
		fail    bool
	}{
		{"initial-working", 0, false, false},
		{"same-turn", 2, false, false},
		{"same-turn-failed", 2, false, true},
		{"advanced-turn", 2, true, false},
		{"advanced-turn-failed", 2, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := NewManager(Options{})
				defer m.CloseAll()
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				snap := herdrTermSnap{Address: "remote/wf-test", Name: "wf-test", PID: 1234, State: "live", Turn: tc.turn, Status: json.RawMessage(`"working"`)}
				control := NewHerdrTraceControl(toHerdrTerminal(snap, ""))
				lostReply := make(heldHerdrReply)
				defer close(lostReply)
				resumes := 0
				lastMethod := ""
				installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
					previous := lastMethod
					lastMethod = method
					switch method {
					case "terminal.get":
						return snap, nil
					case "terminal.read":
						return map[string]string{"text": "unchanged"}, nil
					case "machine.exec":
						if strings.Contains(string(params), "-STOP") {
							// The turn completes after the identity check, just before STOP.
							if tc.advance {
								snap.Turn++
							}
							snap.Status = json.RawMessage(`"idle"`)
							return lostReply, nil
						}
						if strings.Contains(string(params), "-CONT") {
							if previous != "terminal.get" || !strings.Contains(string(params), `"-1234"`) {
								t.Errorf("resume without fresh identity check: previous=%s params=%s", previous, params)
							}
							resumes++
							if resumes <= 3 || tc.fail {
								return nil, errors.New("resume unavailable")
							}
							return map[string]int{"code": 0}, nil
						}
					}
					return nil, errors.New("unexpected " + method)
				})
				var final HerdrTraceUpdate
				var resumesAtDone int
				go m.TrackHerdrTrace(ctx, control, func(u HerdrTraceUpdate) {
					if u.Done {
						final, resumesAtDone = u, resumes
					}
				})
				if err := control.SetPaused(ctx, true); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "resume unavailable") {
					t.Fatalf("expected lost STOP reply and failed rollback: %v", err)
				}
				<-control.done
				wantResumes := 4
				want := HerdrTraceUpdate{Status: "applied", Output: "unchanged", Done: true}
				if tc.fail {
					wantResumes = 6
					want.Status, want.Error = "failed", "resume unavailable"
				}
				if ctx.Err() != nil || resumesAtDone != wantResumes || final != want {
					t.Fatalf("ctx=%v resumes before completion=%d, want %d, final=%+v", ctx.Err(), resumesAtDone, wantResumes, final)
				}
			})
		})
	}
}

func TestWorkflowPauseRejectedStop(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		m := NewManager(Options{})
		defer m.CloseAll()
		term := HerdrTerminal{Address: "remote/wf-test", Machine: "remote", Name: "wf-test", PID: 1234, State: "live"}
		control := NewHerdrTraceControl(term)
		var signals []string
		installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
			switch method {
			case "terminal.get":
				snap := herdrTermSnap{Address: term.Address, Name: term.Name, PID: term.PID, State: term.State}
				if len(signals) > 0 {
					snap.Turn, snap.Status = 1, json.RawMessage(`"idle"`)
				}
				return snap, nil
			case "machine.exec":
				var req struct{ Argv []string }
				if err := json.Unmarshal(params, &req); err != nil {
					return nil, err
				}
				signals = append(signals, req.Argv[1])
				return map[string]int{"code": 1}, nil
			}
			return nil, nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		var updates []HerdrTraceUpdate
		go m.TrackHerdrTrace(ctx, control, func(u HerdrTraceUpdate) { updates = append(updates, u) })
		if err := control.SetPaused(ctx, true); err == nil || !strings.Contains(err.Error(), "-STOP") {
			t.Fatalf("expected rejected STOP, got %v", err)
		}
		<-control.done
		if !slices.Equal(signals, []string{"-STOP"}) || len(updates) != 1 || !updates[0].Done || updates[0].Status != "applied" {
			t.Fatalf("rejected STOP: signals=%v updates=%+v", signals, updates)
		}
	})
}

func TestHerdrTraceFinalResume(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	for _, mode := range []string{"transient", "permanent", "retire"} {
		synctest.Test(t, func(t *testing.T) {
			m := NewManager(Options{})
			defer m.CloseAll()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			snap := herdrTermSnap{Address: "remote/wf-test", Name: "wf-test", PID: 1234, State: "live"}
			control := NewHerdrTraceControl(toHerdrTerminal(snap, ""))
			resumes := 0
			installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
				switch method {
				case "terminal.get":
					return snap, nil
				case "machine.exec":
					if strings.Contains(string(params), "-CONT") {
						resumes++
						if mode == "permanent" || resumes < 3 {
							return nil, errors.New("resume unavailable")
						}
					}
					return map[string]int{"code": 0}, nil
				}
				return nil, nil
			})
			var final HerdrTraceUpdate
			go m.TrackHerdrTrace(ctx, control, func(u HerdrTraceUpdate) { final = u })
			if err := control.SetPaused(ctx, true); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			conn := m.herdrConn
			if mode == "retire" {
				m.Retire()
			} else {
				cancel()
			}
			<-control.done
			want := HerdrTraceUpdate{Status: "stopped", Done: true}
			if mode == "permanent" {
				want.Status, want.Error = "failed", "resume unavailable"
			}
			wantDelay := 450 * time.Millisecond
			if mode == "retire" {
				wantDelay += time.Second // The next poll detects retirement.
				select {
				case <-conn.Done():
				default:
					t.Fatal("retired connection still open after resume")
				}
			}
			if resumes != 3 || final != want || time.Since(start) != wantDelay {
				t.Fatalf("%s: attempts=%d final=%+v elapsed=%v", mode, resumes, final, time.Since(start))
			}
		})
	}
}

func TestHerdrTraceCompletion(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	for _, tc := range []struct {
		name     string
		terminal HerdrTerminal
		statuses []string // An empty entry simulates a failed terminal.get.
		exitCode int
		wantErr  string
	}{
		{"fast-idle", HerdrTerminal{Turn: 4}, []string{"idle"}, 0, ""},
		{"zero-turn-idle", HerdrTerminal{State: "live", Turn: 0}, []string{"idle"}, 0, ""},
		{"retry-reset", HerdrTerminal{Turn: 4}, []string{"", "", "working", "", "", "done"}, 0, ""},
		{"unrecoverable", HerdrTerminal{Turn: 4}, []string{"", "", ""}, 0, "lookup failed"},
		{"done-nonzero", HerdrTerminal{Turn: 4}, []string{"done"}, 9, "code 9"},
		{"idle-nonzero", HerdrTerminal{Turn: 4}, []string{"idle"}, 7, "code 7"},
		{"initial-finished", HerdrTerminal{}, []string{"working"}, 3, "code 3"},
		{"initial-done", HerdrTerminal{}, []string{"done"}, 0, ""},
		{"initial-error", HerdrTerminal{}, []string{"error"}, 0, "执行出错"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := NewManager(Options{})
				defer m.CloseAll()
				lookups := 0
				installHerdrTestResponder(m, bin, func(method string, _ json.RawMessage) (any, error) {
					if method == "terminal.read" {
						return map[string]string{"text": "partial output"}, nil
					}
					if method != "terminal.get" || lookups >= len(tc.statuses) {
						t.Fatalf("unexpected %s after %d lookups", method, lookups)
					}
					state := tc.statuses[lookups]
					lookups++
					if state == "" {
						return nil, errors.New("lookup failed")
					}
					snap := herdrTermSnap{Turn: tc.terminal.Turn + 1, State: "live", Status: json.RawMessage(`"` + state + `"`)}
					if tc.exitCode != 0 {
						snap.State, snap.ExitCode = "finished", &tc.exitCode
					}
					return snap, nil
				})
				tc.terminal.Address = "t1"
				control := NewHerdrTraceControl(tc.terminal)
				var final HerdrTraceUpdate
				start := time.Now()
				m.TrackHerdrTrace(t.Context(), control, func(u HerdrTraceUpdate) { final = u })
				want := "applied"
				if tc.wantErr != "" {
					want = "failed"
				}
				if !final.Done || final.Status != want || final.Output != "partial output" || !strings.Contains(final.Error, tc.wantErr) ||
					lookups != len(tc.statuses) || (tc.terminal.Turn == 0 && time.Since(start) != 0) {
					t.Fatalf("final=%+v, lookups=%d, elapsed=%v", final, lookups, time.Since(start))
				}
			})
		})
	}
}

func TestSetPausedWaitCanBeCancelled(t *testing.T) {
	for _, endTrace := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		control := NewHerdrTraceControl(HerdrTerminal{Address: "t1"})
		done := make(chan error, 1)
		go func() { done <- control.SetPaused(ctx, true) }()
		req := <-control.requests
		if endTrace {
			close(control.done)
		} else {
			cancel()
		}
		select {
		case err := <-done:
			if err == nil || !endTrace && !errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected pause result: %v", err)
			}
		case <-time.After(time.Second):
			t.Error("SetPaused did not return after cancellation")
		}
		cancel()
		req.result <- nil
	}
}

func TestWorkflowPauseRetryRemoteResume(t *testing.T) {
	bin, _ := setupHerdrTestEnv(t, t.TempDir())
	m := NewManager(Options{})
	defer m.CloseAll()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	term := HerdrTerminal{Address: "workspace/wf-test", Machine: "workspace", Name: "wf-test"}
	control := NewHerdrTraceControl(term)
	attempts := 0
	installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
		switch method {
		case "terminal.get":
			return map[string]any{"address": term.Address, "name": term.Name, "pid": 1234, "state": "live"}, nil
		case "machine.exec":
			if strings.Contains(string(params), "-CONT") {
				attempts++
				if attempts == 1 {
					return nil, errors.New("temporarily unavailable")
				}
			}
			return map[string]int{"code": 0}, nil
		}
		return nil, nil
	})
	go m.TrackHerdrTrace(ctx, control, func(HerdrTraceUpdate) {})
	if err := control.SetPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := control.SetPaused(ctx, false); err == nil {
		t.Fatal("expected initial resume to fail")
	}
	if err := control.SetPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-control.done
	if attempts != 2 {
		t.Fatalf("resume attempts: %d", attempts)
	}
}

func TestHerdrTraceGuards(t *testing.T) {
	m := NewManager(Options{})
	unexpected := func(HerdrTraceUpdate) { t.Fatal("unexpected trace update") }
	m.TrackHerdrTrace(t.Context(), nil, unexpected)
	m.TrackHerdrTrace(t.Context(), NewHerdrTraceControl(HerdrTerminal{Address: "  "}), unexpected)
	control := NewHerdrTraceControl(HerdrTerminal{Address: "t5"})
	m.TrackHerdrTrace(t.Context(), control, nil)
	select {
	case <-control.done:
	default:
		t.Fatal("control still waiting for a trace with no callback")
	}
}

func TestHerdrInterruptBeforeNextTurn(t *testing.T) {
	root := t.TempDir()
	bin, _ := setupHerdrTestEnv(t, root)
	for _, mode := range []string{"confirmed", "timeout-idle", "timeout-working", "timeout-lookup-error", "rpc-error"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				done := make(chan Event, 2)
				m := NewManager(Options{
					MCPTarget: func() (string, string, string, error) { return "wuwei", root, "", nil },
					Emit: func(ev Event) {
						if ev.Type == "turn_done" || ev.Type == "error" {
							done <- ev
						}
					},
				})
				defer m.CloseAll()
				reply := make(heldHerdrReply)
				release := sync.OnceFunc(func() { close(reply) })
				defer release()
				sends := make(chan struct{}, 3)
				interrupted := false
				status := json.RawMessage(`"working"`)
				installHerdrTestResponder(m, bin, func(method string, _ json.RawMessage) (any, error) {
					switch method {
					case "terminal.get":
						if status == nil {
							return nil, errors.New("lookup failed")
						}
						return herdrTermSnap{Address: "t5", State: "live", Status: status}, nil
					case "terminal.send":
						sends <- struct{}{}
					case "terminal.interrupt":
						interrupted = true
						if mode == "rpc-error" {
							return reply, errors.New("interrupt failed")
						}
						return reply, nil
					}
					return nil, nil
				})
				prompt := func(id string) {
					t.Helper()
					if err := m.Prompt(t.Context(), PromptRequest{CardID: "panel", Terminal: "t5", TurnID: id, Text: id}); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
				}
				prompt("A")
				if err := m.Cancel("panel", "A"); err != nil {
					t.Fatal(err)
				}
				if ev := <-done; ev.StopReason != "cancelled" {
					t.Fatalf("unexpected event: %+v", ev)
				}
				switch mode {
				case "timeout-idle":
					status = json.RawMessage(`"idle"`)
				case "timeout-lookup-error":
					status = nil
				}
				prompt("B")
				if !interrupted || len(sends) != 1 {
					t.Fatalf("before interrupt reply: interrupted=%t sends=%d", interrupted, len(sends))
				}
				if strings.HasPrefix(mode, "timeout-") {
					time.Sleep(3 * time.Second)
					synctest.Wait()
				} else {
					release()
					synctest.Wait()
				}
				if mode != "confirmed" && mode != "timeout-idle" {
					checkRejected := func(id string) {
						t.Helper()
						select {
						case ev := <-done:
							if ev.Type != "error" || ev.TurnID != id || !strings.Contains(ev.Error, "上一轮中断尚未生效") || len(sends) != 1 {
								t.Fatalf("turn %s: sends=%d event=%+v", id, len(sends), ev)
							}
						default:
							t.Fatalf("turn %s was not rejected: sends=%d", id, len(sends))
						}
					}
					checkRejected("B")
					release() // A late reply must not erase the failed interrupt.
					synctest.Wait()
					status = json.RawMessage(`{"state":"working"}`)
					prompt("C")
					checkRejected("C")
					status = json.RawMessage(`"idle"`)
					prompt("D")
				}
				if len(sends) != 2 {
					t.Fatalf("expected a new turn after acknowledgement or idle: sends=%d", len(sends))
				}
			})
		})
	}
}

func TestHerdrInteractiveCancelBeforeSendAndExitCode(t *testing.T) {
	root := t.TempDir()
	bin, _ := setupHerdrTestEnv(t, root)
	for _, mode := range []string{"cancel", "done", "idle"} {
		t.Run(mode, func(t *testing.T) {
			events := make(chan Event, 16)
			interrupted := make(chan struct{})
			var m *Manager
			m = NewManager(Options{
				MCPTarget: func() (string, string, string, error) { return "wuwei", root, "", nil },
				Emit:      func(ev Event) { events <- ev },
				MCPInfo: func() *MCPInfo {
					// Finish the interrupt while the prompt is still being built.
					if mode == "cancel" {
						if err := m.Cancel("panel", "first"); err != nil {
							t.Error(err)
						}
						select {
						case <-interrupted:
						case <-time.After(3 * time.Second):
							t.Error("no interrupt")
						}
					}
					return nil
				},
			})
			defer m.CloseAll()
			sent := false
			installHerdrTestResponder(m, bin, func(method string, _ json.RawMessage) (any, error) {
				switch method {
				case "terminal.interrupt":
					close(interrupted)
				case "terminal.send":
					sent = true
				case "terminal.get":
					if sent {
						return map[string]any{"turn": 2, "state": "finished", "status": mode, "exit_code": 19}, nil
					}
					return map[string]any{"turn": 1, "state": "live", "status": "idle"}, nil
				}
				return nil, nil
			})
			if _, err := m.Start(t.Context(), StartRequest{CardID: "panel", Terminal: "t5"}); err != nil {
				t.Fatal(err)
			}
			if err := m.Prompt(t.Context(), PromptRequest{CardID: "panel", TurnID: "first", Text: "test"}); err != nil {
				t.Fatal(err)
			}
			if mode == "cancel" {
				if ev := nextACPEvent(t, events, "turn_done"); ev.StopReason != "cancelled" || sent {
					t.Fatalf("cancelled turn: sent=%t event=%+v", sent, ev)
				}
			} else if ev := nextACPEvent(t, events, "error"); !strings.Contains(ev.Error, "code 19") {
				t.Fatalf("expected failed exit, got %+v", ev)
			}
		})
	}
}

func TestWorkflowPauseTargetsOriginalHerdrGroup(t *testing.T) {
	_, dir := setupHerdrTestEnv(t, t.TempDir())
	m := NewManager(Options{})
	defer m.CloseAll()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	control := NewHerdrTraceControl(HerdrTerminal{Address: "workspace/wf-test", Machine: "workspace", Name: "wf-test"})
	var statuses []string
	go m.TrackHerdrTrace(ctx, control, func(u HerdrTraceUpdate) { statuses = append(statuses, u.Status) })
	for _, paused := range []bool{true, true, false, true} {
		if err := control.SetPaused(ctx, paused); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	<-control.done
	if !slices.Equal(statuses, []string{"paused", "running", "paused", "stopped"}) {
		t.Fatalf("unexpected pause transitions: %v", statuses)
	}
	log, err := os.ReadFile(filepath.Join(dir, "calls.log"))
	if err != nil || strings.Count(string(log), `"-STOP","--","-3456"`) != 2 ||
		strings.Count(string(log), `"-CONT","--","-3456"`) != 2 || strings.Count(string(log), `"on":"workspace"`) != 4 {
		t.Fatalf("unexpected control calls: %s, %v", log, err)
	}
}

func TestHerdrInteractiveAttach(t *testing.T) {
	vault := t.TempDir()
	setupHerdrTestEnv(t, vault)
	m := NewManager(Options{MCPTarget: func() (string, string, string, error) {
		return "/fake/wuwei", vault, "", nil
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

type machineTestHost struct {
	hostv1.UnimplementedHostServiceServer
	requests chan proto.Message
}

func (s *machineTestHost) GetHostInfo(context.Context, *hostv1.GetHostInfoRequest) (*hostv1.GetHostInfoResponse, error) {
	return &hostv1.GetHostInfoResponse{Host: &hostv1.HostInfo{MachineId: "desk"}}, nil
}

func (s *machineTestHost) AddMachine(_ context.Context, r *hostv1.AddMachineRequest) (*hostv1.AddMachineResponse, error) {
	s.requests <- r
	if r.Name == "rejected" {
		return nil, status.Error(codes.Unavailable, "provisioning failed")
	}
	return &hostv1.AddMachineResponse{Machine: &hostv1.MachineInfo{
		Name: r.Name, Host: "remote", Target: r.Target, State: "connected", Version: "v1",
		Session: r.Session, Temporary: r.Temporary, Via: r.Via != "",
	}}, nil
}

func (s *machineTestHost) ConnectMachine(_ context.Context, r *hostv1.ConnectMachineRequest) (*hostv1.ConnectMachineResponse, error) {
	s.requests <- r
	return &hostv1.ConnectMachineResponse{Machine: &hostv1.MachineInfo{Name: r.Name, Host: "remote", State: "connected"}}, nil
}

func (s *machineTestHost) RemoveMachine(_ context.Context, r *hostv1.RemoveMachineRequest) (*hostv1.RemoveMachineResponse, error) {
	s.requests <- r
	return &hostv1.RemoveMachineResponse{}, nil
}

func TestHerdrMachineHostRouting(t *testing.T) {
	_, stateDir := setupHerdrTestEnv(t, t.TempDir())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host := &machineTestHost{requests: make(chan proto.Message, 8)}
	server := grpc.NewServer()
	hostv1.RegisterHostServiceServer(server, host)
	go server.Serve(ln)
	t.Cleanup(server.Stop)
	t.Setenv("WUWEI_HOSTD_ADDR", ln.Addr().String())
	t.Setenv("WUWEI_HOSTD_DISABLE", "")
	m := NewManager(Options{})
	t.Cleanup(m.Retire)
	ctx := t.Context()
	req := AddMachineRequest{Name: " devbox ", Target: " user@dev ", Session: "work", Temporary: true}
	added, err := m.AddHerdrMachine(ctx, req)
	want := HerdrMachine{Name: "devbox", Host: "remote", Target: "user@dev", State: "connected", Version: "v1", Session: "work", Temporary: true}
	if err != nil || added != want {
		t.Fatalf("add: %+v %v, want %+v", added, err, want)
	}
	connected, err := m.ConnectHerdrMachine(ctx, req.Name)
	if err != nil || connected != (HerdrMachine{Name: "devbox", Host: "remote", State: "connected"}) {
		t.Fatalf("connect: %+v %v", connected, err)
	}
	if err := m.RemoveHerdrMachine(ctx, req.Name); err != nil {
		t.Fatal(err)
	}
	if via, err := m.AddHerdrMachine(ctx, AddMachineRequest{Name: "custom", Via: " ssh dev "}); err != nil || !via.Via {
		t.Fatalf("custom transport: %+v %v", via, err)
	}
	if _, err := m.AddHerdrMachine(ctx, AddMachineRequest{Name: "rejected", Target: "box"}); status.Code(err) != codes.Unavailable {
		t.Fatalf("provisioning error should not trigger a second add through Herdr: %v", err)
	}
	for _, want := range []proto.Message{
		&hostv1.AddMachineRequest{Name: "devbox", Target: "user@dev", Session: "work", Temporary: true},
		&hostv1.ConnectMachineRequest{Name: "devbox"},
		&hostv1.RemoveMachineRequest{Name: "devbox"},
		&hostv1.AddMachineRequest{Name: "custom", Via: "ssh dev"},
		&hostv1.AddMachineRequest{Name: "rejected", Target: "box"},
	} {
		select {
		case got := <-host.requests:
			if !proto.Equal(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		default:
			t.Fatalf("missing %T", want)
		}
	}

	// Disable an already connected client and verify all three legacy RPCs.
	t.Setenv("WUWEI_HOSTD_DISABLE", "1")
	if _, err := m.AddHerdrMachine(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ConnectHerdrMachine(ctx, req.Name); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveHerdrMachine(ctx, req.Name); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(stateDir, "calls.log"))
	if err != nil || len(host.requests) != 0 {
		t.Fatalf("expected Herdr fallback: log error %v, unexpected host calls %d", err, len(host.requests))
	}
	for _, method := range []string{"machine.add", "machine.connect", "machine.rm"} {
		if strings.Count(string(log), "rpc "+method) != 1 {
			t.Fatalf("expected exactly one %s in %s", method, log)
		}
	}
}

func TestHerdrStatusProvidersSpawnAttachAndMachines(t *testing.T) {
	t.Setenv("WUWEI_HOSTD_DISABLE", "")
	t.Setenv("WUWEI_HOSTD_ADDR", "")
	t.Setenv("WUWEI_HOSTD_BIN", filepath.Join(t.TempDir(), "missing"))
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
		MCPTarget: func() (string, string, string, error) { return "/fake/wuwei", vault, "", nil },
		MCPInfo: func() *MCPInfo {
			return &MCPInfo{URL: "http://127.0.0.1:4318/mcp", Token: "tok", Port: 4318, VaultRoot: vault}
		},
		Config: func() Config { return Config{DefaultProvider: "herdr:codex", DefaultPolicy: PolicyMCPAuto} },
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

func TestCleanupRechecksConfirmedIdleTerminal(t *testing.T) {
	root := t.TempDir()
	snap := herdrTermSnap{
		Address: "remote/a", PID: 42, Turn: 1, Name: "agent", State: "live", Status: json.RawMessage(`"idle"`),
		Labels: map[string]string{"wuwei_vault": root, "wuwei_group": "g"},
	}
	req := KillIdleHerdrRequest{VaultRoot: root, GroupID: "g", Terminal: toHerdrTerminal(snap, root)}
	m := &Manager{}
	if !m.stillIdle(req, snap) {
		t.Fatal("unchanged idle session was skipped")
	}
	snap.Status = json.RawMessage(`{"state":"done"}`)
	if !m.stillIdle(req, snap) {
		t.Fatal("completed turn is idle")
	}
	for name, change := range map[string]func(*herdrTermSnap){
		"working":     func(s *herdrTermSnap) { s.Status = json.RawMessage(`"working"`) },
		"approval":    func(s *herdrTermSnap) { s.Status = json.RawMessage(`{"state":"blocked"}`) },
		"error":       func(s *herdrTermSnap) { s.Status = json.RawMessage(`"error"`) },
		"unknown":     func(s *herdrTermSnap) { s.Status = nil },
		"finished":    func(s *herdrTermSnap) { s.State = "finished" },
		"new turn":    func(s *herdrTermSnap) { s.Turn++ },
		"new process": func(s *herdrTermSnap) { s.PID++ },
		"machine":     func(s *herdrTermSnap) { s.Address = "a" },
		"unbound":     func(s *herdrTermSnap) { s.Labels = nil },
		"other vault": func(s *herdrTermSnap) { s.Labels = map[string]string{"wuwei_vault": t.TempDir(), "wuwei_group": "g"} },
		"other group": func(s *herdrTermSnap) { s.Labels = map[string]string{"wuwei_vault": root, "wuwei_group": "g2"} },
	} {
		current := snap
		change(&current)
		if m.stillIdle(req, current) {
			t.Errorf("must preserve terminal after change: %s", name)
		}
	}
	m.sessions = map[string]*cardSession{"agent": {terminal: snap.Address, ready: true, turn: &promptTurn{}}}
	if m.stillIdle(req, snap) {
		t.Fatal("active Wuwei turn must be protected even if Herdr still reports idle")
	}
}

func TestKillIdleHerdrRPC(t *testing.T) {
	root := t.TempDir()
	bin, _ := setupHerdrTestEnv(t, root)
	m := NewManager(Options{})
	defer m.CloseAll()
	current := herdrTermSnap{
		Address: "t7", PID: 12, State: "live", Status: json.RawMessage(`"idle"`),
		Labels: map[string]string{"wuwei_vault": root},
	}
	req := KillIdleHerdrRequest{VaultRoot: root, Terminal: toHerdrTerminal(current, root)}
	var lookupErr, killErr error
	var calls []string
	installHerdrTestResponder(m, bin, func(method string, params json.RawMessage) (any, error) {
		var in struct{ Terminal string }
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, err
		}
		calls = append(calls, method+" "+in.Terminal)
		switch method {
		case "terminal.get":
			return current, lookupErr
		case "terminal.kill":
			return nil, killErr
		}
		return nil, errors.New("unexpected " + method)
	})
	check := func(ended, failed bool, want ...string) {
		t.Helper()
		calls = nil
		got, err := m.KillIdleHerdr(t.Context(), req)
		if got != ended || (err != nil) != failed || !slices.Equal(calls, want) {
			t.Fatalf("ended=%v err=%v calls=%v, want ended=%v failed=%v calls=%v", got, err, calls, ended, failed, want)
		}
	}
	check(true, false, "terminal.get t7", "terminal.kill t7")
	killErr = errors.New("unavailable")
	check(false, true, "terminal.get t7", "terminal.kill t7")
	current.Status = json.RawMessage(`"blocked"`)
	check(false, false, "terminal.get t7")
	lookupErr = errors.New("terminal not found")
	check(false, false, "terminal.get t7")
	lookupErr = errors.New("disconnected")
	check(false, true, "terminal.get t7")
	req.VaultRoot = ""
	check(false, true)
}
