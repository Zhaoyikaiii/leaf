package leaf

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"leaf.local/app/internal/index"
)

// IndexEvent describes a committed index revision or a failed scan.
type IndexEvent struct {
	Root            string   `json:"root"`
	Revision        uint64   `json:"revision"`
	GraphRevision   int64    `json:"graph_revision"`
	Indexing        bool     `json:"indexing"`
	Paths           []string `json:"paths"`
	PathsIncomplete bool     `json:"paths_incomplete,omitempty"`
	TopologyChanged bool     `json:"topology_changed"`
	Error           string   `json:"error,omitempty"`
}

func (e IndexEvent) frame(name string) string {
	// An indexEvent contains only strings, integers and booleans.
	body, _ := json.Marshal(e)
	return fmt.Sprintf("event: %s\ndata: %s\n\n", name, body)
}

// The caller holds a.mu. A slow reader reconnects and gets a fresh snapshot.
func (a *application) publishIndex(name string, result index.SyncResult, indexing bool) {
	if len(a.subscribers) == 0 && a.desktopEvents == nil {
		return
	}
	const maxPaths = 1024
	event := a.indexEvent(indexing)
	event.TopologyChanged = result.TopologyChanged
	event.PathsIncomplete = result.ExternalChanges || len(result.Paths) > maxPaths
	if len(result.Paths) > 0 {
		event.Paths = result.Paths[:min(len(result.Paths), maxPaths)]
	}
	if a.desktopEvents != nil {
		// The desktop reloads from the latest revision. A slow webview must
		// never stall indexing or leave the final revision undelivered.
		select {
		case a.desktopEvents <- event:
		default:
			select {
			case <-a.desktopEvents:
				event.PathsIncomplete = true
			default:
			}
			a.desktopEvents <- event
		}
	}
	if len(a.subscribers) == 0 {
		return
	}
	frame := event.frame(name)
	for ch := range a.subscribers {
		select {
		case ch <- frame:
		default:
			close(ch)
			delete(a.subscribers, ch)
		}
	}
}

func (a *application) indexEvent(indexing bool) IndexEvent {
	return IndexEvent{
		Root: a.root, Revision: a.revision, GraphRevision: a.graphRevision, Indexing: indexing,
		Paths: []string{}, Error: a.indexErr,
	}
}

func (h *libraryHost) events(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	a := h.current
	h.mu.RUnlock()
	if a == nil {
		apiError(w, http.StatusConflict, errNoLibrary)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	updates := make(chan string, 8)
	a.mu.Lock()
	if a.subscribers == nil {
		a.subscribers = make(map[chan string]struct{})
	}
	a.subscribers[updates] = struct{}{}
	snapshot := a.indexEvent(a.indexing)
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.subscribers, updates)
		a.mu.Unlock()
	}()

	response := http.NewResponseController(w)
	send := func(frame string) error {
		_ = response.SetWriteDeadline(time.Now().Add(5 * time.Second))
		defer response.SetWriteDeadline(time.Time{})
		if _, err := io.WriteString(w, frame); err != nil {
			return err
		}
		return response.Flush()
	}
	if err := send(snapshot.frame("status")); err != nil {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.ctx.Done():
			return
		case update, ok := <-updates:
			if !ok || send(update) != nil {
				return
			}
		case <-heartbeat.C:
			if send(": keepalive\n\n") != nil {
				return
			}
		}
	}
}

// ObserveIndex connects the current vault to the desktop once. Closing or
// switching the vault cancels the worker. Emit runs outside all library locks.
func ObserveIndex(l *Library, emit func(IndexEvent)) {
	h := &l.host
	h.mu.RLock()
	a := h.current
	h.mu.RUnlock()
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.desktopEvents != nil {
		return
	}
	ch := make(chan IndexEvent, 1)
	a.desktopEvents = ch
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case ev := <-ch:
				emit(ev)
			}
		}
	}()
}
