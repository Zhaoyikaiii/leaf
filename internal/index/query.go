package index

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"math"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
	"wuwei.local/app/internal/dbsql"
)

var (
	ErrVectorsUnavailable = errors.New("未找到可用的本地 BGE 模型")
	ErrVectorsNotReady    = errors.New("尚未建立可用的向量索引")
	qHashSeed             = maphash.MakeSeed()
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
	Origin    string        `json:"origin"`
	Source    string        `json:"source"`
	Target    string        `json:"target"`
	Direction EdgeDirection `json:"direction"`
	Relation  string        `json:"relation"`
	Hierarchy string        `json:"hierarchy,omitempty"`
	TreeScope string        `json:"tree_scope,omitempty"`
	Snippet   string        `json:"snippet"`
}
type RelatedNote struct {
	Path     string     `json:"path"`
	Title    string     `json:"title"`
	Via      string     `json:"via"`
	Depth    int        `json:"depth"`
	Evidence []Evidence `json:"evidence,omitempty"`
}
type ContextRequest struct {
	Query    QueryRequest `json:"query" jsonschema:"Vault query to supply the ranked notes and scope"`
	MaxChars int          `json:"max_chars,omitempty" jsonschema:"Maximum Unicode characters in context, 1 to 50000 (default 6000)"`
}
type PackedContext struct {
	Mode       string `json:"mode"`
	Context    string `json:"context"`
	Characters int    `json:"characters"`
	Truncated  bool   `json:"truncated"`
}
type whereAtom struct {
	key, op, s string
	f          float64
	kind       uint8
}
type fastQueryKey struct {
	mode, q, folder, treeScope, incEnt, excEnt string
	anchors, tags                              [2]string
	w                                          [2]whereAtom
	direction                                  ScopeDirection
	combine                                    ScopeCombination
	maxDepth, limit                            int
	nAnchors, nTags, nInc, nExc, nWhere        uint8
	includeSelf, includeSuperseded             bool
}
type qCacheEntry struct {
	rev   int64
	stamp [3]uint64
	key   fastQueryKey
	res   QueryResult
}
type kwCacheKey struct {
	needle, paths string
	limit         int
}
type kwCacheEntry struct {
	rev   int64
	stamp [3]uint64
	key   kwCacheKey
	hits  []Hit
}

func makeFastQueryKey(req QueryRequest) (fastQueryKey, bool) {
	if req.View != "" || (req.Mode != "graph_only" && req.Mode != "keyword") || req.Regex || req.Enrich.Ancestors || req.Enrich.Related != 0 ||
		req.Scope.EdgeFilter.active() || len(req.Scope.Anchors) > 2 || len(req.Tags) > 2 || len(req.IncludeEntities) > 1 || len(req.ExcludeEntities) > 1 || len(req.Where) > 2 {
		return fastQueryKey{}, false
	}
	k := fastQueryKey{
		mode: req.Mode, q: req.Q, folder: req.Scope.Folder, treeScope: req.Scope.TreeScope, direction: req.Scope.Direction, combine: req.Scope.Combine,
		maxDepth: req.Scope.MaxDepth, limit: req.Limit, nAnchors: uint8(len(req.Scope.Anchors)), nTags: uint8(len(req.Tags)),
		nInc: uint8(len(req.IncludeEntities)), nExc: uint8(len(req.ExcludeEntities)), includeSelf: req.Scope.IncludeSelf, includeSuperseded: req.IncludeSuperseded,
	}
	copy(k.anchors[:], req.Scope.Anchors)
	copy(k.tags[:], req.Tags)
	if len(req.IncludeEntities) == 1 {
		k.incEnt = req.IncludeEntities[0]
	}
	if len(req.ExcludeEntities) == 1 {
		k.excEnt = req.ExcludeEntities[0]
	}
	for field, raw := range req.Where {
		op, val := "eq", raw
		if m, isMap := raw.(map[string]any); isMap {
			if len(m) != 1 {
				return fastQueryKey{}, false
			}
			for op, val = range m {
			}
		}
		a := whereAtom{key: field, op: op}
		if f, ok := toFloat(val); ok && !math.IsNaN(f) {
			a.kind, a.f = 2, f
		} else if s, ok := val.(string); ok {
			a.kind, a.s = 1, s
		} else if b, ok := val.(bool); ok {
			a.kind, a.f = 3, iff(b, 1.0, 0.0)
		} else {
			return fastQueryKey{}, false
		}
		if k.nWhere == 0 {
			k.w[0], k.nWhere = a, 1
		} else {
			k.w[0], k.w[1], k.nWhere = iff(a.key < k.w[0].key, a, k.w[0]), iff(a.key < k.w[0].key, k.w[0], a), 2
		}
	}
	return k, true
}
func cloneQueryResult(r QueryResult) QueryResult {
	r.Items, r.EntityCounts, r.PropertyCounts = slices.Clone(r.Items), maps.Clone(r.EntityCounts), maps.Clone(r.PropertyCounts)
	return r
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
	req.Limit = iff(req.Limit == 0, 25, req.Limit)
	if req.Limit < 1 || req.Limit > 100 {
		return invalid("limit must be between 1 and 100")
	}
	if req.Enrich.Related < 0 || req.Enrich.Related > 2 {
		return invalid("related must be 0, 1 or 2")
	}
	return nil
}

