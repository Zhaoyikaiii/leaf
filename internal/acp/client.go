package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

type rpcResponse struct {
	result json.RawMessage
	err    error
}

type requestHandler func(context.Context, string, json.RawMessage) (any, *rpcError)

type connection struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan rpcResponse

	stderrMu  sync.Mutex
	stderrBuf []string

	onNotification func(method string, params json.RawMessage)
	bindRequest    func() requestHandler

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	errMu  sync.RWMutex
	exit   error
}

func startConnection(
	parent context.Context,
	command string,
	args []string,
	cwd string,
	env []string,
	onNotification func(method string, params json.RawMessage),
	bindRequest func() requestHandler,
) (*connection, error) {
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = cwd
	if len(env) > 0 {
		cmd.Env = env
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("启动 ACP 进程失败 (%s): %w", command, err)
	}
	c := &connection{
		cmd:            cmd,
		stdin:          stdin,
		stdout:         stdout,
		stderr:         stderr,
		pending:        make(map[string]chan rpcResponse),
		onNotification: onNotification,
		bindRequest:    bindRequest,
		ctx:            ctx,
		cancel:         cancel,
		done:           make(chan struct{}),
	}
	// A launcher such as npx can leave a child holding the inherited pipes.
	// Unblock readers and writers even if that child outlives the launcher.
	context.AfterFunc(ctx, func() {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
	})
	go c.readStderr()
	go c.readLoop()
	return c, nil
}

func (c *connection) readStderr() {
	reader := bufio.NewReader(c.stderr)
	for {
		line, err := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			c.stderrMu.Lock()
			c.stderrBuf = append(c.stderrBuf, trimmed)
			if len(c.stderrBuf) > 25 {
				c.stderrBuf = c.stderrBuf[len(c.stderrBuf)-25:]
			}
			c.stderrMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (c *connection) stderrTail() string {
	c.stderrMu.Lock()
	defer c.stderrMu.Unlock()
	if len(c.stderrBuf) == 0 {
		return ""
	}
	start := max(0, len(c.stderrBuf)-6)
	return strings.Join(c.stderrBuf[start:], "\n")
}

func (c *connection) readLoop() {
	defer func() {
		c.cancel()
		waitErr := c.cmd.Wait()
		if waitErr == nil && c.ctx.Err() != nil {
			waitErr = c.ctx.Err()
		}
		c.errMu.Lock()
		c.exit = waitErr
		c.errMu.Unlock()
		c.failAllPending(c.closedError(waitErr))
		close(c.done)
	}()

	reader := bufio.NewReaderSize(c.stdout, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			c.dispatchLine(trimmed)
		}
		if err != nil {
			return
		}
	}
}

func (c *connection) dispatchLine(line []byte) {
	var msg rpcMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		return
	}
	// Response to a client->agent request.
	if msg.Method == "" && len(msg.ID) > 0 {
		key := canonicalID(msg.ID)
		c.pendingMu.Lock()
		ch := c.pending[key]
		delete(c.pending, key)
		c.pendingMu.Unlock()
		if ch != nil {
			if msg.Error != nil {
				ch <- rpcResponse{err: msg.Error}
			} else {
				ch <- rpcResponse{result: msg.Result}
			}
		}
		return
	}
	// Notification from agent.
	if msg.Method != "" && len(msg.ID) == 0 {
		if c.onNotification != nil {
			c.onNotification(msg.Method, msg.Params)
		}
		return
	}
	// Inbound request from agent (e.g. session/request_permission).
	if msg.Method != "" && len(msg.ID) > 0 {
		id := append(json.RawMessage(nil), msg.ID...)
		method := msg.Method
		params := append(json.RawMessage(nil), msg.Params...)
		// Capture the turn on the reader goroutine, before a later prompt
		// response can release it. Only the permission wait is asynchronous.
		handle := c.bindRequest()
		go func() {
			res, rpcErr := handle(c.ctx, method, params)
			if rpcErr != nil {
				_ = c.sendError(id, rpcErr.Code, rpcErr.Message)
				return
			}
			_ = c.sendResult(id, res)
		}()
	}
}

func (c *connection) call(ctx context.Context, method string, params any, dst any) error {
	return c.callSent(ctx, method, params, dst, nil)
}

// A cancellation must never overtake its prompt on stdin.
func (c *connection) callSent(ctx context.Context, method string, params, dst any, sent chan<- struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	idNum := c.nextID.Add(1)
	idRaw := json.RawMessage(strconv.FormatInt(idNum, 10))
	key := canonicalID(idRaw)

	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	ch := make(chan rpcResponse, 1)
	c.pendingMu.Lock()
	select {
	case <-c.done:
		c.pendingMu.Unlock()
		return c.closedError(c.exitError())
	default:
		c.pending[key] = ch
	}
	c.pendingMu.Unlock()

	if err := c.writeMessage(rpcMessage{
		JSONRPC: "2.0",
		ID:      idRaw,
		Method:  method,
		Params:  rawParams,
	}); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		return err
	}

	if sent != nil {
		close(sent)
	}
	select {
	case resp := <-ch:
		if resp.err != nil {
			return resp.err
		}
		if dst != nil && len(resp.result) > 0 {
			if err := json.Unmarshal(resp.result, dst); err != nil {
				return fmt.Errorf("解析 %s 响应失败: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		return ctx.Err()
	case <-c.done:
		return c.closedError(c.exitError())
	}
}

func (c *connection) notifyUntil(done <-chan struct{}, method string, params any) error {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.writeUntil(done, rpcMessage{
		JSONRPC: "2.0",
		Method:  method,
		Params:  rawParams,
	})
}

func (c *connection) sendResult(id json.RawMessage, result any) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return c.writeMessage(rpcMessage{
		JSONRPC: "2.0",
		ID:      id,
		Result:  raw,
	})
}

func (c *connection) sendError(id json.RawMessage, code int, message string) error {
	return c.writeMessage(rpcMessage{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	})
}

func (c *connection) writeMessage(msg rpcMessage) error {
	return c.writeUntil(nil, msg)
}

func (c *connection) writeUntil(done <-chan struct{}, msg rpcMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-done:
		return nil
	default:
	}
	_, err = c.stdin.Write(data)
	return err
}

func (c *connection) failAllPending(err error) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for k, ch := range c.pending {
		delete(c.pending, k)
		ch <- rpcResponse{err: err}
	}
}

func (c *connection) exitError() error {
	c.errMu.RLock()
	defer c.errMu.RUnlock()
	return c.exit
}

func (c *connection) closedError(waitErr error) error {
	tail := c.stderrTail()
	if waitErr != nil && !errors.Is(waitErr, context.Canceled) {
		if tail != "" {
			return fmt.Errorf("ACP 进程已退出 (%v): %s", waitErr, tail)
		}
		return fmt.Errorf("ACP 进程已退出: %w", waitErr)
	}
	if tail != "" {
		return fmt.Errorf("ACP 连接已关闭: %s", tail)
	}
	return errors.New("ACP 连接已关闭")
}

func canonicalID(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return "s:" + s
	}
	return "n:" + string(trimmed)
}
