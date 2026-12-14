package acp

import (
	"context"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

const canControlHerdr = true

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

type herdrSize struct {
	Cols uint16
	Rows uint16
}

type herdrObserver struct {
	id      string
	ctx     context.Context
	cancel  context.CancelFunc
	expiry  *time.Timer
	frames  chan HerdrFrame
	err     error // read only after frames closes
	mu      sync.Mutex
	stream  *herdrStream
	control bool
}

func (r HerdrWatchRequest) windowSize() (herdrSize, error) {
	if r.Cols < 2 || r.Cols > 1000 || r.Rows < 1 || r.Rows > 1000 {
		return herdrSize{}, errors.New("Herdr 终端尺寸超出范围")
	}
	return herdrSize{Cols: uint16(r.Cols), Rows: uint16(r.Rows)}, nil
}

// Keep the manager lock out of stream writes. A slow reader must never block a
// close, cancellation or another session's output.
func (w *herdrObserver) handleControl(req HerdrWatchRequest) error {
	w.mu.Lock()
	st := w.stream
	ctl := w.control
	w.mu.Unlock()
	if !ctl || st == nil || w.ctx.Err() != nil {
		return errors.New("当前未接管 Herdr 终端")
	}
	if req.Action == "resize" {
		size, err := req.windowSize()
		if err != nil {
			return err
		}
		return st.Resize(size.Cols, size.Rows)
	}
	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil || len(data) == 0 || len(data) > 32768 {
		return errors.New("Herdr 输入数据无效")
	}
	return st.WriteData(data)
}

func (m *Manager) observeHerdr(w *herdrObserver, terminal string, size *herdrSize) {
	defer close(w.frames)
	c, err := m.herdrClient(w.ctx)
	if err != nil {
		w.err = err
		return
	}
	observe := size == nil
	cols, rows := 0, 0
	if size != nil {
		cols, rows = int(size.Cols), int(size.Rows)
	}
	st, err := c.attachTerminal(w.ctx, terminal, cols, rows, 300, observe)
	if err != nil {
		w.err = err
		return
	}
	defer st.Close()

	w.mu.Lock()
	w.stream = st
	w.control = !observe
	w.mu.Unlock()

	term := st.Terminal()
	initCols, initRows := term.Cols, term.Rows
	if size != nil {
		initCols, initRows = int(size.Cols), int(size.Rows)
		_ = st.Focus(true)
	}
	if initCols <= 0 || initRows <= 0 || initCols > 1000 || initRows > 1000 {
		w.err = errors.New("Herdr 返回的终端尺寸不可用")
		return
	}
	select {
	case w.frames <- HerdrFrame{Cols: initCols, Rows: initRows, CanControl: canControlHerdr}:
	case <-w.ctx.Done():
		return
	}

	for {
		select {
		case <-w.ctx.Done():
			return
		case ev, ok := <-st.Events():
			if !ok || ev.Closed {
				return
			}
			if ev.Cols > 0 && ev.Rows > 0 {
				select {
				case w.frames <- HerdrFrame{Cols: ev.Cols, Rows: ev.Rows, CanControl: canControlHerdr}:
				case <-w.ctx.Done():
					return
				}
			}
			if len(ev.Data) > 0 {
				st.AckCredit(len(ev.Data))
				select {
				case w.frames <- HerdrFrame{Data: base64.StdEncoding.EncodeToString(ev.Data)}:
				case <-w.ctx.Done():
					return
				}
			}
		}
	}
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
		var size *herdrSize
		if req.Control {
			sz, err := req.windowSize()
			if err != nil {
				m.mu.Unlock()
				return HerdrFrame{}, err
			}
			size = &sz
		}
		if w != nil {
			w.expiry.Stop()
			w.cancel()
		}
		viewCtx, cancel := context.WithCancel(s.ctx)
		w = &herdrObserver{id: req.WatchID, ctx: viewCtx, cancel: cancel, frames: make(chan HerdrFrame, 16)}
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
			return HerdrFrame{}, w.handleControl(req)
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
