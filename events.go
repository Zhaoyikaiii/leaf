package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"leaf.local/app/internal/index"
)

type indexEvent struct {
	Root            string   `json:"root"`
	Revision        uint64   `json:"revision"`
	GraphRevision   int64    `json:"graph_revision"`
	Indexing        bool     `json:"indexing"`
	Paths           []string `json:"paths"`
	PathsIncomplete bool     `json:"paths_incomplete,omitempty"`
	TopologyChanged bool     `json:"topology_changed"`
	Error           string   `json:"error,omitempty"`
}

type indexUpdate struct {
	name string
	data indexEvent
}

// The caller holds a.mu. A slow reader reconnects and gets a fresh snapshot.
func (a *application) publishIndex(name string, result index.SyncResult, indexing bool) {
	if len(a.subscribers) == 0 {
		return
	}
	const maxPaths = 1024
	event := a.indexEvent(indexing)
	event.TopologyChanged = result.TopologyChanged
	event.PathsIncomplete = result.ExternalChanges || len(result.Paths) > maxPaths
	if len(result.Paths) > 0 {
		event.Paths = slices.Clone(result.Paths[:min(len(result.Paths), maxPaths)])
	}
	for ch := range a.subscribers {
		select {
		case ch <- indexUpdate{name, event}:
		default:
			close(ch)
			delete(a.subscribers, ch)
		}
	}
}

func (a *application) indexEvent(indexing bool) indexEvent {
	return indexEvent{
		Root: a.root, Revision: a.revision, GraphRevision: a.graphRevision, Indexing: indexing,
		Paths: []string{}, Error: a.indexErr,
	}
}

func (h *libraryHost) events(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	a := h.current
	h.mu.RUnlock()
	if a == nil {
		apiError(w, http.StatusConflict, errors.New("请先打开一个 Markdown 文件夹"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	updates := make(chan indexUpdate, 8)
	a.mu.Lock()
	if a.subscribers == nil {
		a.subscribers = make(map[chan indexUpdate]struct{})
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
		if _, err := fmt.Fprint(w, frame); err != nil {
			return err
		}
		return response.Flush()
	}
	sendUpdate := func(update indexUpdate) error {
		body, err := json.Marshal(update.data)
		if err != nil {
			return err
		}
		return send(fmt.Sprintf("event: %s\ndata: %s\n\n", update.name, body))
	}
	if err := sendUpdate(indexUpdate{"status", snapshot}); err != nil {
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
			if !ok || sendUpdate(update) != nil {
				return
			}
		case <-heartbeat.C:
			if send(": keepalive\n\n") != nil {
				return
			}
		}
	}
}