type propertyPredicate struct {
	key, op, s string
	f          float64
	b          bool
	kind       uint8
	col        *propCol
}

func evalOrd(c int, op string) bool {
	return (c < 0 && (op == "lt" || op == "lte")) || (c > 0 && (op == "gt" || op == "gte")) || (c == 0 && (op == "eq" || op == "lte" || op == "gte")) || (c != 0 && op == "ne")
}
func (p propertyPredicate) matchesDoc(id uint32, d *docNode) bool {
	if p.kind == 2 && p.col != nil && p.col.nums != nil {
		x := p.col.nums[id]
		return !math.IsNaN(x) && evalOrd(cmp.Compare(x, p.f), p.op)
	}
	v, ok := d.properties[p.key]
	if !ok {
		return false
	}
	if p.op == "eq" || p.op == "ne" {
		switch p.kind {
		case 1:
			s, ok := v.(string)
			return ok && (s == p.s) == (p.op == "eq")
		case 2:
			f, ok := v.(float64)
			return ok && (f == p.f) == (p.op == "eq")
		case 3:
			b, ok := v.(bool)
			return ok && (b == p.b) == (p.op == "eq")
		}
	}
	s, ok := v.(string)
	return ok && evalOrd(cmp.Compare(s, p.s), p.op)
}
func propertyPredicates(rules map[string]PropertyRule, where map[string]any) ([]propertyPredicate, error) {
	if len(where) == 0 {
		return nil, nil
	}
	var filters []propertyPredicate
	seen := make(map[string]bool, len(where))
	for _, field := range slices.Sorted(maps.Keys(where)) {
		key := normalizeKey(field)
		rule, ok := rules[key]
		if !ok || seen[key] {
			return nil, iff(!ok, invalid("where: undeclared property %q", field), invalid("where: duplicate property %q", field))
		}
		seen[key] = true
		comparisons, ok := where[field].(map[string]any)
		if !ok {
			comparisons = map[string]any{"eq": where[field]}
		}
		if len(comparisons) == 0 {
			return nil, invalid("where.%s requires a value or comparison", key)
		}
		for _, op := range slices.Sorted(maps.Keys(comparisons)) {
			switch op {
			case "eq", "ne":
			case "lt", "lte", "gt", "gte":
				if !slices.Contains([]string{"integer", "number", "date", "datetime"}, rule.Type) {
					return nil, invalid("where.%s: %s is not ordered", key, rule.Type)
				}
			default:
				return nil, invalid("where.%s: unknown comparison %q", key, op)
			}
			operand, err := rule.normalize(comparisons[op], false)
			if err != nil {
				return nil, invalid("where.%s.%s: %v", key, op, err)
			}
			pred := propertyPredicate{key: key, op: op}
			switch x := operand.(type) {
			case int64:
				pred.kind, pred.f = 2, float64(x)
			case float64:
				pred.kind, pred.f = 2, x
			case bool:
				pred.kind, pred.b = 3, x
			case string:
				pred.kind, pred.s = 1, x
			}
			filters = append(filters, pred)
		}
	}
	return filters, nil
}

type candidates struct {
	depth                                       map[string]int
	allowed, excluded                           map[string]bool
	docIDs                                      []uint32
	hasDocIDs, hasFolderRange, unfilteredFolder bool
	rangeLo, rangeHi                            uint32
	baseSlashes                                 uint16
	maxFolderDepth                              int
	items                                       []QueryItem
	entityCounts, propertyCounts                map[string]int
	parentGroups                                map[string]ParentGroup
}

