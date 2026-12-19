package index

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	ViewsFilename       = ".wuwei/views.yaml"
	LegacyViewsFilename = ".leaf/views.yaml"
)

type ViewRule struct {
	Name              string         `yaml:"name" json:"name"`
	Description       string         `yaml:"description,omitempty" json:"description,omitempty"`
	Anchor            string         `yaml:"anchor,omitempty" json:"anchor,omitempty"`
	Direction         string         `yaml:"direction,omitempty" json:"direction,omitempty"`
	Relation          string         `yaml:"relation,omitempty" json:"relation,omitempty"`
	TreeScope         string         `yaml:"tree_scope,omitempty" json:"tree_scope,omitempty"`
	MaxDepth          int            `yaml:"max_depth,omitempty" json:"max_depth,omitempty"`
	Entity            string         `yaml:"entity,omitempty" json:"entity,omitempty"`
	Folder            string         `yaml:"folder,omitempty" json:"folder,omitempty"`
	Tags              []string       `yaml:"tags,omitempty" json:"tags,omitempty"`
	Where             map[string]any `yaml:"where,omitempty" json:"where,omitempty"`
	Query             string         `yaml:"q,omitempty" json:"q,omitempty"`
	IncludeSuperseded bool           `yaml:"include_superseded,omitempty" json:"include_superseded,omitempty"`
	Ancestors         bool           `yaml:"ancestors,omitempty" json:"ancestors,omitempty"`
}
type ViewRequest struct {
	Name       string `json:"name"`
	ActiveNote string `json:"active_note,omitempty"`
	RecentDays int    `json:"recent_days,omitempty"`
}
type viewsFile struct {
	Views []ViewRule `yaml:"views"`
}
type Workspace struct {
	Views      []ViewRule          `json:"views"`
	ViewsError string              `json:"views_error,omitempty"`
	Schema     string              `json:"schema"`
	Folders    []string            `json:"folders"`
	Tags       []string            `json:"tags"`
	Relations  []string            `json:"relations"`
	Aliases    map[string][]string `json:"aliases"`
}

