package index

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"leaf.local/app/internal/dbsql"
)

var (
	ErrVectorsUnavailable = errors.New("未找到可用的本地 BGE 模型")
	ErrVectorsNotReady    = errors.New("尚未建立可用的向量索引")
)

type VectorSearcher interface {
	Search(context.Context, string, int, map[string]bool) ([]Hit, error)
}

type QueryRequest struct {
	Q                 string    `json:"q"`
	Mode              string    `json:"mode"`
	Scope             ScopeSpec `json:"scope,omitempty"`
	IncludeTypes      []string  `json:"include_types,omitempty"`
	ExcludeTypes      []string  `json:"exclude_types,omitempty"`
	Tags              []string  `json:"tags,omitempty"`
	IncludeSuperseded bool      `json:"include_superseded,omitempty"`
	Regex             bool      `json:"regex,omitempty"`
	Limit             int       `json:"limit,omitempty"`
	Enrich            struct {
		Ancestors bool `json:"ancestors,omitempty"`
		Related   int  `json:"related,omitempty"`
	} `json:"enrich,omitempty"`
}
type QueryResult struct {
	Mode  string      `json:"mode"`
	Items []QueryItem `json:"items"`
}
type QueryItem struct {
	Hit
	Depth     int           `json:"depth"`
	Ancestors []Ancestor    `json:"ancestors,omitempty"`
	Related   []RelatedNote `json:"related,omitempty"`
}
type Evidence struct {
	Origin    string `json:"origin"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	Relation  string `json:"relation"`
	TreeScope string `json:"tree_scope,omitempty"`
	Snippet   string `json:"snippet"`
}
type RelatedNote struct {
	Path     string     `json:"path"`
	Title    string     `json:"title"`
	Via      string     `json:"via"`
	Depth    int        `json:"depth"`
	Evidence []Evidence `json:"evidence,omitempty"`
}

func (req *QueryRequest) normalize() error {
	if req.Mode == "" {
		req.Mode = "hybrid"
	}
	switch req.Mode {
	case "grep", "graph_only", "keyword", "semantic", "hybrid":
	default:
		return invalid("unknown mode %q", req.Mode)
	}
	if req.Mode != "grep" {
		req.Q = strings.TrimSpace(req.Q)
	}
	if (req.Mode != "graph_only" && req.Q == "") || utf8.RuneCountInString(req.Q) > 1000 {
		return invalid("q must contain 1–1000 characters for text retrieval")
	}
	if req.Regex && req.Mode != "grep" {
		return invalid("regex requires grep mode")
	}
	if req.Limit == 0 {
		req.Limit = 25
	}
	if req.Limit < 1 || req.Limit > 100 {
		return invalid("limit must be between 1 and 100")
	}
	if req.Enrich.Related < 0 || req.Enrich.Related > 2 {
		return invalid("related must be 0, 1 or 2")
	}
	return nil
}

type candidates struct {
	depth      map[string]int
	allowed    map[string]bool
	superseded map[string]bool
}

func (s *Store) candidates(ctx context.Context, req QueryRequest) (c candidates, err error) {
	var tagged map[string]bool
	if len(req.Tags) > 0 {
		tags := make([]string, len(req.Tags))
		for i, t := range req.Tags {
			tags[i] = strings.TrimPrefix(t, "#")
		}
		raw, err := json.Marshal(tags)
		if err != nil {
			return c, err
		}
		paths, err := dbsql.New(s.readDB).PathsWithTags(ctx, string(raw))
		if err != nil {
			return c, err
		}
		tagged = make(map[string]bool, len(paths))
		for _, p := range paths {
			tagged[p] = true
		}
	}
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	c.depth, err = g.scope(ctx, req.Scope)
	if err != nil {
		return c, err
	}
	if !req.IncludeSuperseded {
		c.superseded = g.superseded()
	}
	filtered := c.depth != nil || tagged != nil || len(req.IncludeTypes)+len(req.ExcludeTypes) > 0
	// An unrestricted grep walks the live vault, including files still waiting
	// for the watcher. Superseded targets can be excluded during that walk.
	if !filtered && req.Mode != "graph_only" && (req.Mode == "grep" || len(c.superseded) == 0) {
		return c, nil
	}
	c.allowed = make(map[string]bool)
	for _, n := range g.nodes {
		if _, ok := c.depth[n.Path]; c.depth != nil && !ok {
			continue
		}
		if c.superseded[n.Path] || (tagged != nil && !tagged[n.Path]) {
			continue
		}
		if (len(req.IncludeTypes) > 0 && !slices.Contains(req.IncludeTypes, n.NodeType)) || slices.Contains(req.ExcludeTypes, n.NodeType) {
			continue
		}
		c.allowed[n.Path] = true
	}
	return c, nil
}

func (s *Store) Query(ctx context.Context, root string, req QueryRequest, vectors VectorSearcher) (QueryResult, error) {
	if err := req.normalize(); err != nil {
		return QueryResult{}, err
	}
	result := QueryResult{Mode: req.Mode, Items: []QueryItem{}}
	c, err := s.candidates(ctx, req)
	if err != nil {
		return result, err
	}
	recall := min(req.Limit*4, 400)
	ranked := make(map[string]QueryItem)
	const rrfK = 60
	fuse := func(list []Hit) {
		for i, h := range list {
			if c.allowed != nil && !c.allowed[h.Path] || c.superseded[h.Path] {
				continue
			}
			item, exists := ranked[h.Path]
			if !exists {
				h.Score = 0
				item = QueryItem{Hit: h, Depth: c.depth[h.Path]}
			}
			item.Score += 1 / float64(rrfK+i+1)
			ranked[h.Path] = item
		}
	}
	if req.Mode == "grep" {
		m, err := matcher(req.Q, req.Regex)
		if err != nil {
			return result, err
		}
		list, err := grep(ctx, root, m, c.allowed, c.superseded, recall)
		if err != nil {
			return result, err
		}
		fuse(list)
	}
	if req.Mode == "hybrid" || req.Mode == "keyword" {
		var allowed sql.NullString
		if c.allowed != nil {
			raw, err := json.Marshal(slices.Collect(maps.Keys(c.allowed)))
			if err != nil {
				return result, err
			}
			allowed = sql.NullString{String: string(raw), Valid: true}
		}
		hits, err := s.keyword(ctx, req.Q, recall, allowed)
		if err != nil {
			return result, err
		}
		fuse(hits)
	}
	if req.Mode == "hybrid" || req.Mode == "semantic" {
		var hits []Hit
		if vectors == nil {
			err = ErrVectorsUnavailable
		} else {
			hits, err = vectors.Search(ctx, req.Q, recall, c.allowed)
		}
		if err != nil {
			if req.Mode != "hybrid" || (!errors.Is(err, ErrVectorsUnavailable) && !errors.Is(err, ErrVectorsNotReady)) {
				return result, err
			}
		} else {
			fuse(hits)
		}
	}
	if req.Mode == "graph_only" {
		// Every graph candidate has the same base score. Select by distance
		// and path before allocating the larger result records.
		paths := slices.SortedFunc(maps.Keys(c.allowed), func(a, b string) int {
			if d := cmp.Compare(c.depth[a], c.depth[b]); d != 0 {
				return d
			}
			return strings.Compare(a, b)
		})
		for _, p := range paths[:min(req.Limit, len(paths))] {
			ranked[p] = QueryItem{Hit: Hit{Path: p, Score: 1}, Depth: c.depth[p]}
		}
	}
	for _, item := range ranked {
		if c.depth != nil {
			item.Score *= 1 + 1/float64(1+item.Depth)
		}
		result.Items = append(result.Items, item)
	}
	slices.SortFunc(result.Items, func(a, b QueryItem) int {
		if d := cmp.Compare(b.Score, a.Score); d != 0 {
			return d
		}
		return strings.Compare(a.Path, b.Path)
	})
	result.Items = result.Items[:min(req.Limit, len(result.Items))]
	for i := range result.Items {
		item := &result.Items[i]
		if req.Mode == "grep" || req.Mode == "graph_only" {
			g := s.graph
			g.mu.RLock()
			if id, ok := g.paths[item.Path]; ok {
				item.Title = g.nodes[id].Title
			}
			g.mu.RUnlock()
		}
		if req.Enrich.Ancestors {
			item.Ancestors, err = s.Ancestors(ctx, item.Path, req.Scope.TreeScope)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return result, err
			}
		}
		if req.Enrich.Related > 0 {
			item.Related, err = s.related(ctx, item.Path, req.Enrich.Related)
			if err != nil {
				return result, err
			}
		}
	}
	return result, ctx.Err()
}

// Record the edge leading to each BFS discovery so a two-hop snippet cites
// its actual declaration, including edges owned by a separate outline note.
func (s *Store) related(ctx context.Context, root string, hops int) ([]RelatedNote, error) {
	notes := s.graph.related(root, hops)
	q := dbsql.New(s.readDB)
	for i := range notes {
		n := &notes[i]
		for _, edge := range [][2]string{{n.Via, n.Path}, {n.Path, n.Via}} {
			rows, err := q.EdgeSnippets(ctx, dbsql.EdgeSnippetsParams{Source: edge[0], Target: edge[1]})
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				n.Evidence = append(n.Evidence, Evidence{Origin: r.Origin, Source: edge[0], Target: edge[1], Relation: r.Relation, TreeScope: r.TreeScope, Snippet: r.Snippet})
			}
		}
	}
	return notes, nil
}

func (g *memoryGraph) related(root string, hops int) []RelatedNote {
	g.mu.RLock()
	defer g.mu.RUnlock()
	id, ok := g.paths[root]
	if !ok {
		return nil
	}
	seen := map[int64]bool{id: true}
	frontier := []int64{id}
	var out []RelatedNote
	for depth := 1; depth <= hops && len(frontier) > 0; depth++ {
		var next []int64
		for _, id := range frontier {
			for peer := range g.adjacent(id) {
				if seen[peer] {
					continue
				}
				seen[peer] = true
				next = append(next, peer)
				node := g.nodes[peer]
				out = append(out, RelatedNote{Path: node.Path, Title: node.Title, Via: g.nodes[id].Path, Depth: depth})
				if len(out) == 50 {
					return out
				}
			}
		}
		frontier = next
	}
	return out
}
