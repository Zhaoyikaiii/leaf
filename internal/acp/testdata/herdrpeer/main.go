package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	frameData   uint8 = 0
	frameCredit uint8 = 1
	frameClose  uint8 = 2
	frameResize uint8 = 3
	frameFocus  uint8 = 4
)

type peer struct {
	stateDir string
	vault    string
	wmu      sync.Mutex
	mu       sync.Mutex
	nextCh   uint32
	status   string
	msg      string
	turn     int
	screen   string
	machines []map[string]any
	labels   map[string]map[string]string
	channels map[uint32]*attachChan
}

type attachChan struct {
	terminal string
	observe  bool
	cols     int
	rows     int
}

func (p *peer) logCall(line string) {
	if p.stateDir == "" {
		return
	}
	f, err := os.OpenFile(filepath.Join(p.stateDir, "calls.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintln(f, line)
}

func (p *peer) writeFrame(ch uint32, kind uint8, payload []byte) {
	var hdr [9]byte
	binary.LittleEndian.PutUint32(hdr[0:4], ch)
	hdr[4] = kind
	binary.LittleEndian.PutUint32(hdr[5:9], uint32(len(payload)))
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, _ = os.Stdout.Write(hdr[:])
	if len(payload) > 0 {
		_, _ = os.Stdout.Write(payload)
	}
}

func (p *peer) reply(id json.RawMessage, result any, errMsg string) {
	var msg map[string]any
	if errMsg != "" {
		msg = map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": errMsg}}
	} else {
		msg = map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
	}
	raw, _ := json.Marshal(msg)
	p.writeFrame(0, frameData, raw)
}

func main() {
	p := &peer{
		stateDir: os.Getenv("WUWEI_TEST_HERDR_STATE"),
		vault:    os.Getenv("WUWEI_TEST_HERDR_VAULT"),
		nextCh:   1,
		status:   "idle",
		turn:     3,
		screen:   "baseline line\n",
		machines: []map[string]any{
			{"name": "workspace", "host": "linux-box", "id": "m-ws", "target": "workspace", "via": true, "state": "connected", "version": "0.1.23"},
		},
		labels: map[string]map[string]string{
			"t5": {"wuwei_vault": os.Getenv("WUWEI_TEST_HERDR_VAULT"), "wuwei_group": "g1"},
		},
		channels: make(map[uint32]*attachChan),
	}
	if len(os.Args) < 2 || os.Args[1] != "connect" {
		p.logCall("cli " + strings.Join(os.Args[1:], " "))
		return
	}

	br := bufio.NewReader(os.Stdin)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return
	}
	if os.Getenv("WUWEI_TEST_HERDR_HOLD") == "hello" {
		p.logCall("hello")
		_, _ = io.Copy(io.Discard, br)
		return
	}
	var hello struct {
		ID json.RawMessage `json:"id"`
	}
	_ = json.Unmarshal(line, &hello)
	helloResp, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      hello.ID,
		"result": map[string]any{
			"core":       map[string]any{"id": "core-1", "name": "test-host"},
			"version":    "0.1.23",
			"framed":     true,
			"generation": 1,
			"features":   []string{"framed", "attach", "events", "resize_notifications"},
		},
	})
	_, _ = os.Stdout.Write(append(helloResp, '\n'))

	var hdr [9]byte
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return
		}
		ch := binary.LittleEndian.Uint32(hdr[0:4])
		kind := hdr[4]
		length := binary.LittleEndian.Uint32(hdr[5:9])
		payload := make([]byte, length)
		if length > 0 {
			if _, err := io.ReadFull(br, payload); err != nil {
				return
			}
		}
		if ch == 0 && kind == frameData {
			p.handleRPC(payload)
			continue
		}
		p.handleStream(ch, kind, payload)
	}
}