func ValidateViews(root string) error { _, err := loadViews(root); return err }
func loadViews(root string) ([]ViewRule, error) {
	return withVault(root, func(dir *os.Root, rules *Schema) ([]ViewRule, error) {
		v, err := rules.readViews(dir)
		return v, iff(err != nil, fmt.Errorf("%s: %w", ViewsFilename, err), nil)
	})
}
func (req *QueryRequest) applyView(root, activeNote string) error {
	views, err := loadViews(root)
	if err != nil {
		return invalid("%v", err)
	}
	name := strings.TrimSpace(req.View)
	i := slices.IndexFunc(views, func(v ViewRule) bool { return v.Name == name })
	if i < 0 {
		return invalid("unknown shared view %q in %s", name, ViewsFilename)
	}
	v := views[i]
	if v.Anchor == "" && (v.Direction != "" || v.Relation != "" || v.TreeScope != "" || (v.MaxDepth > 0 && v.Folder == "")) {
		v.Anchor = activeNote
	}
	if req.Q != "" || req.Mode != "" || req.Regex || req.IncludeSuperseded || len(req.IncludeEntities)+len(req.ExcludeEntities)+len(req.Tags)+len(req.Where) != 0 {
		return invalid("view accepts only scope, limit and enrich alongside its name")
	}
	req.Mode, req.Q, req.Where, req.Tags, req.IncludeSuperseded = iff(v.Query != "", "keyword", "graph_only"), v.Query, v.Where, v.Tags, v.IncludeSuperseded
	if v.Entity != "" {
		req.IncludeEntities = []string{v.Entity}
	}
	req.Enrich.Ancestors = req.Enrich.Ancestors || v.Ancestors
	sp := &req.Scope
	if (v.Anchor != "" && len(sp.Anchors) != 0) || (v.Folder != "" && sp.Folder != "") || (v.MaxDepth != 0 && sp.MaxDepth != 0) ||
		(v.TreeScope != "" && sp.TreeScope != "") || (v.Direction != "" && sp.Direction != "") || (v.Relation != "" && len(sp.IncludeRelations) != 0) {
		return invalid("scope conflicts with shared view %q", name)
	}
	if v.Anchor != "" {
		sp.Anchors = []string{v.Anchor}
	}
	sp.Folder, sp.MaxDepth, sp.TreeScope, sp.Direction = cmp.Or(v.Folder, sp.Folder), cmp.Or(v.MaxDepth, sp.MaxDepth), cmp.Or(v.TreeScope, sp.TreeScope), cmp.Or(ScopeDirection(v.Direction), sp.Direction)
	if v.Relation != "" {
		sp.IncludeRelations, sp.Direction = []string{v.Relation}, cmp.Or(sp.Direction, ScopeOutgoing)
	}
	if len(sp.Anchors) != 0 {
		sp.Direction = cmp.Or(sp.Direction, ScopeDescendants)
	} else if sp.MaxDepth > 0 && sp.Folder == "" {
		return invalid("view %q requires scope.anchors", name)
	}
	return nil
}
func (s *Store) ViewPaths(ctx context.Context, root string, view ViewRequest) ([]string, error) {
	if view.RecentDays != 0 && view.RecentDays != 3 && view.RecentDays != 7 {
		return nil, invalid("recent_days must be 0, 3 or 7")
	}
	req := QueryRequest{View: view.Name}
	if err := cmp.Or(req.applyView(root, view.ActiveNote), req.normalize()); err != nil {
		return nil, err
	}
	req.Enrich.Ancestors, req.Limit = false, math.MaxInt
	g, err := s.ensureFresh(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.candidates(ctx, g, req)
	if err != nil {
		return nil, err
	}
	var paths []string
	if req.Mode == "keyword" {
		hits, err := s.keywordCandidates(ctx, g, req.Q, req.Limit, &c)
		if err != nil {
			return nil, err
		}
		paths = mapSlice(hits, func(h Hit) string { return h.Path })
	} else {
		paths = mapSlice(c.items, func(it QueryItem) string { return it.Path })
	}
	if view.RecentDays > 0 && len(paths) > 0 {
		return recentViewPaths(ctx, root, paths, view.RecentDays, time.Now())
	}
	return paths, nil
}
func (s *Schema) workspaceViews(dir *os.Root) ([]ViewRule, string) {
	views, err := s.readViews(dir)
	return iff(err != nil, []ViewRule{}, views), iff(err != nil, fmt.Sprintf("%s: %v", ViewsFilename, err), "")
}
func (s *Schema) readViews(dir *os.Root) ([]ViewRule, error) {
	views, err := readViewsFile(dir)
	if err != nil {
		return nil, err
	}
	return views, s.compileViews(views)
}

// Shared views live in ViewsFilename, with read fallback to LegacyViewsFilename. Never rewrite schema.yaml on first save.
func readViewsFile(dir *os.Root) ([]ViewRule, error) {
	name := ViewsFilename
	stat, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		name = LegacyViewsFilename
		stat, err = dir.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return []ViewRule{}, nil
		}
	}
	if err != nil || !stat.Mode().IsRegular() {
		return nil, cmp.Or(err, errors.New("expected a regular file"))
	}
	raw, err := dir.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var doc viewsFile
	if err := decodeSingleYAML("", raw, &doc); err != nil || doc.Views == nil {
		return []ViewRule{}, err
	}
	return doc.Views, nil
}

func (s *Store) SaveSharedView(root string, view ViewRule) ([]ViewRule, error) {
	return s.editSharedView(root, view.Name, &view)
}

func (s *Store) DeleteSharedView(root, name string) ([]ViewRule, error) {
	return s.editSharedView(root, name, nil)
}

func (s *Store) editSharedView(root, name string, replacement *ViewRule) ([]ViewRule, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: shared view name is required", ErrInvalidEdit)
	}
	// Serialize the entire read-modify-write so concurrent requests keep each other's views.
	s.viewsMu.Lock()
	defer s.viewsMu.Unlock()
	return withVault(root, func(dir *os.Root, rules *Schema) ([]ViewRule, error) {
		views, err := readViewsFile(dir)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidEdit, ViewsFilename, err)
		}
		i := slices.IndexFunc(views, func(v ViewRule) bool { return strings.TrimSpace(v.Name) == name })
		switch {
		case replacement == nil:
			if i < 0 {
				return nil, fmt.Errorf("%w: shared view %q not found in %s", ErrInvalidEdit, name, ViewsFilename)
			}
			views = slices.Delete(views, i, i+1)
		case i < 0:
			views = append(views, *replacement)
		default:
			views[i] = *replacement
		}
		if err := rules.compileViews(views); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalidEdit, ViewsFilename, err)
		}
		raw, err := yaml.Marshal(viewsFile{Views: views})
		if err != nil {
			return nil, err
		}
		if err := dir.MkdirAll(".wuwei", 0o755); err != nil {
			return nil, err
		}
		tmp, err := stageNote(dir, ViewsFilename, string(raw), 0o644)
		if err != nil {
			return nil, err
		}
		defer dir.Remove(tmp)
		if err := dir.Rename(tmp, ViewsFilename); err != nil {
			return nil, err
		}
		return views, nil
	})
}

