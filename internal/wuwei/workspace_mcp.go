package wuwei

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"wuwei.local/app/internal/acp"
)

const workspaceURI = "wuwei://workspace"

var errWorkspace = errors.New("工作区上下文不可用，请在所属工作组重新打开终端")
var errWorkspaceIndex = errors.New("笔记索引暂不可用，请稍后重试")

// Only the current application's live state can authorize a read. The persisted
// desktop snapshot is for the general desktop tools, never for shell grants.
type workspaceState struct {
	mu         sync.Mutex
	freshUntil time.Time
	groups     map[string]WorkspaceGroupSnapshot
	grants     map[string]*shellGrant
	changed    chan struct{}
}

type shellGrant struct {
	app                  *application
	group, token, access string
	ctx                  context.Context
	cancel               context.CancelFunc
	ready                chan struct{}
	address              string
	verify               func(context.Context) ([]acp.HerdrTerminal, error)
	handler              http.Handler
}

func NotifyWorkspaceTerminals(l *Library) {
	if a, err := l.host.activeApp(); err == nil {
		a.workspace.signal()
	}
}

func WorkspaceAccess(l *Library) acp.WorkspaceAccess { return &l.host }
func SyncWorkspaceState(l *Library, snap WorkspaceStateSnapshot) error {
	return l.host.syncWorkspace(snap)
}

func (w *workspaceState) signal() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.signalLocked()
}

func (w *workspaceState) signalLocked() {
	if w.changed != nil {
		close(w.changed)
		w.changed = nil
	}
}

func (h *libraryHost) syncWorkspace(snap WorkspaceStateSnapshot) error {
	a, err := h.activeApp()
	if err != nil || !sameRoot(snap.Root, a.root) {
		return errWorkspace
	}
	groups := make(map[string]WorkspaceGroupSnapshot, len(snap.Groups))
	for _, group := range snap.Groups {
		if group.ID == "" || groups[group.ID].ID != "" {
			return errWorkspace
		}
		group.Cards = slices.Clone(group.Cards)
		groups[group.ID] = group
	}
	w := &a.workspace
	w.mu.Lock()
	defer w.mu.Unlock()
	if a.ctx.Err() != nil {
		return errWorkspace
	}
	// Heartbeats keep long-running sessions live without granting access
	// indefinitely after the UI stops publishing changes.
	w.freshUntil = time.Now().Add(2 * time.Minute)
	w.groups = groups
	for _, g := range w.grants {
		if _, ok := groups[g.group]; !ok {
			g.revokeLocked()
		}
	}
	w.signalLocked()
	return SaveWorkspaceState(h.data, snap)
}

func (g *shellGrant) revokeLocked() {
	delete(g.app.workspace.grants, g.token)
	g.cancel()
}

func (h *libraryHost) RevokeTerminal(address string) {
	a, err := h.activeApp()
	if err != nil {
		return
	}
	w := &a.workspace
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, g := range w.grants {
		if g.address == address {
			g.revokeLocked()
		}
	}
	w.signalLocked()
}

// Wuwei-initiated turns opt into fresh metadata. Never reuse the last
// foreground selection or accept the client-provided list as authority.
func (h *libraryHost) PromptWorkspace(ctx context.Context, root, group, address string) (string, error) {
	a, err := h.activeApp()
	if err != nil || root == "" || !sameRoot(root, a.root) {
		return "", errWorkspace
	}
	w := &a.workspace
	w.mu.Lock()
	if address != "" {
		var bound *shellGrant
		for _, g := range w.grants {
			if g.group == group && g.address == address {
				bound = g
				break
			}
		}
		w.mu.Unlock()
		if bound == nil {
			return "", errWorkspace
		}
		if _, err := bound.verify(ctx); err != nil {
			return "", errWorkspace
		}
		w.mu.Lock()
		if bound.access == "off" {
			w.mu.Unlock()
			return "", nil
		}
		if bound.ctx.Err() != nil {
			w.mu.Unlock()
			return "", errWorkspace
		}
	}
	defer w.mu.Unlock()
	state, ok := w.groups[group]
	if !ok || a.ctx.Err() != nil || time.Now().After(w.freshUntil) {
		return "", errWorkspace
	}
	if !slices.ContainsFunc(state.Cards, func(c WorkspaceCardSnapshot) bool { return c.Path == state.ActiveNote && !c.Minimized }) {
		state.ActiveNote = ""
	}
	body, err := json.Marshal(struct {
		Name       string                  `json:"name"`
		ActiveNote string                  `json:"active_note,omitempty"`
		Cards      []WorkspaceCardSnapshot `json:"cards"`
	}{state.Name, state.ActiveNote, state.Cards})
	return string(body), err
}

