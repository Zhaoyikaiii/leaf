package acp

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/creack/pty"
)

const canControlHerdr = runtime.GOOS == "darwin" || runtime.GOOS == "linux"

// The terminal belongs to the current session. Never take an arbitrary
// terminal address from a viewer or broadcast screen data on the event bus.
type HerdrWatchRequest struct {
	CardID     string `json:"card_id"`
	Generation uint64 `json:"generation"`
	WatchID    string `json:"watch_id"`
	Action     string `json:"action"`
	Control    bool   `json:"control,omitempty"`
	Cols       int    `json:"cols,omitempty"`
	Rows       int    `json:"rows,omitempty"`
	Data       string `json:"data,omitempty"`
}

type HerdrFrame struct {
	Cols       int    `json:"cols,omitempty"`
	Rows       int    `json:"rows,omitempty"`
	Data       string `json:"data,omitempty"`
	Ended      bool   `json:"ended,omitempty"`
	CanControl bool   `json:"can_control,omitempty"`
}

type herdrObserver struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	expiry *time.Timer
	frames chan HerdrFrame
	err    error // read only after frames closes
	mu     sync.Mutex
	tty    *os.File // only set for an explicit interactive attach
}

// Preserve arbitrary UTF-8 and escape sequences split across pipe reads.
// Backpressure is intentional. Dropping bytes corrupts the terminal state.
func (w *herdrObserver) Write(p []byte) (int, error) {
	select {
	case w.frames <- HerdrFrame{Data: base64.StdEncoding.EncodeToString(p)}:
		return len(p), nil
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
}

func (r HerdrWatchRequest) windowSize() (*pty.Winsize, error) {
	if r.Cols < 2 || r.Cols > 1000 || r.Rows < 1 || r.Rows > 1000 {
		return nil, errors.New("Herdr 终端尺寸超出范围")
	}
	return &pty.Winsize{Cols: uint16(r.Cols), Rows: uint16(r.Rows)}, nil
}

// Keep the manager lock out of PTY writes. A slow reader must never block a
// close, cancellation or another session's output.
func (w *herdrObserver) control(req HerdrWatchRequest) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.tty == nil || w.ctx.Err() != nil {
		return errors.New("当前未接管 Herdr 终端")
	}
	if req.Action == "resize" {
		size, err := req.windowSize()
		if err != nil {
			return err
		}
		return pty.Setsize(w.tty, size)
	}
	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil || len(data) == 0 || len(data) > 32768 {
		return errors.New("Herdr 输入数据无效")
	}
	_, err = w.tty.Write(data)
	return err
}

// Only the local attach client belongs to Leaf. Closing the PTY detaches it
// without interrupting the persistent process managed by Herdr.
func (w *herdrObserver) attach(cmd *exec.Cmd, size *pty.Winsize) error {
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	tty, err := pty.StartWithSize(cmd, size)
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.tty = tty
	w.mu.Unlock()
	w.frames <- HerdrFrame{Cols: int(size.Cols), Rows: int(size.Rows), CanControl: true}
	// A closed slave reports EOF on macOS and EIO on Linux. Use the exit
	// status of hc to distinguish a normal detach from a failed attach.
	_, _ = io.Copy(w, tty)
	w.mu.Lock()
	w.tty = nil
	_ = tty.Close()
	w.mu.Unlock()
	return cmd.Wait()
}

func (m *Manager) observeHerdr(w *herdrObserver, terminal string, size *pty.Winsize) {
	defer close(w.frames)
	pathEnv := enrichedPath(os.Getenv("PATH"))
	bin, ok := findHerdr(pathEnv)
	if !ok {
		w.err = errors.New("未检测到 Herdr (hc)")
		return
	}
	args := []string{"attach"}
	if size == nil {
		args = append(args, "--observe")
	}
	cmd := exec.CommandContext(w.ctx, bin, append(args, "--history", "300", "--", terminal)...)
	cmd.Env = withPath(os.Environ(), pathEnv)
	if size != nil {
		w.err = w.attach(cmd, size)
		return
	}
	snap, err := m.getHerdrTerm(w.ctx, terminal)
	if err != nil {
		w.err = err
		return
	}
	if snap.Cols <= 0 || snap.Rows <= 0 || snap.Cols > 1000 || snap.Rows > 1000 {
		w.err = errors.New("Herdr 返回的终端尺寸不可用")
		return
	}
	w.frames <- HerdrFrame{Cols: snap.Cols, Rows: snap.Rows, CanControl: canControlHerdr}
	cmd.Stdout, cmd.WaitDelay = w, time.Second
	// Keep stdin open for the lifetime of attach, without ever writing to it.
	in, err := cmd.StdinPipe()
	if err != nil {
		w.err = err
		return
	}
	defer in.Close()
	w.err = cmd.Run()
}

func (m *Manager) WatchHerdr(ctx context.Context, req HerdrWatchRequest) (HerdrFrame, error) {
	const idle = 15 * time.Second
	m.mu.Lock()
	s := m.sessions[req.CardID]
	if s == nil || !s.ready || !s.isHerdr() || s.generation != req.Generation || req.WatchID == "" {
		m.mu.Unlock()
		return HerdrFrame{}, errors.New("Herdr 会话已变更，请重新接入")
	}
	w := s.observer
	switch req.Action {
	case "open":
		var size *pty.Winsize
		if req.Control {
			if !canControlHerdr {
				m.mu.Unlock()
				return HerdrFrame{}, errors.New("当前平台不支持接管 Herdr 终端")
			}
			var err error
			size, err = req.windowSize()
			if err != nil {
				m.mu.Unlock()
				return HerdrFrame{}, err
			}
		}
		if w != nil {
			w.expiry.Stop()
			w.cancel()
		}
		viewCtx, cancel := context.WithCancel(s.ctx)
		w = &herdrObserver{id: req.WatchID, ctx: viewCtx, cancel: cancel, frames: make(chan HerdrFrame, 8)}
		w.expiry = time.AfterFunc(idle, cancel)
		s.observer = w
		go m.observeHerdr(w, s.terminal, size)
	case "close":
		if w != nil && w.id == req.WatchID {
			w.expiry.Stop()
			w.cancel()
			s.observer = nil
		}
		m.mu.Unlock()
		return HerdrFrame{Ended: true}, nil
	case "read", "input", "resize":
		if w == nil || w.id != req.WatchID {
			m.mu.Unlock()
			return HerdrFrame{}, errors.New("Herdr 连接已关闭")
		}
		if req.Action != "read" {
			m.mu.Unlock()
			return HerdrFrame{}, w.control(req)
		}
		w.expiry.Reset(idle)
	default:
		m.mu.Unlock()
		return HerdrFrame{}, errors.New("未知的 Herdr 终端操作")
	}
	m.mu.Unlock()

	select {
	case <-ctx.Done():
		return HerdrFrame{}, ctx.Err()
	case <-w.ctx.Done():
		return HerdrFrame{Ended: true}, nil
	case frame, ok := <-w.frames:
		if !ok {
			return HerdrFrame{Ended: true}, w.err
		}
		return frame, nil
	case <-time.After(2 * time.Second):
		return HerdrFrame{}, nil
	}
}
