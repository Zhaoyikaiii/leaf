package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	herdrFrameData        uint8 = 0
	herdrFrameCredit      uint8 = 1
	herdrFrameClose       uint8 = 2
	herdrFrameResize      uint8 = 3
	herdrFrameFocus       uint8 = 4
	herdrFrameFacts       uint8 = 5
	herdrFrameAutoInput   uint8 = 6
	herdrFrameSizeControl uint8 = 7

	herdrMaxFrameSize = 16 << 20
)

type herdrRPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *herdrRPCError) Error() string {
	if e == nil {
		return ""
	}
	var detail struct {
		Kind string `json:"kind"`
	}
	if len(e.Data) > 0 && json.Unmarshal(e.Data, &detail) == nil && detail.Kind != "" && detail.Kind != e.Message {
		return fmt.Sprintf("%s (%s)", e.Message, detail.Kind)
	}
	return e.Message
}

type herdrRPCResponse struct {
	Result json.RawMessage
	Err    error
}

type herdrChannelEvent struct {
	Data   []byte
	Cols   int
	Rows   int
	Closed bool
	Reason string
}

type herdrStream struct {
	client   *herdrRPC
	channel  uint32
	terminal herdrTermSnap
	events   chan herdrChannelEvent
	closed   chan struct{}
	once     sync.Once
}

func (s *herdrStream) Events() <-chan herdrChannelEvent { return s.events }
func (s *herdrStream) Terminal() herdrTermSnap          { return s.terminal }

func (s *herdrStream) WriteData(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return s.client.writeFrame(s.channel, herdrFrameData, data)
}

func (s *herdrStream) Resize(cols, rows uint16) error {
	var payload [4]byte
	binary.LittleEndian.PutUint16(payload[0:2], cols)
	binary.LittleEndian.PutUint16(payload[2:4], rows)
	return s.client.writeFrame(s.channel, herdrFrameResize, payload[:])
}

func (s *herdrStream) Focus(focused bool) error {
	b := byte(0)
	if focused {
		b = 1
	}
	return s.client.writeFrame(s.channel, herdrFrameFocus, []byte{b})
}

func (s *herdrStream) AckCredit(n int) {
	if n <= 0 {
		return
	}
	var payload [4]byte
	binary.LittleEndian.PutUint32(payload[:], uint32(n))
	_ = s.client.writeFrame(s.channel, herdrFrameCredit, payload[:])
}

func (s *herdrStream) Close() {
	s.once.Do(func() {
		close(s.closed)
		s.client.unregisterChannel(s.channel)
		_ = s.client.writeFrame(s.channel, herdrFrameClose, []byte(`"client_close"`))
	})
}

type herdrRPC struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stderr   *boundedTail
	coreName string
	coreID   string
	version  string
	features []string

	wmu      sync.Mutex
	mu       sync.Mutex
	nextID   int64
	pending  map[int64]chan herdrRPCResponse
	channels map[uint32]*herdrStream
	early    map[uint32][]herdrChannelEvent
	closed   bool
	closeErr error
	done     chan struct{}
}

type boundedTail struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *boundedTail) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) >= b.max {
		b.buf.Reset()
		b.buf.Write(p[len(p)-b.max:])
		return len(p), nil
	}
	if b.buf.Len()+len(p) > b.max {
		drop := b.buf.Len() + len(p) - b.max
		b.buf.Next(drop)
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *boundedTail) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

