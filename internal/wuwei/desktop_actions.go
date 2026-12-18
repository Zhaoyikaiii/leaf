package wuwei

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fsnotify/fsnotify"
	"wuwei.local/app/internal/acp"
	"wuwei.local/app/internal/index"
)

const (
	desktopActionsDir = "desktop-actions"
	desktopStateFile  = "desktop-state.json"
)

type WorkspaceHop struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type WorkspaceGroupAction struct {
	Root          string         `json:"root"`
	Action        string         `json:"action"`
	Name          string         `json:"name,omitempty"`
	NewName       string         `json:"new_name,omitempty"`
	Color         *int           `json:"color,omitempty"`
	Focus         string         `json:"focus,omitempty"`
	Paths         []string       `json:"paths,omitempty"`
	Hops          []WorkspaceHop `json:"hops,omitempty"`
	Replace       bool           `json:"replace,omitempty"`
	IncludePinned bool           `json:"include_pinned,omitempty"`
}

type WorkspaceCardSnapshot struct {
	Path      string `json:"path"`
	Pinned    bool   `json:"pinned,omitempty"`
	Minimized bool   `json:"minimized,omitempty"`
}

type WorkspaceGroupSnapshot struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	Color      int                     `json:"color"`
	Selected   bool                    `json:"selected"`
	ActiveNote string                  `json:"active_note,omitempty"`
	Cards      []WorkspaceCardSnapshot `json:"cards"`
}

