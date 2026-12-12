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
	"leaf.local/app/internal/enum"
)

var (
	ErrVectorsUnavailable = errors.New("未找到可用的本地 BGE 模型")
	ErrVectorsNotReady    = errors.New("尚未建立可用的向量索引")
)

type VectorSearcher interface {
	Search(context.Context, string, int, map[string]bool) ([]Hit, error)
}

type QueryRequest struct {
	Q                 string         `json:"q,omitempty" jsonschema:"Search text, optional in graph_only mode"`
	Mode              string         `json:"mode,omitempty" jsonschema:"Retrieval mode, defaults to hybrid"`
	Scope             ScopeSpec      `json:"scope,omitempty"`
	IncludeEntities   []string       `json:"include_entities,omitempty"`
	ExcludeEntities   []string       `json:"exclude_entities,omitempty"`
	Tags              []string       `json:"tags,omitempty"`
	Where             map[string]any `json:"where,omitempty" jsonschema:"Match all declared frontmatter properties by scalar equality or eq/ne. Use gt/gte/lt/lte for numbers and dates."`
	IncludeSuperseded bool           `json:"include_superseded,omitempty"`
	Regex             bool           `json:"regex,omitempty"`
	Limit             int            `json:"limit,omitempty"`
	Enrich            struct {
		Ancestors bool     `json:"ancestors,omitempty"`
		Related   int      `json:"related,omitempty"`
		Relations []string `json:"relations,omitempty"`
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
	Origin    string             `json:"origin"`
	Source    string             `json:"source"`
	Target    string             `json:"target"`
	Direction enum.EdgeDirection `json:"direction"` // Relative to RelatedNote.Via.
	Relation  string             `json:"relation"`
	Hierarchy string             `json:"hierarchy,omitempty"`
	TreeScope string             `json:"tree_scope,omitempty"`
	Snippet   string             `json:"snippet"`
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
	var matching map[string]bool
	if len(req.Where) > 0 {
		matching, err = s.propertyPaths(ctx, req.Where)
		if err != nil {
			return c, err
		}
	}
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
	filtered := c.depth != nil || matching != nil || tagged != nil || len(req.IncludeEntities)+len(req.ExcludeEntities) > 0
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
		if c.superseded[n.Path] || (matching != nil && !matching[n.Path]) || (tagged != nil && !tagged[n.Path]) {
			continue
		}
		if (len(req.IncludeEntities) > 0 && !slices.Contains(req.IncludeEntities, n.Entity)) || slices.Contains(req.ExcludeEntities, n.Entity) {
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
	hasCandidates := c.allowed == nil || len(c.allowed) > 0
	recall := min(req.Limit*4, 400)
	ranked := make(map[string]QueryItem)
	const rrfK = 60
	collect := func(list []Hit) {
		for i, h := range list {
			if c.allowed != nil && !c.allowed[h.Path] || c.superseded[h.Path] {
				continue
			}
			item := QueryItem{Hit: h, Depth: c.depth[h.Path]}
			switch req.Mode {
			case "hybrid":
				item.Score = 0
				if prior, exists := ranked[h.Path]; exists {
					item = prior
				}
				item.Score += 1 / float64(rrfK+i+1)
			case "keyword":
				item.Score = 1 / float64(i+1)
			case "grep":
				item.Score = 1
			}
			ranked[h.Path] = item
		}
	}
	if req.Mode == "grep" {
		m, err := matcher(req.Q, req.Regex)
		if err != nil {
			return result, err
		}
		if !hasCandidates {
			return result, ctx.Err()
		}
		list, err := s.grep(ctx, root, m, c.allowed, c.superseded, recall)
		if err != nil {
			return result, err
		}
		collect(list)
	}
	if hasCandidates && (req.Mode == "hybrid" || req.Mode == "keyword") {
		hits, err := s.keyword(ctx, req.Q, recall, c.allowed)
		if err != nil {
			return result, err
		}
		collect(hits)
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
			collect(hits)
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
			factor := 1 + 1/float64(1+item.Depth)
			if item.Score < 0 {
				item.Score /= factor
			} else {
				item.Score *= factor
			}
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
			item.Ancestors, err = s.Ancestors(ctx, item.Path, req.Scope.TreeScope, req.Scope.EdgeFilter)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return result, err
			}
		}
	}
	if req.Enrich.Related > 0 {
		if err := s.addRelated(ctx, result.Items, req.Enrich.Related, req.Scope.EdgeFilter, req.Enrich.Relations, req.IncludeSuperseded); err != nil {
			return result, err
		}
	}
	return result, ctx.Err()
}

type edgePair struct {
	Source string `json:"s"`
	Target string `json:"t"`
}

