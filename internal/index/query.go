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
	View              string         `json:"view,omitempty" jsonschema:"Exact shared view name from describe_schema. Use scope for a project and limit for result count. Omit other search filters."`
	Q                 string         `json:"q,omitempty" jsonschema:"Search text. Optional for graph_only. Omit when using view."`
	Mode              string         `json:"mode,omitempty" jsonschema:"Use keyword for names, hybrid (default), semantic, grep or graph_only. Omit when using view."`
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
	Mode           string                 `json:"mode"`
	Items          []QueryItem            `json:"items"`
	EntityCounts   map[string]int         `json:"entity_counts,omitempty"`
	PropertyCounts map[string]int         `json:"property_counts,omitempty"`
	ParentGroups   map[string]ParentGroup `json:"parent_groups,omitempty"`
}
type ParentGroup struct {
	Title        string         `json:"title"`
	Count        int            `json:"count"`
	StatusCounts map[string]int `json:"status_counts,omitempty"`
}
type QueryItem struct {
	Hit
	Depth     int           `json:"depth"`
	Status    string        `json:"status,omitempty"`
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
	switch req.Mode {
	case "":
		req.Mode = "hybrid"
	case "text":
		req.Mode = "keyword"
	case "grep", "graph_only", "keyword", "semantic", "hybrid":
	default:
		return invalid("unknown mode %q; use keyword, hybrid, semantic, grep or graph_only", req.Mode)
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
	depth             map[string]int
	allowed, excluded map[string]bool
	items             []QueryItem
	entityCounts      map[string]int
	propertyCounts    map[string]int
	parentGroups      map[string]ParentGroup
}

func (s *Store) candidates(ctx context.Context, req QueryRequest) (c candidates, err error) {
	// 共享视图即使没有属性筛选也会返回状态，需要看到其他进程已提交的修改。
	if req.View != "" || len(req.Where)+len(req.Tags) > 0 {
		tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return c, err
		}
		defer tx.Rollback()
		err = s.readGraphSnapshot(ctx, tx, func(g *adjacency, _ int64) error {
			return c.selectNotes(ctx, g, req)
		})
		return c, err
	}
	s.graph.mu.RLock()
	defer s.graph.mu.RUnlock()
	err = c.selectNotes(ctx, &s.graph.adjacency, req)
	return c, err
}