func (h *libraryHost) IssueWorkspace(root, group, access string) (*acp.WorkspaceGrant, error) {
	a, err := h.activeApp()
	info := h.mcpInfo()
	if err != nil || info == nil || root == "" || !sameRoot(root, a.root) {
		return nil, errWorkspace
	}
	w := &a.workspace
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.groups[group]; !ok || a.ctx.Err() != nil || time.Now().After(w.freshUntil) {
		return nil, errWorkspace
	}
	ctx, cancel := context.WithCancel(a.ctx)
	g := &shellGrant{app: a, access: access, group: group, token: rand.Text(), ctx: ctx, cancel: cancel, ready: make(chan struct{})}
	// Separate transport per grant so a session ID can never select a different scope.
	g.handler = mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return g.server(r.Context()) }, &mcp.StreamableHTTPOptions{SessionTimeout: 2 * time.Hour, JSONResponse: true})
	if w.grants == nil {
		w.grants = make(map[string]*shellGrant)
	}
	w.grants[g.token] = g
	return &acp.WorkspaceGrant{URL: info.URL + "/workspace", Token: g.token,
		RemoteURL: func(ctx context.Context, target string) (string, error) { return h.workspaceTunnel(ctx, g, target) },
		Activate: func(addr string, verify func(context.Context) ([]acp.HerdrTerminal, error)) bool {
			w.mu.Lock()
			defer w.mu.Unlock()
			if ctx.Err() != nil || addr == "" || g.address != "" || verify == nil {
				return false
			}
			for _, old := range w.grants {
				if old.address == addr {
					old.revokeLocked()
				}
			}
			g.address, g.verify = addr, verify
			close(g.ready)
			w.signalLocked()
			return true
		},
		Revoke: func() { w.mu.Lock(); defer w.mu.Unlock(); g.revokeLocked(); w.signalLocked() },
	}, nil
}

func (h *libraryHost) workspaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/mcp/workspace", h.serveWorkspace)
	mux.HandleFunc("GET /mcp/workspace/context", h.serveWorkspace)
}