type herdrHelloResult struct {
	Core struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"core"`
	Version  string   `json:"version"`
	Framed   bool     `json:"framed"`
	Features []string `json:"features"`
}

func dialHerdr(ctx context.Context, bin string, env []string) (*herdrRPC, error) {
	cmd := exec.Command(bin, "connect")
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr := &boundedTail{max: 4096}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	c := &herdrRPC{
		cmd:      cmd,
		stdin:    stdin,
		stderr:   stderr,
		nextID:   1,
		pending:  make(map[int64]chan herdrRPCResponse),
		channels: make(map[uint32]*herdrStream),
		early:    make(map[uint32][]herdrChannelEvent),
		done:     make(chan struct{}),
	}

	br := bufio.NewReaderSize(stdout, 64*1024)
	helloReq := []byte(`{"jsonrpc":"2.0","id":1,"method":"hello","params":{"generation":1,"framed":true}}` + "\n")
	if _, err := stdin.Write(helloReq); err != nil {
		c.Close()
		return nil, fmt.Errorf("herdr hello write: %w", err)
	}

	type lineRes struct {
		line []byte
		err  error
	}
	lineCh := make(chan lineRes, 1)
	go func() {
		line, err := br.ReadBytes('\n')
		lineCh <- lineRes{line, err}
	}()

	var line []byte
	select {
	case res := <-lineCh:
		if res.err != nil {
			c.Close()
			if msg := stderr.String(); msg != "" {
				return nil, fmt.Errorf("herdr hello: %s", msg)
			}
			return nil, fmt.Errorf("herdr hello read: %w", res.err)
		}
		line = res.line
	case <-ctx.Done():
		c.Close()
		return nil, ctx.Err()
	}

	var envMsg struct {
		Result herdrHelloResult `json:"result"`
		Error  *herdrRPCError   `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(line), &envMsg); err != nil {
		c.Close()
		return nil, fmt.Errorf("herdr hello decode: %w", err)
	}
	if envMsg.Error != nil {
		c.Close()
		return nil, envMsg.Error
	}
	if !envMsg.Result.Framed {
		c.Close()
		return nil, errors.New("herdr core does not support framed mode")
	}
	c.coreID = envMsg.Result.Core.ID
	c.coreName = envMsg.Result.Core.Name
	c.version = envMsg.Result.Version
	c.features = envMsg.Result.Features

	go c.readLoop(br)
	return c, nil
}

func (c *herdrRPC) Done() <-chan struct{} { return c.done }

func (c *herdrRPC) Close() {
	c.mu.Lock()
	already := c.closed
	c.closed = true
	if c.closeErr == nil {
		c.closeErr = errors.New("herdr connection closed")
	}
	pending := c.pending
	c.pending = nil
	channels := c.channels
	c.channels = nil
	c.early = nil
	c.mu.Unlock()

	if already {
		return
	}
	_ = c.stdin.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	for _, ch := range pending {
		ch <- herdrRPCResponse{Err: c.closeErr}
	}
	for _, st := range channels {
		close(st.events)
	}
}

func (c *herdrRPC) writeFrame(channel uint32, kind uint8, payload []byte) error {
	var hdr [9]byte
	binary.LittleEndian.PutUint32(hdr[0:4], channel)
	hdr[4] = kind
	binary.LittleEndian.PutUint32(hdr[5:9], uint32(len(payload)))
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := c.stdin.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := c.stdin.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func (c *herdrRPC) readLoop(br *bufio.Reader) {
	defer func() {
		waitErr := c.cmd.Wait()
		c.mu.Lock()
		c.closed = true
		if c.closeErr == nil {
			if msg := c.stderr.String(); msg != "" {
				c.closeErr = errors.New(msg)
			} else if waitErr != nil {
				c.closeErr = waitErr
			} else {
				c.closeErr = io.EOF
			}
		}
		err := c.closeErr
		pending := c.pending
		c.pending = nil
		channels := c.channels
		c.channels = nil
		c.early = nil
		c.mu.Unlock()
		for _, ch := range pending {
			ch <- herdrRPCResponse{Err: err}
		}
		for _, st := range channels {
			close(st.events)
		}
		close(c.done)
	}()

	var hdr [9]byte
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return
		}
		chID := binary.LittleEndian.Uint32(hdr[0:4])
		kind := hdr[4]
		length := binary.LittleEndian.Uint32(hdr[5:9])
		if length > herdrMaxFrameSize {
			return
		}
		var payload []byte
		if length > 0 {
			payload = make([]byte, length)
			if _, err := io.ReadFull(br, payload); err != nil {
				return
			}
		}
		if chID == 0 {
			if kind == herdrFrameData {
				c.handleRPC(payload)
			}
			continue
		}
		c.handleStreamFrame(chID, kind, payload)
	}
}