func (c *candidates) selectNotes(ctx context.Context, g *adjacency, req QueryRequest) error {
	if len(req.Where) > 0 && g.properties == nil {
		return sql.ErrNoRows // No schema has been committed yet.
	}
	filters, err := propertyPredicates(g.properties, req.Where)
	if err != nil {
		return err
	}
	c.depth, err = g.scope(ctx, req.Scope)
	if err != nil {
		return err
	}
	filtered := c.depth != nil || len(filters)+len(req.Tags)+len(req.IncludeEntities)+len(req.ExcludeEntities) > 0
	if !filtered && req.Mode != "graph_only" {
		if req.IncludeSuperseded || len(g.superseded) == 0 {
			return nil
		}
		if req.Mode == "grep" {
			c.excluded = maps.Clone(g.superseded) // Also search files not yet indexed.
			return nil
		}
	}
	paths := g.ordered
	if c.depth != nil {
		paths = slices.Collect(maps.Keys(c.depth))
		if req.Mode == "graph_only" {
			slices.SortFunc(paths, func(a, b string) int {
				return cmp.Or(cmp.Compare(c.depth[a], c.depth[b]), strings.Compare(a, b))
			})
		}
	}
	if req.Mode == "graph_only" {
		c.items = make([]QueryItem, 0, min(len(paths), req.Limit))
	} else {
		c.allowed = make(map[string]bool)
	}
	if c.depth != nil {
		c.entityCounts = make(map[string]int)
	}
	if c.depth != nil || len(req.IncludeEntities) > 0 {
		c.propertyCounts = make(map[string]int)
	}
	// 共享视图按指定树的直接上级汇总。路径区分不同项目中的同名分组。
	var parents edgeMatch
	if req.Mode == "graph_only" && req.Enrich.Ancestors {
		parents = req.Scope.EdgeFilter.matcher().inTree(req.Scope.TreeScope)
		if req.View != "" && req.Scope.TreeScope != "" {
			c.parentGroups = make(map[string]ParentGroup)
		}
	}
notes:
	for _, p := range paths {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n := g.nodes[p]
		if !req.IncludeSuperseded && g.superseded[p] || slices.Contains(req.ExcludeEntities, n.Entity) {
			continue
		}
		for _, t := range req.Tags {
			if !slices.Contains(n.tags, strings.TrimPrefix(t, "#")) {
				continue notes
			}
		}
		if c.entityCounts != nil {
			ent := n.Entity
			if ent == "" {
				ent = "note"
			}
			c.entityCounts[ent]++
		}
		if len(req.IncludeEntities) > 0 && !slices.Contains(req.IncludeEntities, n.Entity) {
			continue
		}
		if c.propertyCounts != nil && len(n.properties) > 0 {
			for k := range n.properties {
				if _, ok := g.properties[k]; ok {
					c.propertyCounts[k]++
				}
			}
		}
		for _, f := range filters {
			if !f.matches(n.properties) {
				continue notes
			}
		}
		if c.allowed != nil {
			c.allowed[p] = true
			continue
		}
		// 在全部筛选条件之后、明细条数限制之前统计，多个上级关系指向同一页时只记一次。
		if c.parentGroups != nil {
			seen := make(map[string]bool)
			for parent := range g.step(p, enum.ScopeAncestors, parents) {
				if seen[parent] {
					continue
				}
				seen[parent] = true
				group := c.parentGroups[parent]
				group.Title = g.nodes[parent].Title
				group.Count++
				if n.Status != "" {
					if group.StatusCounts == nil {
						group.StatusCounts = make(map[string]int)
					}
					group.StatusCounts[n.Status]++
				}
				c.parentGroups[parent] = group
			}
		}
		if len(c.items) < req.Limit {
			// Paths are already ranked. Only materialize up to the requested limit.
			item := c.item(Hit{Path: p, Title: n.Title, Score: 1})
			if req.View != "" {
				item.Status = n.Status
			}
			if req.Enrich.Ancestors {
				item.Ancestors = g.ancestors(ctx, p, parents)
			}
			c.items = append(c.items, item)
		}
		if c.entityCounts == nil && c.propertyCounts == nil && len(c.items) == req.Limit {
			break
		}
	}
	return nil
}

func (c *candidates) item(h Hit) QueryItem {
	depth := c.depth[h.Path]
	if c.depth != nil {
		factor := 1 + 1/float64(1+depth)
		if h.Score < 0 {
			h.Score /= factor
		} else {
			h.Score *= factor
		}
	}
	return QueryItem{Hit: h, Depth: depth}
}