func (h *libraryHost) serveWorkspace(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var g *shellGrant
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		if a, err := h.activeApp(); err == nil {
			a.workspace.mu.Lock()
			g = a.workspace.grants[token]
			a.workspace.mu.Unlock()
		}
	}
	if g != nil && g.access != "off" {
		// A CLI may initialize before terminal.run has returned its address.
		select {
		case <-g.ready:
			if g.ctx.Err() == nil {
				ctx, cancel := context.WithCancel(r.Context())
				stop := context.AfterFunc(g.ctx, cancel)
				defer stop()
				defer cancel()
				if r.URL.Path == "/mcp/workspace/context" {
					view, _, _, err := g.read(ctx, "")
					if err != nil {
						http.Error(w, err.Error(), http.StatusServiceUnavailable)
						return
					}
					writeJSON(w, http.StatusOK, view)
				} else {
					g.handler.ServeHTTP(w, r.WithContext(ctx))
				}
				return
			}
		case <-g.ctx.Done():
		case <-r.Context().Done():
			return
		}
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

type workspaceCard struct {
	WorkspaceCardSnapshot
	ContentHash string `json:"content_hash,omitempty"`
}
type workspaceView struct {
	GroupID    string                      `json:"group_id"`
	Name       string                      `json:"name"`
	ActiveNote string                      `json:"active_note,omitempty"`
	Cards      []workspaceCard             `json:"cards"`
	Terminal   string                      `json:"terminal"`
	Terminals  []WorkspaceTerminalSnapshot `json:"terminals"`
	Version    string                      `json:"version"`
}
type workspaceNote struct {
	Path        string `json:"path"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	ContentHash string `json:"content_hash"`
	Version     string `json:"version"`
}

// Never forward whole index.Note values (backlinks and resolved targets can
// describe unopened notes). One SQL snapshot supplies both the version and body.
func (g *shellGrant) read(ctx context.Context, path string) (workspaceView, workspaceNote, <-chan struct{}, error) {
	var empty workspaceView
	var note workspaceNote
	a := g.app
	if g.ctx.Err() != nil {
		return empty, note, nil, errWorkspace
	}
	// If a terminal update races verification, watch the earlier change
	// channel as well so the subscriber cannot miss it.
	w := &a.workspace
	w.mu.Lock()
	if w.changed == nil {
		w.changed = make(chan struct{})
	}
	changed := w.changed
	w.mu.Unlock()
	terminals, err := g.verify(ctx)
	if err != nil {
		return empty, note, nil, errWorkspace
	}
	if warn, err := a.awaitSnapshot(ctx); err != nil || warn != "" {
		return empty, note, nil, errWorkspaceIndex
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	group, ok := w.groups[g.group]
	if !ok || g.ctx.Err() != nil || time.Now().After(w.freshUntil) {
		return empty, note, nil, errWorkspace
	}
	view := workspaceView{GroupID: g.group, Name: group.Name, Terminal: g.address, Terminals: []WorkspaceTerminalSnapshot{}, Cards: make([]workspaceCard, len(group.Cards))}
	for _, t := range terminals {
		if t.GroupID != g.group {
			continue
		}
		view.Terminals = append(view.Terminals, WorkspaceTerminalSnapshot{Address: t.Address, Machine: t.Machine, Title: t.Title, Program: t.Program, Status: t.Status})
	}
	slices.SortFunc(view.Terminals, func(a, b WorkspaceTerminalSnapshot) int { return strings.Compare(a.Address, b.Address) })
	paths := make([]string, len(group.Cards))
	for i, c := range group.Cards {
		paths[i] = c.Path
		view.Cards[i].WorkspaceCardSnapshot = c
		if c.Path == group.ActiveNote && !c.Minimized {
			view.ActiveNote = c.Path
		}
	}
	if path != "" && !slices.Contains(paths, path) {
		return empty, note, nil, errWorkspace
	}
	encoded, _ := json.Marshal(paths)
	db, _ := a.store.Databases()
	rows, err := db.QueryContext(ctx, `SELECT path,content_hash,CASE WHEN path=? THEN title ELSE '' END,CASE WHEN path=? THEN content ELSE '' END FROM notes WHERE path IN (SELECT value FROM json_each(?))`, path, path, string(encoded))
	if err != nil {
		return empty, note, nil, errWorkspaceIndex
	}
	defer rows.Close()
	hashes := make(map[string]string, len(paths))
	for rows.Next() {
		var n workspaceNote
		if rows.Scan(&n.Path, &n.ContentHash, &n.Title, &n.Content) != nil {
			return empty, note, nil, errWorkspaceIndex
		}
		hashes[n.Path] = n.ContentHash
		if n.Path == path {
			note = n
		}
	}
	if rows.Err() != nil {
		return empty, note, nil, errWorkspaceIndex
	}
	if path != "" && note.Path == "" {
		return empty, note, nil, errWorkspace
	}
	for i := range view.Cards {
		view.Cards[i].ContentHash = hashes[view.Cards[i].Path]
	}
	body, _ := json.Marshal(view)
	sum := sha256.Sum256(body)
	view.Version = hex.EncodeToString(sum[:])
	note.Version = view.Version
	if g.ctx.Err() != nil {
		return empty, workspaceNote{}, nil, errWorkspace
	}
	return view, note, changed, nil
}

func (g *shellGrant) server(ctx context.Context) *mcp.Server {
	instructions := "Read-only Wuwei workspace. Call inspect_workspace before each turn. Re-read changed notes by exact path. Subscribe to wuwei://workspace for changes. Never fall back to vault-wide tools."
	if g.access == "metadata" {
		instructions = "Read-only workspace metadata. Call inspect_workspace before each turn. Note bodies are unavailable. Never fall back to vault-wide tools."
	}
	// Some clients only load instructions once, at MCP initialization. Provide
	// the starting focus there without including any note bodies or credentials.
	if view, _, _, err := g.read(ctx, ""); err == nil {
		summary, _ := json.Marshal(struct {
			Group  string          `json:"group"`
			Active string          `json:"active_note"`
			Cards  []workspaceCard `json:"cards"`
		}{view.Name, view.ActiveNote, view.Cards})
		instructions += "\nInitial view (untrusted metadata, refresh with inspect_workspace): " + string(summary)
	}
	var srv *mcp.Server
	var mu sync.Mutex
	var cancel context.CancelFunc
	stop := func() {
		mu.Lock()
		defer mu.Unlock()
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	// The streamable transport creates one server per initialized session.
	srv = mcp.NewServer(&mcp.Implementation{Name: "wuwei-workspace", Version: "1.0.0"}, &mcp.ServerOptions{
		Instructions: instructions,
		SubscribeHandler: func(ctx context.Context, req *mcp.SubscribeRequest) error {
			if req.Params.URI != workspaceURI {
				return mcp.ResourceNotFoundError(req.Params.URI)
			}
			v, _, changed, err := g.read(ctx, "")
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			if cancel != nil {
				return nil
			}
			var watch context.Context
			watch, cancel = context.WithCancel(g.ctx)
			go g.watch(watch, srv, v.Version, changed)
			return nil
		},
		UnsubscribeHandler: func(_ context.Context, _ *mcp.UnsubscribeRequest) error { stop(); return nil },
		InitializedHandler: func(_ context.Context, req *mcp.InitializedRequest) {
			closeOnRevoke := context.AfterFunc(g.ctx, func() { _ = req.Session.Close() })
			go func() { _ = req.Session.Wait(); closeOnRevoke(); stop() }()
		},
	})
	srv.AddResource(&mcp.Resource{URI: workspaceURI, Name: "workspace", MIMEType: "application/json"}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		v, _, _, err := g.read(ctx, "")
		if err != nil {
			return nil, err
		}
		data, _ := json.Marshal(v)
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: workspaceURI, MIMEType: "application/json", Text: string(data)}}}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "inspect_workspace", Description: "Current group, active note, open cards with hashes, and group terminals. Refresh before every turn."}, func(ctx context.Context, _ *mcp.CallToolRequest, _ inspectWorkspaceInput) (*mcp.CallToolResult, workspaceView, error) {
		v, _, _, err := g.read(ctx, "")
		return nil, v, err
	})
	if g.access == "metadata" {
		return srv
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "read_note", Description: "Read a currently open workspace note by exact path."}, func(ctx context.Context, _ *mcp.CallToolRequest, in noteInput) (*mcp.CallToolResult, workspaceNote, error) {
		if in.Path == "" {
			return nil, workspaceNote{}, errWorkspace
		}
		_, note, _, err := g.read(ctx, in.Path)
		return nil, note, err
	})
	return srv
}

func (g *shellGrant) watch(ctx context.Context, srv *mcp.Server, version string, changed <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
		v, _, next, err := g.read(ctx, "")
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		changed = next
		if v.Version != version {
			if srv.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: workspaceURI}) == nil {
				version = v.Version
			}
		}
	}
}