type WorkspaceTerminalSnapshot struct {
	Address string `json:"address"`
	Machine string `json:"machine,omitempty"`
	Title   string `json:"title,omitempty"`
	Program string `json:"program,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
	Status  string `json:"status,omitempty"`
}

type WorkspaceStateSnapshot struct {
	Available     bool                        `json:"available"`
	Root          string                      `json:"root"`
	SelectedGroup string                      `json:"selected_group,omitempty"`
	UpdatedAt     string                      `json:"updated_at,omitempty"`
	Groups        []WorkspaceGroupSnapshot    `json:"groups"`
	Machines      []acp.HerdrMachine          `json:"machines,omitempty"`
	Terminals     []WorkspaceTerminalSnapshot `json:"terminals,omitempty"`
}

type inspectWorkspaceInput struct{}

type manageWorkspaceGroupInput struct {
	Action        string   `json:"action,omitempty" jsonschema:"Action to perform: open (default), select, close_notes, close_unpinned, rename, or delete."`
	Name          string   `json:"name,omitempty" jsonschema:"Target workspace group name (1-32 characters). Optional for close_notes/close_unpinned to target the currently selected group."`
	NewName       string   `json:"new_name,omitempty" jsonschema:"New group name when action is rename (1-32 characters)."`
	Focus         string   `json:"focus,omitempty" jsonschema:"Primary vault-relative Markdown note path to focus (action=open). Defaults to paths[0]."`
	Paths         []string `json:"paths,omitempty" jsonschema:"Explicit vault-relative Markdown note paths to open (action=open) or close (action=close_notes)."`
	ExpandHops    *int     `json:"expand_hops,omitempty" jsonschema:"Graph hops to auto-expand around focus when action=open (0-2, default 1). Set 0 to open only explicit paths."`
	MaxNotes      int      `json:"max_notes,omitempty" jsonschema:"Maximum number of notes to open when action=open (1-12, default 6)."`
	Color         *int     `json:"color,omitempty" jsonschema:"Optional group color index (0-5) for open or rename."`
	Replace       bool     `json:"replace,omitempty" jsonschema:"When action=open on an existing group, replace existing unpinned cards instead of appending."`
	IncludePinned bool     `json:"include_pinned,omitempty" jsonschema:"When action=open with replace=true, also replace pinned cards."`
}

func canonicalRoot(p string) string {
	p = filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return p
}

func sameRoot(a, b string) bool {
	a, b = canonicalRoot(a), canonicalRoot(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func rootKey(p string) string {
	p = canonicalRoot(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

func normalizeNotePath(p string) string {
	p = strings.TrimSpace(filepath.ToSlash(p))
	return strings.TrimPrefix(p, "/")
}

func validGroupName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 32
}

func inspectWorkspace(a *application, _ context.Context, _ inspectWorkspaceInput) (WorkspaceStateSnapshot, error) {
	return ReadWorkspaceState(a.dataDir, a.root)
}

func manageWorkspaceGroup(a *application, ctx context.Context, req manageWorkspaceGroupInput) (WorkspaceGroupAction, error) {
	action := cmp.Or(strings.TrimSpace(req.Action), "open")
	name := strings.TrimSpace(req.Name)
	if req.Color != nil && (*req.Color < 0 || *req.Color > 5) {
		return WorkspaceGroupAction{}, errors.New("color must be between 0 and 5")
	}

	var act WorkspaceGroupAction
	switch action {
	case "open":
		if err := a.awaitIndex(ctx); err != nil {
			return WorkspaceGroupAction{}, err
		}
		if !validGroupName(name) {
			return WorkspaceGroupAction{}, errors.New("name must be 1-32 characters")
		}
		var err error
		act, err = buildOpenGroupAction(a, ctx, name, req)
		if err != nil {
			return WorkspaceGroupAction{}, err
		}
	case "select", "delete":
		if !validGroupName(name) {
			return WorkspaceGroupAction{}, errors.New("name must be 1-32 characters")
		}
		act = WorkspaceGroupAction{Root: a.root, Action: action, Name: name}
	case "rename":
		newName := strings.TrimSpace(req.NewName)
		if !validGroupName(name) || !validGroupName(newName) {
			return WorkspaceGroupAction{}, errors.New("name and new_name must be 1-32 characters")
		}
		act = WorkspaceGroupAction{Root: a.root, Action: action, Name: name, NewName: newName, Color: req.Color}
	case "close_unpinned":
		if name != "" && !validGroupName(name) {
			return WorkspaceGroupAction{}, errors.New("name must be 1-32 characters")
		}
		act = WorkspaceGroupAction{Root: a.root, Action: action, Name: name}
	case "close_notes":
		if name != "" && !validGroupName(name) {
			return WorkspaceGroupAction{}, errors.New("name must be 1-32 characters")
		}
		paths := dedupeNotePaths(req.Paths)
		if len(paths) == 0 {
			return WorkspaceGroupAction{}, errors.New("close_notes requires at least one path")
		}
		act = WorkspaceGroupAction{Root: a.root, Action: action, Name: name, Paths: paths}
	default:
		return WorkspaceGroupAction{}, fmt.Errorf("unsupported action %q (expected open, select, close_notes, close_unpinned, rename, or delete)", action)
	}

	if a.dataDir != "" {
		if err := enqueueWorkspaceAction(a.dataDir, act); err != nil {
			return WorkspaceGroupAction{}, err
		}
	}
	return act, nil
}

func dedupeNotePaths(raw []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(raw))
	for _, r := range raw {
		p := normalizeNotePath(r)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func buildOpenGroupAction(a *application, ctx context.Context, name string, req manageWorkspaceGroupInput) (WorkspaceGroupAction, error) {
	expandHops := 1
	if req.ExpandHops != nil {
		expandHops = *req.ExpandHops
	}
	if expandHops < 0 || expandHops > 2 {
		return WorkspaceGroupAction{}, errors.New("expand_hops must be between 0 and 2")
	}
	maxNotes := cmp.Or(req.MaxNotes, 6)
	if maxNotes < 1 || maxNotes > 12 {
		return WorkspaceGroupAction{}, errors.New("max_notes must be between 1 and 12")
	}

	var explicit []string
	seen := make(map[string]struct{}, maxNotes)
	addPath := func(raw string) (string, error) {
		p := normalizeNotePath(raw)
		if p == "" {
			return "", nil
		}
		if _, ok := seen[p]; ok {
			return p, nil
		}
		if _, err := a.store.Note(ctx, p); err != nil {
			return "", fmt.Errorf("note %q: %w", p, err)
		}
		seen[p] = struct{}{}
		explicit = append(explicit, p)
		return p, nil
	}
	focus, err := addPath(req.Focus)
	if err != nil {
		return WorkspaceGroupAction{}, err
	}
	for _, p := range req.Paths {
		added, err := addPath(p)
		if err != nil {
			return WorkspaceGroupAction{}, err
		}
		if focus == "" && added != "" {
			focus = added
		}
	}
	if focus == "" {
		return WorkspaceGroupAction{}, errors.New("focus or at least one path is required")
	}

	selected := slices.Clone(explicit)
	if len(selected) > maxNotes {
		selected = selected[:maxNotes]
		seen = make(map[string]struct{}, len(selected))
		for _, p := range selected {
			seen[p] = struct{}{}
		}
	}

	graphHops := max(1, expandHops)
	sub, err := a.store.InspectGraph(ctx, index.GraphRequest{Center: focus, Hops: graphHops, Limit: 200})
	if err != nil {
		return WorkspaceGroupAction{}, err
	}
	if expandHops > 0 && len(selected) < maxNotes {
		for _, candidate := range rankRelatedNotes(focus, sub) {
			if len(selected) >= maxNotes {
				break
			}
			if _, ok := seen[candidate]; ok {
				continue
			}
			seen[candidate] = struct{}{}
			selected = append(selected, candidate)
		}
	}

	hopSeen := make(map[WorkspaceHop]struct{}, len(sub.Edges))
	var hops []WorkspaceHop
	for _, e := range sub.Edges {
		if e.Source == e.Target {
			continue
		}
		if _, ok := seen[e.Source]; !ok {
			continue
		}
		if _, ok := seen[e.Target]; !ok {
			continue
		}
		hop := WorkspaceHop{From: e.Source, To: e.Target}
		if _, dup := hopSeen[hop]; dup {
			continue
		}
		hopSeen[hop] = struct{}{}
		hops = append(hops, hop)
	}

	return WorkspaceGroupAction{
		Root:          a.root,
		Action:        "open",
		Name:          name,
		Color:         req.Color,
		Focus:         focus,
		Paths:         selected,
		Hops:          hops,
		Replace:       req.Replace,
		IncludePinned: req.IncludePinned,
	}, nil
}

// rankRelatedNotes orders graph neighbors around focus by hop distance and relation priority:
// direct hierarchy/outgoing links first, then direct incoming links, then deeper hops.
func rankRelatedNotes(focus string, g index.Graph) []string {
	type neighbor struct {
		path     string
		priority int
	}
	adj := make(map[string][]neighbor, len(g.Nodes))
	for _, e := range g.Edges {
		if e.Source == e.Target {
			continue
		}
		outPri := 2
		if e.IsHierarchy || e.Relation == "belongs_to" || e.Relation == "parent" {
			outPri = 1
		}
		inPri := 3
		if e.IsHierarchy || e.Relation == "belongs_to" || e.Relation == "parent" {
			inPri = 2
		}
		adj[e.Source] = append(adj[e.Source], neighbor{path: e.Target, priority: outPri})
		adj[e.Target] = append(adj[e.Target], neighbor{path: e.Source, priority: inPri})
	}
	for k := range adj {
		slices.SortFunc(adj[k], func(a, b neighbor) int {
			if c := cmp.Compare(a.priority, b.priority); c != 0 {
				return c
			}
			return cmp.Compare(a.path, b.path)
		})
	}
	visited := map[string]bool{focus: true}
	queue := []string{focus}
	var ordered []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, n := range adj[cur] {
			if visited[n.path] {
				continue
			}
			visited[n.path] = true
			ordered = append(ordered, n.path)
			queue = append(queue, n.path)
		}
	}
	return ordered
}

func SaveWorkspaceState(dataDir string, snap WorkspaceStateSnapshot) error {
	if dataDir == "" || snap.Root == "" {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	full := filepath.Join(dataDir, desktopStateFile)
	stateMap := map[string]WorkspaceStateSnapshot{}
	if raw, err := os.ReadFile(full); err == nil {
		_ = json.Unmarshal(raw, &stateMap)
	}
	snap.Available = true
	snap.Root = canonicalRoot(snap.Root)
	snap.UpdatedAt = time.Now().Format(time.RFC3339)
	if snap.Groups == nil {
		snap.Groups = []WorkspaceGroupSnapshot{}
	}
	stateMap[rootKey(snap.Root)] = snap
	data, err := json.Marshal(stateMap)
	if err != nil {
		return err
	}
	tmp := full + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func ReadWorkspaceState(dataDir, root string) (WorkspaceStateSnapshot, error) {
	empty := WorkspaceStateSnapshot{Available: false, Root: root, Groups: []WorkspaceGroupSnapshot{}}
	if dataDir == "" || root == "" {
		return empty, nil
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, desktopStateFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return empty, nil
		}
		return empty, err
	}
	stateMap := map[string]WorkspaceStateSnapshot{}
	if err := json.Unmarshal(raw, &stateMap); err != nil {
		return empty, nil
	}
	snap, ok := stateMap[rootKey(root)]
	if !ok {
		return empty, nil
	}
	if snap.Groups == nil {
		snap.Groups = []WorkspaceGroupSnapshot{}
	}
	return snap, nil
}

func enqueueWorkspaceAction(dataDir string, act WorkspaceGroupAction) error {
	dir := filepath.Join(dataDir, desktopActionsDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(act)
	if err != nil {
		return err
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	name := fmt.Sprintf("%020d-%s.json", time.Now().UnixNano(), hex.EncodeToString(rnd[:]))
	tmp := filepath.Join(dataDir, "."+name+".tmp")
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func DrainWorkspaceActions(dataDir, root string) ([]WorkspaceGroupAction, error) {
	if dataDir == "" || root == "" {
		return nil, nil
	}
	dir := filepath.Join(dataDir, desktopActionsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var actions []WorkspaceGroupAction
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		full := filepath.Join(dir, name)
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		var act WorkspaceGroupAction
		if err := json.Unmarshal(raw, &act); err != nil {
			_ = os.Remove(full)
			continue
		}
		if !sameRoot(act.Root, root) {
			continue
		}
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		actions = append(actions, act)
	}
	return actions, nil
}

func WatchWorkspaceActions(ctx context.Context, dataDir string, onEvent func()) error {
	dir := filepath.Join(dataDir, desktopActionsDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	if err := watcher.Add(dir); err != nil {
		_ = watcher.Close()
		return err
	}
	go func() {
		defer watcher.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-watcher.Events:
				if !ok {
					return
				}
				if !ev.Has(fsnotify.Remove) {
					onEvent()
				}
			case _, ok := <-watcher.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	return nil
}