func (s *Store) Query(ctx context.Context, root string, req QueryRequest, vectors VectorSearcher) (QueryResult, error) {
	if req.View != "" {
		if err := req.applyView(root, ""); err != nil {
			return QueryResult{}, err
		}
	}
	if err := req.normalize(); err != nil {
		return QueryResult{}, err
	}
	result := QueryResult{Mode: req.Mode, Items: []QueryItem{}}
	c, err := s.candidates(ctx, req)
	if err != nil {
		return result, err
	}
	result.EntityCounts = c.entityCounts
	result.PropertyCounts = c.propertyCounts
	result.ParentGroups = c.parentGroups
	if req.Mode == "graph_only" {
		result.Items = c.items
	} else {
		hits, err := s.retrieve(ctx, root, req, c, vectors)
		if err != nil {
			return result, err
		}
		result.Items = make([]QueryItem, 0, len(hits))
		for _, h := range hits {
			result.Items = append(result.Items, c.item(h))
		}
		slices.SortFunc(result.Items, func(a, b QueryItem) int {
			return cmp.Or(cmp.Compare(b.Score, a.Score), strings.Compare(a.Path, b.Path))
		})
		result.Items = result.Items[:min(req.Limit, len(result.Items))]
	}
	if req.Enrich.Ancestors && req.Mode != "graph_only" {
		for i := range result.Items {
			item := &result.Items[i]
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

func (s *Store) retrieve(ctx context.Context, root string, req QueryRequest, c candidates, vectors VectorSearcher) ([]Hit, error) {
	recall := req.Limit
	if c.depth != nil || req.Mode == "hybrid" || req.Mode == "semantic" {
		recall *= 4
	}
	empty := c.allowed != nil && len(c.allowed) == 0
	if req.Mode == "grep" {
		m, err := matcher(req.Q, req.Regex)
		if err != nil || empty {
			return nil, err
		}
		hits, err := s.grep(ctx, root, m, c.allowed, c.excluded, recall)
		s.graph.mu.RLock()
		defer s.graph.mu.RUnlock()
		for i, h := range hits {
			hits[i].Score = 1
			if n, ok := s.graph.nodes[h.Path]; ok {
				hits[i].Title = n.Title
			}
		}
		return hits, err
	}
	var text, semantic []Hit
	var err error
	if !empty && req.Mode != "semantic" {
		text, err = s.keyword(ctx, req.Q, recall, c.allowed)
		if err != nil {
			return nil, err
		}
	}
	if req.Mode == "keyword" {
		for i := range text {
			text[i].Score = 1 / float64(i+1)
		}
		return text, nil
	}
	if vectors == nil {
		err = ErrVectorsUnavailable
	} else {
		semantic, err = vectors.Search(ctx, req.Q, recall, c.allowed)
	}
	if err != nil {
		if req.Mode != "hybrid" || !errors.Is(err, ErrVectorsUnavailable) && !errors.Is(err, ErrVectorsNotReady) {
			return nil, err
		}
		semantic = nil
	}
	// Keep the keyword snippet when a path appears in both rankings.
	ranked := make(map[string]Hit, len(text)+len(semantic))
	for _, list := range [][]Hit{text, semantic} {
		for i, h := range list {
			if c.allowed != nil && !c.allowed[h.Path] {
				continue
			}
			if req.Mode == "hybrid" {
				h.Score = 0
				if prev, ok := ranked[h.Path]; ok {
					h = prev
				}
				h.Score += 1 / float64(60+i+1)
			}
			ranked[h.Path] = h
		}
	}
	return slices.Collect(maps.Values(ranked)), nil
}

type edgePair [2]string

func (s *Store) addRelated(ctx context.Context, items []QueryItem, hops int, filter EdgeFilter, relations []string, includeSuperseded bool) error {
	if len(items) == 0 {
		return nil
	}
	matches := filter.matcher()
	if len(relations) != 0 {
		base := matches
		matches = func(k edgeKind) bool { return base.allows(k) && slices.Contains(relations, k.relation) }
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	byPair := map[edgePair][]Evidence{}
	err = s.readGraphSnapshot(ctx, tx, func(g *adjacency, _ int64) error {
		for i := range items {
			item := &items[i]
			g.walk(ctx, item.Path, enum.ScopeNeighbors, hops, matches, includeSuperseded, func(via, peer string, depth int) bool {
				item.Related = append(item.Related, RelatedNote{Path: peer, Title: g.nodes[peer].Title, Via: via, Depth: depth})
				byPair[edgePair{via, peer}] = nil
				byPair[edgePair{peer, via}] = nil
				return len(item.Related) < 50
			})
		}
		return ctx.Err()
	})
	if err != nil || len(byPair) == 0 {
		return err
	}
	raw, err := json.Marshal(slices.Collect(maps.Keys(byPair)))
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, dbsql.EdgeSnippets, string(raw))
	if err != nil {
		return err
	}
	defer rows.Close()
	var e Evidence
	var hierarchy bool
	for rows.Next() {
		if err := rows.Scan(&e.Source, &e.Target, &e.Relation, &e.Hierarchy, &e.TreeScope, &hierarchy, &e.Snippet, &e.Origin); err != nil {
			return err
		}
		pair := edgePair{e.Source, e.Target}
		if len(byPair[pair]) < 5 && matches.allows(edgeKind{relation: e.Relation, hierarchy: e.Hierarchy, scope: e.TreeScope, isHierarchy: hierarchy}) {
			byPair[pair] = append(byPair[pair], e)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range items {
		for i := range item.Related {
			n := &item.Related[i]
			for _, pair := range []edgePair{{n.Via, n.Path}, {n.Path, n.Via}} {
				for _, evidence := range byPair[pair] {
					evidence.Direction = enum.EdgeOut
					if evidence.Source != n.Via {
						evidence.Direction = enum.EdgeIn
					}
					n.Evidence = append(n.Evidence, evidence)
				}
			}
		}
	}
	return tx.Commit()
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