func viewValue(rule PropertyRule, v any) any {
	if t, ok := v.(time.Time); ok {
		return t.Format(iff(rule.Type == "date", time.DateOnly, time.RFC3339Nano))
	}
	return v
}
func (s *Schema) compileViews(views []ViewRule) error {
	seen := make(map[string]bool, len(views))
	for i := range views {
		v := &views[i]
		v.Name, v.Description, v.Query = strings.TrimSpace(v.Name), strings.TrimSpace(v.Description), strings.TrimSpace(v.Query)
		v.Anchor, v.TreeScope, v.Folder = strings.TrimPrefix(strings.TrimSpace(v.Anchor), "/"), strings.TrimSpace(v.TreeScope), strings.Trim(strings.TrimSpace(v.Folder), "/")
		v.Direction, v.Relation, v.Entity = normalizeKey(v.Direction), normalizeKey(v.Relation), normalizeKey(v.Entity)
		if v.Name == "" || seen[v.Name] {
			return fmt.Errorf("empty or duplicate view name %q", v.Name)
		}
		seen[v.Name] = true
		if v.Direction != "" && !slices.Contains([]string{"self", "ancestors", "descendants", "siblings", "outgoing", "incoming", "neighbors"}, v.Direction) {
			return fmt.Errorf("view %q: unknown direction %q", v.Name, v.Direction)
		}
		if v.Folder != "" && (len(s.folders) == 0 || !validFolder(v.Folder)) {
			return fmt.Errorf("view %q: invalid or disabled folder %q", v.Name, v.Folder)
		}
		if v.MaxDepth < 0 {
			return fmt.Errorf("view %q: max_depth must be non-negative", v.Name)
		}
		if v.Entity != "" && !slices.Contains(s.entityNames, v.Entity) {
			return fmt.Errorf("view %q: unknown entity %q", v.Name, v.Entity)
		}
		if len(v.Tags) > 0 {
			v.Tags = mapSlice(v.Tags, func(t string) string { return strings.TrimPrefix(strings.TrimSpace(t), "#") })
		}
		if len(v.Where) > 0 {
			norm := make(map[string]any, len(v.Where))
			for rawKey, cond := range v.Where {
				key := normalizeKey(rawKey)
				if _, dup := norm[key]; dup {
					return fmt.Errorf("view %q: duplicate where property %q", v.Name, key)
				}
				if opMap, ok := cond.(map[string]any); ok {
					ops := make(map[string]any, len(opMap))
					for op, val := range opMap {
						op = normalizeKey(op)
						if _, dup := ops[op]; dup {
							return fmt.Errorf("view %q: duplicate comparison %q", v.Name, op)
						}
						ops[op] = viewValue(s.queryProperties[key], val)
					}
					norm[key] = ops
				} else {
					norm[key] = viewValue(s.queryProperties[key], cond)
				}
			}
			if _, err := propertyPredicates(s.queryProperties, norm); err != nil {
				return fmt.Errorf("view %q: %w", v.Name, err)
			}
			v.Where = norm
		}
	}
	return nil
}

type gitCommitKey struct {
	root, head                      string
	headMtime, indexMtime, sinceSec int64
}
type gitCommitEntry struct {
	cachedAt time.Time
	clean    map[string]bool
}

var (
	gitCacheMu sync.RWMutex
	gitCache   = map[gitCommitKey]gitCommitEntry{}
)