func (s *Store) addRelated(ctx context.Context, items []QueryItem, hops int, filter EdgeFilter, relations []string, includeSuperseded bool) error {
	if len(items) == 0 {
		return nil
	}
	if len(relations) > 0 {
		if len(filter.IncludeRelations) == 0 {
			filter.IncludeRelations = relations
		} else {
			allowed := make([]string, 0, len(relations))
			for _, relation := range relations {
				if slices.Contains(filter.IncludeRelations, relation) {
					allowed = append(allowed, relation)
				}
			}
			if len(allowed) == 0 {
				return nil
			}
			filter.IncludeRelations = allowed
		}
	}
	arg, err := filter.sqlArg()
	if err != nil {
		return err
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	pairs, err := s.relatedPairs(ctx, tx, items, hops, filter.matcher(), includeSuperseded)
	if err != nil || len(pairs) == 0 {
		return err
	}

	const batchSize = 256
	q := dbsql.New(tx)
	byPair := make(map[edgePair][]dbsql.BatchEdgeSnippetsRow, len(pairs))
	for batch := range slices.Chunk(pairs, batchSize) {
		raw, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		rows, err := q.BatchEdgeSnippets(ctx, dbsql.BatchEdgeSnippetsParams{Pairs: string(raw), EdgeFilter: arg})
		if err != nil {
			return err
		}
		for _, row := range rows {
			key := edgePair{Source: row.Source, Target: row.Target}
			byPair[key] = append(byPair[key], row)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for i := range items {
		for j := range items[i].Related {
			note := &items[i].Related[j]
			note.Evidence = edgeEvidence(byPair, note.Via, note.Path)
		}
	}
	return nil
}

func (s *Store) relatedPairs(ctx context.Context, tx *sql.Tx, items []QueryItem, hops int, matches edgeMatch, includeSuperseded bool) ([]edgePair, error) {
	var pairs []edgePair
	err := s.readGraphSnapshot(ctx, tx, func(g *adjacency, _ int64) error {
		var err error
		pairs, err = g.collectRelatedPairs(ctx, items, hops, matches, includeSuperseded)
		return err
	})
	return pairs, err
}

func (s *Store) readGraphSnapshot(ctx context.Context, tx *sql.Tx, visit func(*adjacency, int64) error) error {
	g := s.graph
	g.mu.RLock()
	// The first read pins the SQLite snapshot while local graph publishers
	// are excluded. BeginTx must happen first for the single-connection store.
	revision, err := dbsql.New(tx).GraphRevision(ctx)
	if err != nil {
		g.mu.RUnlock()
		return err
	}
	if revision == g.revision {
		defer g.mu.RUnlock()
		return visit(&g.adjacency, revision)
	}
	g.mu.RUnlock()
	// Another process advanced the index. Read its graph from this snapshot
	// until the local watcher reconciles.
	snapshot, err := loadGraph(ctx, tx)
	if err != nil {
		return err
	}
	return visit(&snapshot.adjacency, revision)
}

func (g *adjacency) collectRelatedPairs(ctx context.Context, items []QueryItem, hops int, matches edgeMatch, includeSuperseded bool) ([]edgePair, error) {
	var excluded map[string]bool
	if !includeSuperseded {
		excluded = g.superseded()
	}
	pairs := make(map[edgePair]struct{})
	for i := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items[i].Related = g.related(items[i].Path, hops, matches, excluded)
		for _, note := range items[i].Related {
			pairs[edgePair{Source: note.Via, Target: note.Path}] = struct{}{}
			pairs[edgePair{Source: note.Path, Target: note.Via}] = struct{}{}
		}
	}
	return slices.Collect(maps.Keys(pairs)), nil
}

func edgeEvidence(byPair map[edgePair][]dbsql.BatchEdgeSnippetsRow, via, peer string) []Evidence {
	var evidence []Evidence
	for _, edge := range []struct {
		pair      edgePair
		direction enum.EdgeDirection
	}{{edgePair{via, peer}, enum.EdgeOut}, {edgePair{peer, via}, enum.EdgeIn}} {
		for _, r := range byPair[edge.pair] {
			evidence = append(evidence, Evidence{
				Origin: r.Origin, Source: r.Source, Target: r.Target, Direction: edge.direction,
				Relation: r.Relation, Hierarchy: r.Hierarchy, TreeScope: r.TreeScope, Snippet: r.Snippet,
			})
		}
	}
	return evidence
}

// Record the edge leading to each BFS discovery so a two-hop snippet cites
// its actual declaration, including edges owned by a separate outline note.
func (g *adjacency) related(root string, hops int, matches edgeMatch, excluded map[string]bool) []RelatedNote {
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
			for peer := range g.adjacent(id, matches) {
				if seen[peer] || excluded[g.nodes[peer].Path] {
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