func (p *peer) handleRPC(payload []byte) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(payload, &req) != nil {
		return
	}
	p.logCall("rpc " + req.Method + " " + string(req.Params))
	switch req.Method {
	case "machine.list":
		p.mu.Lock()
		ms := append([]map[string]any(nil), p.machines...)
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{"machines": ms}, "")
	case "machine.add":
		var in struct {
			Name   string `json:"name"`
			Target string `json:"target"`
			Via    string `json:"via"`
		}
		_ = json.Unmarshal(req.Params, &in)
		name := in.Name
		if name == "" {
			name = in.Target
		}
		m := map[string]any{"name": name, "host": name, "id": "m-" + name, "target": in.Target, "state": "connected", "version": "0.1.23", "via": in.Via != ""}
		p.mu.Lock()
		p.machines = append(p.machines, m)
		p.mu.Unlock()
		p.reply(req.ID, m, "")
	case "machine.connect":
		var in struct {
			Machine string `json:"machine"`
		}
		_ = json.Unmarshal(req.Params, &in)
		p.reply(req.ID, map[string]any{"name": in.Machine, "host": in.Machine, "state": "connected", "version": "0.1.23"}, "")
	case "machine.rm":
		var in struct {
			Machine string `json:"machine"`
		}
		_ = json.Unmarshal(req.Params, &in)
		p.mu.Lock()
		var kept []map[string]any
		for _, m := range p.machines {
			if m["name"] != in.Machine {
				kept = append(kept, m)
			}
		}
		p.machines = kept
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{"removed": true}, "")
	case "templates.list":
		p.reply(req.ID, map[string]any{
			"templates": []map[string]any{
				{"name": "reviewer", "description": "Code reviewer", "command": "codex"},
			},
		}, "")
	case "terminal.list":
		p.mu.Lock()
		ms := append([]map[string]any(nil), p.machines...)
		l5 := mapsClone(p.labels["t5"])
		l13 := mapsClone(p.labels["workspace/t13"])
		var spawned []map[string]any
		for _, addr := range []string{"t9", "workspace/t9"} {
			if labels := p.labels[addr]; labels["wuwei_binding"] != "" {
				spawned = append(spawned, map[string]any{"address": addr, "state": "live", "labels": mapsClone(labels)})
			}
		}
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{
			"hidden_finished": 0,
			"machines":        ms,
			"terminals": append(spawned, []map[string]any{
				{"address": "t5", "agent": "codex", "title": "Vault Codex", "cwd": filepath.Join(p.vault, "sub"), "where": "wuwei / 1", "state": "live", "status": "idle", "turn": 3, "cols": 100, "rows": 32, "labels": l5},
				{"address": "workspace/t13", "agent": "agy", "title": "Linux Agent", "cwd": "/data/workspace/app", "state": "live", "status": "working", "turn": 1, "cols": 120, "rows": 40, "labels": l13},
			}...),
		}, "")
	case "terminal.label":
		var in struct {
			Terminal string            `json:"terminal"`
			Labels   map[string]string `json:"labels"`
		}
		_ = json.Unmarshal(req.Params, &in)
		p.mu.Lock()
		cur := p.labels[in.Terminal]
		if cur == nil {
			cur = map[string]string{}
			p.labels[in.Terminal] = cur
		}
		for k, v := range in.Labels {
			if v == "" {
				delete(cur, k)
			} else {
				cur[k] = v
			}
		}
		outLabels := mapsClone(cur)
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{
			"address": in.Terminal,
			"agent":   "agy",
			"title":   "Labeled " + in.Terminal,
			"state":   "live",
			"cols":    120,
			"rows":    40,
			"labels":  outLabels,
		}, "")
	case "terminal.get":
		var in struct {
			Terminal string `json:"terminal"`
		}
		_ = json.Unmarshal(req.Params, &in)
		if in.Terminal == "workspace/wf-test" {
			p.reply(req.ID, map[string]any{
				"address": in.Terminal, "name": "wf-test", "pid": 3456, "state": "live", "status": "working",
			}, "")
			return
		}
		p.mu.Lock()
		st, msg, turn := p.status, p.msg, p.turn
		labels := mapsClone(p.labels[in.Terminal])
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{
			"labels":  labels,
			"address": in.Terminal,
			"agent":   "codex",
			"title":   "Herdr Codex",
			"state":   "live",
			"cols":    100,
			"rows":    32,
			"turn":    turn,
			"status":  map[string]any{"state": st, "msg": msg},
		}, "")
	case "machine.exec":
		if os.Getenv("WUWEI_TEST_HERDR_HOLD") == "machine.exec" {
			return
		}
		var in struct {
			Input []byte
		}
		_ = json.Unmarshal(req.Params, &in)
		p.reply(req.ID, map[string]any{"code": 0, "stdout": in.Input}, "")
	case "terminal.run":
		var in struct {
			Labels map[string]string `json:"labels"`
			On     string            `json:"on"`
			Cwd    string            `json:"cwd"`
			Argv   []string          `json:"argv"`
			Name   string            `json:"name"`
		}
		_ = json.Unmarshal(req.Params, &in)
		addr := "t9"
		if in.On != "" {
			addr = in.On + "/t9"
		}
		p.mu.Lock()
		p.labels[addr] = in.Labels
		p.status = "blocked"
		p.msg = "Approve edit Note.md?"
		p.turn = 1
		p.screen = "\x1b[32mThinking...\x1b[0m\n\x1b]7501;blocked\x07Waiting for approval\n"
		p.mu.Unlock()
		prog := "shell"
		if len(in.Argv) > 0 {
			prog = filepath.Base(in.Argv[0])
		}
		p.reply(req.ID, map[string]any{
			"address": addr,
			"name":    in.Name,
			"agent":   prog,
			"title":   "Spawned " + prog,
			"cwd":     in.Cwd,
			"state":   "live",
			"turn":    1,
			"cols":    100,
			"rows":    32,
		}, "")
	case "terminal.attach":
		var in struct {
			Terminal string `json:"terminal"`
			Cols     int    `json:"cols"`
			Rows     int    `json:"rows"`
			Observe  bool   `json:"observe"`
		}
		_ = json.Unmarshal(req.Params, &in)
		p.mu.Lock()
		p.nextCh++
		ch := p.nextCh
		screen := p.screen
		cols, rows := 100, 32
		if !in.Observe && in.Cols > 0 && in.Rows > 0 {
			cols, rows = in.Cols, in.Rows
		}
		p.channels[ch] = &attachChan{terminal: in.Terminal, observe: in.Observe, cols: cols, rows: rows}
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{
			"channel":              ch,
			"resize_notifications": true,
			"automatic_input":      true,
			"terminal": map[string]any{
				"address": in.Terminal,
				"state":   "live",
				"cols":    cols,
				"rows":    rows,
			},
		}, "")
		if in.Observe {
			p.writeFrame(ch, frameData, []byte(screen+"\x1b[H\x1b[2K重绘\r\n"))
		} else {
			p.writeFrame(ch, frameData, []byte(fmt.Sprintf("%d %d\n", rows, cols)))
		}
	case "terminal.keys":
		p.mu.Lock()
		p.status = "done"
		p.turn = 2
		p.screen += "\x1b[1mApproved and updated Note.md\x1b[0m\n"
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{"ok": true}, "")
	case "terminal.send":
		var in struct {
			Terminal string `json:"terminal"`
			Text     string `json:"text"`
		}
		_ = json.Unmarshal(req.Params, &in)
		p.mu.Lock()
		if strings.Contains(in.Text, "HOLD_FOR_INTERRUPT") {
			p.status = "working"
			p.screen += "Working on long task...\n"
		} else {
			p.status = "idle"
			p.turn = 4
			p.screen += "Attached reply ok\n"
		}
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{"sent": true}, "")
	case "terminal.interrupt":
		p.mu.Lock()
		p.status = "idle"
		p.turn = 5
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{"ok": true}, "")
	case "terminal.kill":
		var in struct {
			Terminal string `json:"terminal"`
		}
		_ = json.Unmarshal(req.Params, &in)
		p.mu.Lock()
		delete(p.labels, in.Terminal)
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{"ok": true}, "")
	case "events.subscribe":
		p.mu.Lock()
		p.nextCh++
		ch := p.nextCh
		p.mu.Unlock()
		p.reply(req.ID, map[string]any{"channel": ch, "seq": 1, "terminals": []any{}}, "")
	default:
		p.reply(req.ID, nil, "unknown method: "+req.Method)
	}
}

func (p *peer) handleStream(ch uint32, kind uint8, payload []byte) {
	p.mu.Lock()
	ac := p.channels[ch]
	p.mu.Unlock()
	if ac == nil {
		return
	}
	switch kind {
	case frameData:
		if !ac.observe {
			val := strings.TrimRight(string(payload), "\r\n")
			p.writeFrame(ch, frameData, []byte(fmt.Sprintf("received <%s>\n", val)))
		}
	case frameResize:
		if !ac.observe && len(payload) >= 4 {
			cols := int(binary.LittleEndian.Uint16(payload[0:2]))
			rows := int(binary.LittleEndian.Uint16(payload[2:4]))
			ac.cols, ac.rows = cols, rows
			p.writeFrame(ch, frameData, []byte(fmt.Sprintf("%d %d\n", rows, cols)))
		}
	case frameClose:
		p.mu.Lock()
		delete(p.channels, ch)
		p.mu.Unlock()
	case frameCredit, frameFocus:
	}
}

func mapsClone(src map[string]string) map[string]string {
	if len(src) == 0 {
		return map[string]string{}
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