func (c *candidates) ensureAllowed(g *graphSnap) map[string]bool {
	if c.allowed == nil && c.hasDocIDs {
		c.allowed = make(map[string]bool, len(c.docIDs))
		for _, id := range c.docIDs {
			c.allowed[g.docs[id].Path] = true
		}
	} else if c.allowed == nil && c.unfilteredFolder {
		c.allowed = make(map[string]bool, c.rangeHi-c.rangeLo)
		for id := c.rangeLo; id < c.rangeHi; id++ {
			if d := &g.docs[id]; !d.superseded && (c.maxFolderDepth <= 0 || int(d.slashCount-c.baseSlashes)+1 <= c.maxFolderDepth) {
				c.allowed[d.Path] = true
			}
		}
	}
	return c.allowed
}
func (c *candidates) item(g *graphSnap, h Hit) QueryItem {
	var depth int
	scoped := false
	if c.hasFolderRange {
		if id, ok := g.pathToID[h.Path]; ok {
			depth, scoped = int(g.docs[id].slashCount-c.baseSlashes)+1, true
		}
	} else if c.depth != nil {
		depth, scoped = c.depth[h.Path], true
	}
	if scoped {
		f := 1 + 1/float64(1+depth)
		h.Score = iff(h.Score < 0, h.Score/f, h.Score*f)
	}
	return QueryItem{Hit: h, Depth: depth}
}
func decodePropMask(g *graphSnap, counts *[64]int, extra map[string]int) map[string]int {
	out := make(map[string]int, len(g.propNames))
	for i := range min(64, len(g.propNames)) {
		if counts[i] > 0 {
			out[g.propNames[i]] = counts[i]
		}
	}
	maps.Copy(out, extra)
	return out
}
func addPropCounts(g *graphSnap, d *docNode, counts *[64]int, extra *map[string]int) {
	for mask := d.propMask; mask != 0; mask &= mask - 1 {
		counts[bits.TrailingZeros64(mask)]++
	}
	if len(g.propNames) > 64 && len(d.properties) > 0 {
		if *extra == nil {
			*extra = map[string]int{}
		}
		for _, k := range g.propNames[64:] {
			if _, ok := d.properties[k]; ok {
				(*extra)[k]++
			}
		}
	}
}
func (c *candidates) recordParentGroup(g *graphSnap, d *docNode, parents edgeMatch) {
	if c.parentGroups == nil {
		return
	}
	seen := map[string]bool{}
	for parent := range g.step(d.Path, ScopeAncestors, parents) {
		if !seen[parent] {
			seen[parent] = true
			grp := c.parentGroups[parent]
			grp.Title, grp.Count = g.docs[g.pathToID[parent]].Title, grp.Count+1
			if d.Status != "" {
				if grp.StatusCounts == nil {
					grp.StatusCounts = map[string]int{}
				}
				grp.StatusCounts[d.Status]++
			}
			c.parentGroups[parent] = grp
		}
	}
}
func (s *Store) candidates(ctx context.Context, g *graphSnap, req QueryRequest) (c candidates, err error) {
	if len(req.Where) > 0 && g.properties == nil {
		return c, sql.ErrNoRows
	}
	filters, err := propertyPredicates(g.properties, req.Where)
	if err != nil {
		return c, err
	}
	for i := range filters {
		filters[i].col = g.propIdx[filters[i].key]
	}
	sp := req.Scope
	var pc [64]int
	var extra map[string]int
	var parents edgeMatch
	if req.Mode == "graph_only" && req.Enrich.Ancestors {
		parents = sp.EdgeFilter.matcher().inTree(sp.TreeScope)
		if req.View != "" && sp.TreeScope != "" {
			c.parentGroups = map[string]ParentGroup{}
		}
	}
	acceptDoc := func(id uint32, countEnt, countProp bool) bool {
		d := &g.docs[id]
		if (!req.IncludeSuperseded && d.superseded) || slices.Contains(req.ExcludeEntities, d.Entity) {
			return false
		}
		for _, t := range req.Tags {
			if !slices.Contains(d.tags, strings.TrimPrefix(t, "#")) {
				return false
			}
		}
		if countEnt {
			c.entityCounts[cmp.Or(d.Entity, "note")]++
		}
		if len(req.IncludeEntities) > 0 && !slices.Contains(req.IncludeEntities, d.Entity) {
			return false
		}
		if countProp {
			addPropCounts(g, d, &pc, &extra)
		}
		return !slices.ContainsFunc(filters, func(f propertyPredicate) bool { return !f.matchesDoc(id, d) })
	}
	emitGraph := func(id uint32) {
		d := &g.docs[id]
		c.recordParentGroup(g, d, parents)
		if len(c.items) < req.Limit {
			item := c.item(g, Hit{Path: d.Path, Title: d.Title, Score: 1})
			item.Status = iff(req.View != "", d.Status, "")
			if req.Enrich.Ancestors {
				item.Ancestors = g.ancestors(ctx, d.Path, parents)
			}
			c.items = append(c.items, item)
		}
	}
	if len(sp.Anchors) == 0 && sp.Folder != "" && (sp.Direction == "" || sp.Direction == ScopeSelf) && sp.Combine == "" && sp.TreeScope == "" && sp.MaxDepth >= 0 {
		folder := strings.TrimSuffix(sp.Folder, "/")
		if len(g.folderHierarchies) == 0 || !validFolder(folder) {
			return c, invalid("invalid or disabled folder scope %q", sp.Folder)
		}
		lo, hi, base := g.folderRange(folder)
		c.hasFolderRange, c.rangeLo, c.rangeHi, c.baseSlashes, c.maxFolderDepth, c.entityCounts = true, uint32(lo), uint32(hi), base, sp.MaxDepth, make(map[string]int, 4)
		if len(filters)+len(req.Tags)+len(req.IncludeEntities)+len(req.ExcludeEntities) == 0 && req.Mode != "graph_only" && !req.IncludeSuperseded {
			c.unfilteredFolder = true
			for id := uint32(lo); id < uint32(hi); id++ {
				if d := &g.docs[id]; !d.superseded && (sp.MaxDepth <= 0 || int(d.slashCount-base)+1 <= sp.MaxDepth) {
					c.entityCounts[cmp.Or(d.Entity, "note")]++
					addPropCounts(g, d, &pc, &extra)
				}
			}
			c.propertyCounts = decodePropMask(g, &pc, extra)
			return c, ctx.Err()
		}
		c.hasDocIDs = req.Mode != "graph_only"
		var ids []uint32
		for id := uint32(lo); id < uint32(hi); id++ {
			if (sp.MaxDepth <= 0 || int(g.docs[id].slashCount-base)+1 <= sp.MaxDepth) && acceptDoc(id, true, true) {
				if req.Mode == "graph_only" {
					ids = append(ids, id)
				} else {
					c.docIDs = append(c.docIDs, id)
				}
			}
		}
		c.propertyCounts = decodePropMask(g, &pc, extra)
		if req.Mode == "graph_only" {
			slices.SortFunc(ids, func(a, b uint32) int {
				return cmp.Or(cmp.Compare(g.docs[a].slashCount, g.docs[b].slashCount), cmp.Compare(a, b))
			})
			c.items = make([]QueryItem, 0, min(len(ids), req.Limit))
			for _, id := range ids {
				if len(c.items) >= req.Limit && c.parentGroups == nil {
					break
				}
				emitGraph(id)
			}
		}
		return c, ctx.Err()
	}
	if c.depth, err = g.scope(ctx, sp); err != nil {
		return c, err
	}
	if c.depth == nil && len(filters)+len(req.Tags)+len(req.IncludeEntities)+len(req.ExcludeEntities) == 0 && req.Mode != "graph_only" {
		if !req.IncludeSuperseded && len(g.superseded) > 0 && req.Mode == "grep" {
			c.excluded = maps.Clone(g.superseded)
		}
		if req.IncludeSuperseded || len(g.superseded) == 0 || req.Mode == "grep" {
			return c, nil
		}
	}
	if c.depth == nil {
		var seed []uint32
		hasSeed := false
		pick := func(list []uint32) {
			if !hasSeed || len(list) < len(seed) {
				seed, hasSeed = list, true
			}
		}
		for _, t := range req.Tags {
			pick(g.byTag[strings.TrimPrefix(t, "#")])
		}
		if len(req.IncludeEntities) == 1 {
			pick(g.byEntity[cmp.Or(req.IncludeEntities[0], "note")])
		}
		for _, f := range filters {
			if f.col != nil {
				if f.op == "eq" && f.kind == 1 && f.col.byStr != nil {
					pick(f.col.byStr[f.s])
				} else if f.op == "eq" && f.kind == 3 {
					pick(f.col.byBool[iff(f.b, 1, 0)])
				} else {
					pick(f.col.present)
				}
			}
		}
		needProp := len(req.IncludeEntities) > 0
		if req.Mode == "graph_only" {
			c.items = make([]QueryItem, 0, min(len(g.docs), req.Limit))
		} else {
			c.hasDocIDs = true
		}
		visit := func(id uint32) bool {
			if acceptDoc(id, false, needProp) {
				if c.hasDocIDs {
					c.docIDs = append(c.docIDs, id)
				} else {
					emitGraph(id)
				}
			}
			return c.hasDocIDs || needProp || c.parentGroups != nil || len(c.items) < req.Limit
		}
		if hasSeed {
			for _, id := range seed {
				if !visit(id) {
					break
				}
			}
		} else {
			for i := range g.docs {
				if !visit(uint32(i)) {
					break
				}
			}
		}
		if needProp {
			c.propertyCounts = decodePropMask(g, &pc, extra)
		}
		return c, ctx.Err()
	}
	paths := slices.Collect(maps.Keys(c.depth))
	if req.Mode == "graph_only" {
		slices.SortFunc(paths, func(a, b string) int { return cmp.Or(cmp.Compare(c.depth[a], c.depth[b]), strings.Compare(a, b)) })
		c.items = make([]QueryItem, 0, min(len(paths), req.Limit))
	} else {
		slices.Sort(paths)
		c.hasDocIDs = true
	}
	c.entityCounts = map[string]int{}
	for _, p := range paths {
		if ctx.Err() != nil {
			return c, ctx.Err()
		}
		if id := g.pathToID[p]; acceptDoc(id, true, true) {
			if c.hasDocIDs {
				c.docIDs = append(c.docIDs, id)
			} else {
				emitGraph(id)
			}
		}
	}
	c.propertyCounts = decodePropMask(g, &pc, extra)
	return c, nil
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
	g, err := s.ensureFresh(ctx)
	if err != nil {
		return QueryResult{}, err
	}
	sp := req.Scope
	if req.Mode == "graph_only" && req.View == "" && sp.Folder == "" && sp.Combine == "" && sp.TreeScope == "" && !sp.EdgeFilter.active() &&
		len(req.Tags)+len(req.Where)+len(req.IncludeEntities)+len(req.ExcludeEntities) == 0 && !req.Enrich.Ancestors && req.Enrich.Related == 0 {
		if len(sp.Anchors) == 0 && sp.Direction == "" && sp.MaxDepth == 0 && req.Limit <= 100 {
			src := iff(req.IncludeSuperseded, g.defaultAllItems, g.defaultActiveItems)
			return QueryResult{Mode: "graph_only", Items: slices.Clone(src[:min(req.Limit, len(src))])}, ctx.Err()
		}
		if len(sp.Anchors) == 1 && (sp.Direction == "" || sp.Direction == ScopeSelf) && sp.MaxDepth >= 0 {
			id, ok := g.pathToID[sp.Anchors[0]]
			if !ok {
				return QueryResult{}, fmt.Errorf("%s: %w", sp.Anchors[0], sql.ErrNoRows)
			}
			d := &g.docs[id]
			if !req.IncludeSuperseded && d.superseded {
				return QueryResult{Mode: "graph_only", Items: []QueryItem{}, EntityCounts: map[string]int{}, PropertyCounts: map[string]int{}}, ctx.Err()
			}
			var pc [64]int
			var extra map[string]int
			addPropCounts(g, d, &pc, &extra)
			return QueryResult{Mode: "graph_only", Items: []QueryItem{{Hit: Hit{Path: d.Path, Title: d.Title, Score: 2}}},
				EntityCounts: map[string]int{cmp.Or(d.Entity, "note"): 1}, PropertyCounts: decodePropMask(g, &pc, extra)}, ctx.Err()
		}
	}
	// Only graph and keyword requests qualify, even when a vector service is configured.
	fkey, canCache := makeFastQueryKey(req)
	var slot0, slot1 uint64
	if canCache {
		h := maphash.Comparable(qHashSeed, fkey)
		slot0, slot1 = h&4095, (h+1)&4095
		for _, sl := range [2]uint64{slot0, slot1} {
			if e := s.qcache[sl].Load(); e != nil && e.rev == g.revision && e.stamp == g.stamp && e.key == fkey {
				return cloneQueryResult(e.res), ctx.Err()
			}
		}
	}
	c, err := s.candidates(ctx, g, req)
	result := QueryResult{Mode: req.Mode, Items: []QueryItem{}, EntityCounts: c.entityCounts, PropertyCounts: c.propertyCounts, ParentGroups: c.parentGroups}
	if err != nil {
		return result, err
	}
	if req.Mode == "graph_only" {
		result.Items = c.items
	} else {
		hits, err := s.retrieve(ctx, g, root, req, &c, vectors)
		if err != nil {
			return result, err
		}
		result.Items = mapSlice(hits, func(h Hit) QueryItem { return c.item(g, h) })
		slices.SortFunc(result.Items, func(a, b QueryItem) int {
			return cmp.Or(cmp.Compare(b.Score, a.Score), strings.Compare(a.Path, b.Path))
		})
		result.Items = result.Items[:min(req.Limit, len(result.Items))]
	}
	if req.Enrich.Ancestors && req.Mode != "graph_only" {
		parents := sp.EdgeFilter.matcher().inTree(sp.TreeScope)
		for i := range result.Items {
			if _, ok := g.pathToID[result.Items[i].Path]; ok {
				result.Items[i].Ancestors = g.ancestors(ctx, result.Items[i].Path, parents)
			}
		}
	}
	if req.Enrich.Related > 0 {
		if err := s.addRelated(ctx, g, result.Items, req.Enrich.Related, sp.EdgeFilter, req.Enrich.Relations, req.IncludeSuperseded); err != nil {
			return result, err
		}
	}
	if canCache && ctx.Err() == nil {
		if prev := s.qcache[slot0].Load(); prev != nil && prev.rev == g.revision && prev.stamp == g.stamp {
			s.qcache[slot1].Store(prev)
		}
		s.qcache[slot0].Store(&qCacheEntry{rev: g.revision, stamp: g.stamp, key: fkey, res: cloneQueryResult(result)})
	}
	return result, ctx.Err()
}
func (s *Store) retrieve(ctx context.Context, g *graphSnap, root string, req QueryRequest, c *candidates, vectors VectorSearcher) ([]Hit, error) {
	recall := iff(c.depth != nil || c.hasFolderRange || req.Mode == "hybrid" || req.Mode == "semantic", req.Limit*4, req.Limit)
	empty := (c.hasDocIDs && len(c.docIDs) == 0) || (c.unfilteredFolder && c.rangeLo >= c.rangeHi) || (c.allowed != nil && len(c.allowed) == 0)
	if req.Mode == "grep" {
		m, err := matcher(req.Q, req.Regex)
		if err != nil || empty {
			return nil, err
		}
		hits, err := s.grep(ctx, g, root, m, c.ensureAllowed(g), c.excluded, recall)
		for i, h := range hits {
			hits[i].Score = 1
			if id, ok := g.pathToID[h.Path]; ok {
				hits[i].Title = g.docs[id].Title
			}
		}
		return hits, err
	}
	var text, sem []Hit
	var err error
	if !empty && req.Mode != "semantic" {
		if text, err = s.keywordCandidates(ctx, g, req.Q, recall, c); err != nil {
			return nil, err
		}
	}
	if req.Mode == "keyword" {
		for i := range text {
			text[i].Score = 1 / float64(i+1)
		}
		return text, nil
	}
	allowed := c.ensureAllowed(g)
	if vectors == nil {
		err = ErrVectorsUnavailable
	} else {
		sem, err = vectors.Search(ctx, req.Q, recall, allowed)
	}
	if err != nil {
		if req.Mode != "hybrid" || (!errors.Is(err, ErrVectorsUnavailable) && !errors.Is(err, ErrVectorsNotReady)) {
			return nil, err
		}
		sem = nil
	}
	ranked := make(map[string]Hit, len(text)+len(sem))
	for _, list := range [][]Hit{text, sem} {
		for i, h := range list {
			if allowed == nil || allowed[h.Path] {
				if req.Mode == "hybrid" {
					if prev, ok := ranked[h.Path]; ok {
						h = prev
					} else {
						h.Score = 0
					}
					h.Score += 1 / float64(61+i)
				}
				ranked[h.Path] = h
			}
		}
	}
	return slices.Collect(maps.Values(ranked)), nil
}
func (s *Store) keyword(ctx context.Context, query string, limit int, allowedPaths map[string]bool) ([]Hit, error) {
	needle := strings.TrimSpace(query)
	if needle == "" || limit <= 0 || (allowedPaths != nil && len(allowedPaths) == 0) {
		return []Hit{}, nil
	}
	g, err := s.ensureFresh(ctx)
	if err != nil {
		return nil, err
	}
	canCache := allowedPaths == nil || len(allowedPaths) <= 64
	var key kwCacheKey
	var slot uint64
	if canCache {
		key = kwCacheKey{needle: needle, limit: limit}
		if allowedPaths != nil {
			key.paths, _ = dbsql.PathList(allowedPaths)
		}
		slot = maphash.Comparable(qHashSeed, key) & 255
		if e := s.kwcache[slot].Load(); e != nil && e.rev == g.revision && e.stamp == g.stamp && e.key == key {
			return slices.Clone(e.hits), ctx.Err()
		}
	}
	var c candidates
	if allowedPaths != nil {
		c.hasDocIDs = true
		if len(allowedPaths) < len(g.docs)/2 {
			for p, ok := range allowedPaths {
				if id, exists := g.pathToID[p]; ok && exists {
					c.docIDs = append(c.docIDs, id)
				}
			}
			slices.Sort(c.docIDs)
		} else {
			for i := range g.docs {
				if allowedPaths[g.docs[i].Path] {
					c.docIDs = append(c.docIDs, uint32(i))
				}
			}
		}
		if len(c.docIDs) == 0 {
			return []Hit{}, ctx.Err()
		}
	}
	hits, err := s.keywordCandidates(ctx, g, needle, limit, &c)
	if err == nil && canCache && len(hits) <= 100 {
		key.needle = strings.Clone(needle)
		s.kwcache[slot].Store(&kwCacheEntry{rev: g.revision, stamp: g.stamp, key: key, hits: slices.Clone(hits)})
	}
	return hits, err
}
func subRange(list []uint32, lo, hi uint32) []uint32 {
	if len(list) == 0 || list[len(list)-1] < lo || list[0] >= hi {
		return nil
	}
	start, end := 0, len(list)
	if list[0] < lo {
		start, _ = slices.BinarySearch(list, lo)
	}
	if list[len(list)-1] >= hi {
		off, _ := slices.BinarySearch(list[start:], hi)
		end = start + off
	}
	return list[start:end]
}
func intersectPostings(lists [][]uint32, visit func(id uint32, single bool) bool) {
	slices.SortFunc(lists, func(a, b []uint32) int { return cmp.Compare(len(a), len(b)) })
	base, others := lists[0], lists[1:]
	var cBuf [32]int
	cursors := cBuf[:min(len(others), len(cBuf))]
	if len(others) > len(cBuf) {
		cursors = make([]int, len(others))
	}
	single := len(base) == 1
outer:
	for _, id := range base {
		for k, other := range others {
			cur := cursors[k]
			for cur < len(other) && other[cur] < id {
				if other[min(len(other)-1, cur+8)] < id {
					off, _ := slices.BinarySearch(other[cur:], id)
					cur += off
					break
				}
				cur++
			}
			cursors[k] = cur
			if cur >= len(other) {
				break outer
			}
			if other[cur] != id {
				continue outer
			}
		}
		if !visit(id, single) {
			return
		}
	}
}
func (s *Store) keywordCandidates(ctx context.Context, g *graphSnap, query string, limit int, c *candidates) ([]Hit, error) {
	needle := strings.TrimSpace(query)
	if needle == "" || limit <= 0 || len(g.docs) == 0 {
		return []Hit{}, nil
	}
	lowerNeedle, lo, hi := strings.ToLower(needle), uint32(0), uint32(len(g.docs))
	if c.unfilteredFolder {
		lo, hi = c.rangeLo, c.rangeHi
	} else if c.hasDocIDs {
		if len(c.docIDs) == 0 {
			return []Hit{}, nil
		}
		lo, hi = c.docIDs[0], c.docIDs[len(c.docIDs)-1]+1
	}
	if lo >= hi {
		return []Hit{}, nil
	}
	var qBuf [32]uint64
	qTris := appendTrigrams(qBuf[:0], lowerNeedle)
	useBM25 := len(qTris) > 0
	if useBM25 {
		slices.Sort(qTris)
		qTris = slices.Compact(qTris)
	}
	type scoredDoc struct {
		id      uint32
		inTitle bool
		score   float64
	}
	better := func(a, b scoredDoc) bool {
		return iff(a.inTitle != b.inTitle, a.inTitle, iff(a.score != b.score, a.score > b.score, a.id < b.id))
	}
	var topBuf [32]scoredDoc
	top := topBuf[:0]
	if limit > len(topBuf) {
		top = make([]scoredDoc, 0, min(limit, 128))
	}
	consider := func(id uint32, single bool) bool {
		d := &g.docs[id]
		if c.unfilteredFolder && (d.superseded || (c.maxFolderDepth > 0 && int(d.slashCount-c.baseSlashes)+1 > c.maxFolderDepth)) {
			return true
		}
		inTitle := strings.Contains(d.lowerTitle, lowerNeedle)
		if len(top) == limit && !inTitle && top[limit-1].inTitle {
			return true
		}
		inContent := strings.Contains(d.lowerContent, lowerNeedle)
		inPath := !inTitle && !inContent && strings.Contains(d.lowerPath, lowerNeedle)
		if !inTitle && !inContent && !inPath {
			return true
		}
		var score float64
		if useBM25 {
			if single {
				score = 1
			} else {
				tf := iff(inContent, strings.Count(d.lowerContent, lowerNeedle), 0) + iff(inTitle, 2*strings.Count(d.lowerTitle, lowerNeedle), 0) + iff(inPath, 1, 0)
				score = float64(tf) * 2.2 / (float64(tf) + 1.2*(0.25+0.75*float64(d.runeLen)/g.avgRuneLen))
			}
		}
		cand := scoredDoc{id, inTitle, score}
		if len(top) < limit || better(cand, top[limit-1]) {
			if pos := sort.Search(len(top), func(i int) bool { return better(cand, top[i]) }); pos < limit {
				top = slices.Insert(top[:min(len(top), limit-1)], pos, cand)
			}
		}
		return true
	}
	if !useBM25 {
		if c.hasDocIDs {
			for _, id := range c.docIDs {
				consider(id, false)
			}
		} else {
			for id := lo; id < hi; id++ {
				consider(id, false)
			}
		}
	} else {
		triMap, spanLen := g.ensureTrigrams(), int(hi-lo)
		var listBuf [33][]uint32
		lists := listBuf[:0]
		if c.hasDocIDs {
			lists = append(lists, c.docIDs)
		}
		for _, t := range qTris {
			sub := subRange(triMap[t], lo, hi)
			if len(sub) == 0 {
				return []Hit{}, ctx.Err()
			}
			if c.hasDocIDs || len(sub) < spanLen {
				lists = append(lists, sub)
			}
		}
		if len(lists) == 0 {
			for id := lo; id < hi; id++ {
				consider(id, spanLen == 1)
			}
		} else {
			intersectPostings(lists, consider)
		}
	}
	return mapSlice(top, func(it scoredDoc) Hit {
		d := &g.docs[it.id]
		return Hit{Path: d.Path, Title: d.Title, Snippet: searchSnippetDoc(d, lowerNeedle)}
	}), ctx.Err()
}
func searchSnippetDoc(d *docNode, lowerNeedle string) string {
	body, folded := d.content[d.bodyStart:], d.lowerContent[d.bodyLowerOff:]
	at, start := strings.Index(folded, lowerNeedle), 0
	if at > 0 {
		start = max(0, utf8.RuneCountInString(folded[:at])-45)
	}
	words := strings.Fields(rangePrefix(body[len(rangePrefix(body, start)):], 135))
	if len(words) == 1 {
		return strings.Clone(words[0])
	}
	return strings.Join(words, " ")
}
func (s *Store) addRelated(ctx context.Context, g *graphSnap, items []QueryItem, hops int, filter EdgeFilter, relations []string, includeSuperseded bool) error {
	if len(items) == 0 {
		return nil
	}
	matches := filter.matcher()
	if len(relations) != 0 {
		base := matches
		matches = func(k edgeKind) bool { return base.allows(k) && slices.Contains(relations, k.relation) }
	}
	for i := range items {
		item := &items[i]
		g.walk(ctx, item.Path, ScopeNeighbors, hops, matches, includeSuperseded, func(via, peer string, depth int) bool {
			rel := RelatedNote{Path: peer, Title: g.docs[g.pathToID[peer]].Title, Via: via, Depth: depth}
			for _, pair := range [][2]string{{via, peer}, {peer, via}} {
				dir, kept := iff(pair[0] == via, EdgeOut, EdgeIn), 0
				for _, ev := range g.evidence[pair] {
					if k := ev.kind.Value(); matches.allows(k) {
						rel.Evidence = append(rel.Evidence, Evidence{ev.origin, pair[0], pair[1], dir, k.relation, k.hierarchy, k.scope, ev.snippet})
						if kept++; kept == 5 {
							break
						}
					}
				}
			}
			item.Related = append(item.Related, rel)
			return len(item.Related) < 50
		})
	}
	return ctx.Err()
}
func (s *Store) PackContext(ctx context.Context, root string, req ContextRequest, vectors VectorSearcher) (PackedContext, error) {
	req.MaxChars = iff(req.MaxChars == 0, 6000, req.MaxChars)
	if req.MaxChars < 1 || req.MaxChars > 50000 {
		return PackedContext{}, invalid("max_chars must be between 1 and 50000")
	}
	req.Query.Enrich.Ancestors, req.Query.Enrich.Related = true, cmp.Or(req.Query.Enrich.Related, 1)
	res, err := s.Query(ctx, root, req.Query, vectors)
	return packQuery(res, req.MaxChars), err
}
func packQuery(result QueryResult, budget int) PackedContext {
	var out strings.Builder
	rem := budget
	done := func(trunc bool) PackedContext { return PackedContext{result.Mode, out.String(), budget - rem, trunc} }
	add := func(line string) bool {
		if rem == 0 {
			return false
		}
		line = iff(out.Len() > 0, "\n"+line, line)
		if sz := utf8.RuneCountInString(line); sz <= rem {
			out.WriteString(line)
			rem -= sz
			return true
		}
		out.WriteString(rangePrefix(line, rem-1) + "…")
		rem = 0
		return false
	}
	label := func(p, t string) string {
		return iff(t == "", p, fmt.Sprintf("%s (%s)", strings.Join(strings.Fields(t), " "), p))
	}
	if len(result.Items) > 0 && !add("## Matches") {
		return done(true)
	}
	seen := map[string]bool{}
	for _, it := range result.Items {
		if !seen[it.Path] {
			seen[it.Path] = true
			if !add("- " + label(it.Path, it.Title) + iff(it.Snippet != "", " — "+strings.Join(strings.Fields(it.Snippet), " "), "")) {
				return done(true)
			}
		}
	}
	hasAnc, ancSeen := false, map[[2]string]bool{}
	for _, it := range result.Items {
		for _, anc := range it.Ancestors {
			if k := [2]string{it.Path, anc.Path}; !ancSeen[k] {
				ancSeen[k] = true
				if !hasAnc && !add("## Ancestors") {
					return done(true)
				}
				hasAnc = true
				lbl := iff(seen[anc.Path], anc.Path, label(anc.Path, anc.Title))
				seen[anc.Path] = true
				if !add(fmt.Sprintf("- %s ← %s (depth %d)", it.Path, lbl, anc.Depth)) {
					return done(true)
				}
			}
		}
	}
	hasEv, evSeen := false, map[Evidence]bool{}
	for _, it := range result.Items {
		for _, rel := range it.Related {
			for _, ev := range rel.Evidence {
				if ev.Direction = ""; !evSeen[ev] {
					evSeen[ev] = true
					if !hasEv && !add("## Related evidence") {
						return done(true)
					}
					hasEv = true
					if !add(fmt.Sprintf("- %s → %s [%s, %s] — %s", ev.Source, ev.Target, ev.Relation, ev.Origin, strings.Join(strings.Fields(ev.Snippet), " "))) {
						return done(true)
					}
				}
			}
		}
	}
	return done(false)
}
func rangePrefix(text string, runes int) string {
	for pos := range text {
		if runes == 0 {
			return text[:pos]
		}
		runes--
	}
	return text
}