func (c *herdrRPC) handleRPC(payload []byte) {
	var msg struct {
		ID     int64           `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *herdrRPCError  `json:"error"`
	}
	if json.Unmarshal(payload, &msg) != nil || msg.ID == 0 {
		return
	}
	c.mu.Lock()
	ch := c.pending[msg.ID]
	delete(c.pending, msg.ID)
	c.mu.Unlock()
	if ch == nil {
		return
	}
	if msg.Error != nil {
		ch <- herdrRPCResponse{Err: msg.Error}
	} else {
		ch <- herdrRPCResponse{Result: msg.Result}
	}
}

func (c *herdrRPC) handleStreamFrame(chID uint32, kind uint8, payload []byte) {
	var ev herdrChannelEvent
	switch kind {
	case herdrFrameData:
		ev.Data = payload
	case herdrFrameResize, herdrFrameSizeControl:
		if len(payload) < 4 {
			return
		}
		ev.Cols = int(binary.LittleEndian.Uint16(payload[0:2]))
		ev.Rows = int(binary.LittleEndian.Uint16(payload[2:4]))
	case herdrFrameClose:
		ev.Closed = true
		ev.Reason = strings.TrimSpace(string(payload))
	default:
		return
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	st := c.channels[chID]
	if st == nil {
		if len(c.early[chID]) < 256 {
			c.early[chID] = append(c.early[chID], ev)
		}
		c.mu.Unlock()
		return
	}
	if ev.Closed {
		delete(c.channels, chID)
	}
	c.mu.Unlock()

	if ev.Closed {
		select {
		case st.events <- ev:
		case <-st.closed:
		}
		close(st.events)
		return
	}
	select {
	case st.events <- ev:
	case <-st.closed:
	}
}

func (c *herdrRPC) registerChannel(chID uint32, term herdrTermSnap) (*herdrStream, error) {
	c.mu.Lock()
	if c.closed {
		err := c.closeErr
		c.mu.Unlock()
		return nil, err
	}
	early := c.early[chID]
	delete(c.early, chID)
	bufSize := max(64, len(early)+16)
	st := &herdrStream{
		client:   c,
		channel:  chID,
		terminal: term,
		events:   make(chan herdrChannelEvent, bufSize),
		closed:   make(chan struct{}),
	}
	closedEarly := false
	for _, ev := range early {
		st.events <- ev
		if ev.Closed {
			closedEarly = true
			break
		}
	}
	if closedEarly {
		close(st.events)
	} else {
		c.channels[chID] = st
	}
	c.mu.Unlock()
	return st, nil
}

func (c *herdrRPC) unregisterChannel(chID uint32) {
	c.mu.Lock()
	delete(c.channels, chID)
	delete(c.early, chID)
	c.mu.Unlock()
}

func (c *herdrRPC) call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	if c.closed {
		err := c.closeErr
		c.mu.Unlock()
		return err
	}
	c.nextID++
	id := c.nextID
	ch := make(chan herdrRPCResponse, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	req := struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int64  `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	raw, err := json.Marshal(req)
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	if err := c.writeFrame(0, herdrFrameData, raw); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}

	select {
	case resp := <-ch:
		if resp.Err != nil {
			return resp.Err
		}
		if out != nil && len(resp.Result) > 0 {
			return json.Unmarshal(resp.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	case <-c.done:
		return c.closeErr
	}
}

type herdrMachineWire struct {
	Name      string `json:"name"`
	Host      string `json:"host"`
	ID        string `json:"id"`
	Target    string `json:"target"`
	State     string `json:"state"`
	Version   string `json:"version"`
	Session   string `json:"session"`
	Temporary bool   `json:"temporary"`
	Via       bool   `json:"via"`
}

type herdrTemplateWire struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Command     string `json:"command"`
}

type herdrListResult struct {
	Terminals []herdrTermSnap    `json:"terminals"`
	Machines  []herdrMachineWire `json:"machines"`
}

func (c *herdrRPC) listTerminals(ctx context.Context) (herdrListResult, error) {
	var res herdrListResult
	err := c.call(ctx, "terminal.list", map[string]any{}, &res)
	return res, err
}

func (c *herdrRPC) listMachines(ctx context.Context) ([]herdrMachineWire, error) {
	var res struct {
		Machines []herdrMachineWire `json:"machines"`
	}
	err := c.call(ctx, "machine.list", map[string]any{}, &res)
	return res.Machines, err
}

func (c *herdrRPC) listTemplates(ctx context.Context) ([]herdrTemplateWire, error) {
	var res struct {
		Templates []herdrTemplateWire `json:"templates"`
	}
	err := c.call(ctx, "templates.list", map[string]any{}, &res)
	return res.Templates, err
}

func (c *herdrRPC) getTerminal(ctx context.Context, terminal string) (herdrTermSnap, error) {
	var snap herdrTermSnap
	err := c.call(ctx, "terminal.get", map[string]any{"terminal": terminal}, &snap)
	if snap.Address == "" {
		snap.Address = terminal
	}
	return snap, err
}

func (c *herdrRPC) readTerminal(ctx context.Context, terminal string, lines int) (string, error) {
	var res struct {
		Text string `json:"text"`
	}
	err := c.call(ctx, "terminal.read", map[string]any{"terminal": terminal, "lines": lines}, &res)
	return res.Text, err
}

func (c *herdrRPC) runTerminal(ctx context.Context, params map[string]any) (herdrTermSnap, error) {
	var snap herdrTermSnap
	err := c.call(ctx, "terminal.run", params, &snap)
	return snap, err
}

func (c *herdrRPC) attachTerminal(ctx context.Context, terminal string, cols, rows, history int, observe bool) (*herdrStream, error) {
	params := map[string]any{
		"terminal":             terminal,
		"cols":                 cols,
		"rows":                 rows,
		"history":              history,
		"observe":              observe,
		"resize_notifications": true,
	}
	var res struct {
		Channel  uint32        `json:"channel"`
		Terminal herdrTermSnap `json:"terminal"`
	}
	if err := c.call(ctx, "terminal.attach", params, &res); err != nil {
		return nil, err
	}
	if res.Channel == 0 {
		return nil, errors.New("herdr terminal.attach returned channel 0")
	}
	return c.registerChannel(res.Channel, res.Terminal)
}

func (c *herdrRPC) sendTerminal(ctx context.Context, terminal, text string) error {
	return c.call(ctx, "terminal.send", map[string]any{"terminal": terminal, "text": text}, nil)
}

func (c *herdrRPC) sendKeys(ctx context.Context, terminal string, keys []string) error {
	return c.call(ctx, "terminal.keys", map[string]any{"terminal": terminal, "keys": keys}, nil)
}

func (c *herdrRPC) interruptTerminal(ctx context.Context, terminal string) error {
	return c.call(ctx, "terminal.interrupt", map[string]any{"terminal": terminal}, nil)
}

func (c *herdrRPC) killTerminal(ctx context.Context, terminal string) error {
	return c.call(ctx, "terminal.kill", map[string]any{"terminal": terminal}, nil)
}

func (c *herdrRPC) labelTerminal(ctx context.Context, terminal string, labels map[string]string) (herdrTermSnap, error) {
	var snap herdrTermSnap
	err := c.call(ctx, "terminal.label", map[string]any{"terminal": terminal, "labels": labels}, &snap)
	if snap.Address == "" {
		snap.Address = terminal
	}
	return snap, err
}

func (c *herdrRPC) addMachine(ctx context.Context, params map[string]any) (herdrMachineWire, error) {
	var m herdrMachineWire
	err := c.call(ctx, "machine.add", params, &m)
	return m, err
}

func (c *herdrRPC) connectMachine(ctx context.Context, name string) (herdrMachineWire, error) {
	var m herdrMachineWire
	err := c.call(ctx, "machine.connect", map[string]any{"machine": name}, &m)
	return m, err
}

func (c *herdrRPC) removeMachine(ctx context.Context, name string) error {
	return c.call(ctx, "machine.rm", map[string]any{"machine": name}, nil)
}

func (c *herdrRPC) subscribeEvents(ctx context.Context) (*herdrStream, []herdrTermSnap, error) {
	var res struct {
		Channel   *uint32         `json:"channel"`
		Terminals []herdrTermSnap `json:"terminals"`
	}
	if err := c.call(ctx, "events.subscribe", map[string]any{}, &res); err != nil {
		return nil, nil, err
	}
	if res.Channel == nil || *res.Channel == 0 {
		return nil, res.Terminals, errors.New("herdr events.subscribe returned no framed channel")
	}
	st, err := c.registerChannel(*res.Channel, herdrTermSnap{})
	return st, res.Terminals, err
}

// Helper to ensure callers wait briefly without leaking goroutines when dialing.
func dialHerdrDefault(bin string, env []string) (*herdrRPC, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return dialHerdr(ctx, bin, env)
}