func gitStateKey(root string, since time.Time) (gitCommitKey, bool) {
	gitDir := filepath.Join(root, ".git")
	if info, err := os.Stat(gitDir); err != nil {
		return gitCommitKey{}, false
	} else if !info.IsDir() {
		raw, err := os.ReadFile(gitDir)
		if err != nil {
			return gitCommitKey{}, false
		}
		if rel, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:"); ok {
			p := strings.TrimSpace(rel)
			gitDir = iff(filepath.IsAbs(p), p, filepath.Join(root, p))
		}
	}
	headInfo, err := os.Stat(filepath.Join(gitDir, "HEAD"))
	headBytes, rErr := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil || rErr != nil {
		return gitCommitKey{}, false
	}
	headVal, headMt := strings.TrimSpace(string(headBytes)), headInfo.ModTime().UnixNano()
	if ref, ok := strings.CutPrefix(headVal, "ref:"); ok {
		if refBytes, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(strings.TrimSpace(ref)))); err == nil {
			headVal = strings.TrimSpace(string(refBytes))
		} else if packed, err := os.Stat(filepath.Join(gitDir, "packed-refs")); err == nil {
			headMt ^= packed.ModTime().UnixNano()
		}
	}
	var idxMt int64
	if idx, err := os.Stat(filepath.Join(gitDir, "index")); err == nil {
		idxMt = idx.ModTime().UnixNano()
	}
	return gitCommitKey{root, headVal, headMt, idxMt, since.Unix()}, true
}
func recentViewPaths(ctx context.Context, root string, paths []string, days int, now time.Time) ([]string, error) {
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, 1-days)
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var committed map[string]bool
	var cachedAt time.Time
	if _, err := dir.Lstat(".git"); err == nil {
		committed, cachedAt = recentCommits(ctx, root, since, now)
	}
	matches := paths[:0]
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		recent, clean := committed[p]
		if !clean || !cachedAt.IsZero() {
			info, err := dir.Stat(p)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !clean || !info.ModTime().Before(cachedAt) {
				recent = !info.ModTime().Before(since) && !info.ModTime().After(now)
			}
		}
		if recent {
			matches = append(matches, p)
		}
	}
	return matches, nil
}
func recentCommits(ctx context.Context, root string, since, now time.Time) (map[string]bool, time.Time) {
	key, hasKey := gitStateKey(root, since)
	if hasKey {
		gitCacheMu.RLock()
		e, ok := gitCache[key]
		gitCacheMu.RUnlock()
		if ok {
			return e.clean, e.cachedAt
		}
	}
	stamp := time.Now()
	git := func(args ...string) ([]string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)...)
		cmd.Dir, cmd.Env = root, append(cmd.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
		out, err := cmd.Output()
		return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), err
	}
	tracked, e1 := git("ls-files", "--cached", "-z")
	changes, e2 := git("log", "--reverse", "--format=", "--name-status", "-z", "--find-renames=100%", "--diff-filter=AMRT", fmt.Sprintf("--since=@%d", since.Unix()), fmt.Sprintf("--until=@%d", now.Unix()), "HEAD", "--", ".")
	dirty, e3 := git("diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", "HEAD", "--", ".")
	if cmp.Or(e1, e2, e3) != nil {
		return nil, time.Time{}
	}
	recent := map[string]bool{}
	for len(changes) >= 2 {
		st, p := changes[0], changes[1]
		changes = changes[2:]
		if st == "R100" && len(changes) > 0 {
			recent[changes[0]] = recent[p]
			delete(recent, p)
			changes = changes[1:]
		} else {
			recent[p] = true
		}
	}
	clean := make(map[string]bool, len(tracked))
	for _, p := range tracked {
		if p != "" {
			clean[p] = recent[p]
		}
	}
	for _, p := range dirty {
		delete(clean, p)
	}
	if hasKey {
		gitCacheMu.Lock()
		if len(gitCache) >= 64 {
			clear(gitCache)
		}
		gitCache[key] = gitCommitEntry{stamp, clean}
		gitCacheMu.Unlock()
	}
	return clean, time.Time{}
}
func (s *Store) Workspace(ctx context.Context, root string) (Workspace, error) {
	return withVault(root, func(dir *os.Root, rules *Schema) (Workspace, error) {
		w := Workspace{Folders: []string{}, Tags: []string{}, Relations: []string{}, Aliases: map[string][]string{}}
		var err error
		if w.Schema, err = rules.MergedYAML(); err != nil {
			return w, err
		}
		w.Views, w.ViewsError = rules.workspaceViews(dir)
		err = fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() || p == "." {
				return cmp.Or(err, ctx.Err())
			}
			if rules.IsIgnored(p) {
				return fs.SkipDir
			}
			if p != ".wuwei" {
				w.Folders = append(w.Folders, p+"/")
			}
			return ctx.Err()
		})
		if err != nil {
			return w, err
		}
		seen := map[string]bool{}
		err = queryRows(ctx, s.readDB, "SELECT path,aliases,tags FROM notes WHERE aliases != '[]' OR tags != '[]'", func(rows *sql.Rows) error {
			var p, a, t string
			var aliases, tags []string
			if err := cmp.Or(rows.Scan(&p, &a, &t), json.Unmarshal([]byte(a), &aliases), json.Unmarshal([]byte(t), &tags)); err != nil {
				return err
			}
			if len(aliases) > 0 {
				w.Aliases[p] = aliases
			}
			for _, tag := range tags {
				if !seen[tag] {
					w.Tags, seen[tag] = append(w.Tags, tag), true
				}
			}
			return nil
		})
		if err != nil {
			return w, err
		}
		slices.Sort(w.Tags)
		return w, queryRows(ctx, s.readDB, "SELECT DISTINCT relation FROM links WHERE relation != ? ORDER BY relation", func(rows *sql.Rows) error {
			var rel string
			err := rows.Scan(&rel)
			if rel != "" {
				w.Relations = append(w.Relations, rel)
			}
			return err
		}, relationLinksTo)
	})
}
