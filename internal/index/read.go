package index

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"leaf.local/app/internal/dbsql"
	"leaf.local/app/internal/enum"
)

func (s *Store) Note(ctx context.Context, path string) (Note, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Note{}, err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	row, err := q.ReadNote(ctx, path)
	if err != nil {
		return Note{}, err
	}
	n := Note{Path: row.Path, Title: row.Title, Entity: row.Entity, Content: row.Content, ContentHash: row.ContentHash, Links: []Link{}}
	if err := json.Unmarshal([]byte(row.Aliases), &n.Aliases); err != nil {
		return Note{}, err
	}
	if row.Properties != "{}" {
		if err := json.Unmarshal([]byte(row.Properties), &n.Properties); err != nil {
			return Note{}, err
		}
	}
	if err := json.Unmarshal([]byte(row.Tags), &n.Tags); err != nil {
		return Note{}, err
	}
	if err := json.Unmarshal([]byte(row.Headings), &n.Headings); err != nil {
		return Note{}, err
	}
	links, err := q.ReadLinks(ctx, path)
	if err != nil {
		return Note{}, err
	}
	for _, l := range links {
		n.Links = append(n.Links, Link{
			Origin: l.Origin, Source: l.Source, RawSource: l.RawSource, Snippet: l.Snippet, Kind: l.Kind,
			Relation: l.Relation, Hierarchy: l.Hierarchy, IsHierarchy: l.IsHierarchy, TreeScope: l.TreeScope,
			Label: l.Label, Raw: l.Raw, Fragment: l.Fragment, Target: l.Target,
			Status: l.Status, FragmentStatus: l.FragmentStatus, TargetLine: int(l.TargetLine),
		})
	}
	return n, tx.Commit()
}

type keywordKey struct {
	revision      int64
	needle, paths string
	limit         int
}

func (s *Store) keyword(ctx context.Context, query string, limit int, allowedPaths map[string]bool) ([]Hit, error) {
	needle := strings.TrimSpace(query)
	if needle == "" || limit <= 0 {
		return []Hit{}, nil
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// The revision and results must come from one snapshot, even when
	// another Leaf process writes the same index.
	rev, err := dbsql.New(tx).GraphRevision(ctx)
	if err != nil {
		return nil, err
	}
	key := keywordKey{revision: rev, needle: needle, limit: limit}
	stmt, scoped := dbsql.SearchSubstringPaths, dbsql.SearchScopedSubstringPaths
	args := []any{limit, needle}
	if utf8.RuneCountInString(needle) >= 3 && !strings.ContainsRune(needle, '\x00') {
		phrase := `"` + strings.ReplaceAll(needle, `"`, `""`) + `"`
		stmt, scoped = dbsql.SearchFtsPaths, dbsql.SearchScopedFtsPaths
		args = []any{phrase, limit, needle}
	}
	if allowedPaths != nil {
		key.paths, err = dbsql.PathList(allowedPaths)
		if err != nil {
			return nil, err
		}
		stmt, args = scoped, append(args, key.paths)
	}
	if hits := s.keywords.Get(key); hits != nil {
		return slices.Clone(hits), ctx.Err()
	}
	rows, err := tx.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits := make([]Hit, 0, min(limit, 25))
	for rows.Next() {
		var h Hit
		var content string
		if err := rows.Scan(&h.Path, &h.Title, &content); err != nil {
			return nil, err
		}
		h.Snippet = searchSnippet(content, needle)
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Retain only small lists of excerpts. Callers mutate scores for
	// ranking, so each gets its own slice.
	size := len(needle) + len(key.paths)
	for _, h := range hits {
		size += len(h.Title) + len(h.Snippet) + len(h.Path) + 80
	}
	if size <= 64<<10 {
		key.needle = strings.Clone(needle)
		s.keywords.Put(key, slices.Clone(hits))
	}
	return hits, ctx.Err()
}

func searchSnippet(content, needle string) string {
	_, base := frontmatter(content)
	body := content[base:]
	folded := strings.ToLower(body)
	at := strings.Index(folded, strings.ToLower(needle))
	start := 0
	if at > 0 {
		start = max(0, utf8.RuneCountInString(folded[:at])-45)
	}
	// Locate only the excerpt, without copying a long note into []rune.
	body = body[len(rangePrefix(body, start)):]
	words := strings.Fields(rangePrefix(body, 135))
	if len(words) == 1 {
		// A CJK paragraph often has no whitespace. Keep only the excerpt.
		return strings.Clone(words[0])
	}
	return strings.Join(words, " ")
}

type Ancestor struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Depth int    `json:"depth"`
}

// Ancestors returns each parent at its shortest distance, ordered from farthest
// to nearest. An empty scope traverses parent links in all trees.
func (s *Store) Ancestors(ctx context.Context, path, scope string, filter EdgeFilter) ([]Ancestor, error) {
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, ok := g.nodes[path]; !ok {
		return nil, sql.ErrNoRows
	}
	return g.ancestors(ctx, path, filter.matcher().inTree(scope)), ctx.Err()
}

func (g *adjacency) ancestors(ctx context.Context, path string, parents edgeMatch) []Ancestor {
	items := []Ancestor{}
	g.walk(ctx, path, enum.ScopeAncestors, 6, parents, true, func(_, p string, depth int) bool {
		items = append(items, Ancestor{Path: p, Title: g.nodes[p].Title, Depth: depth})
		return true
	})
	slices.SortFunc(items, func(a, b Ancestor) int {
		return cmp.Or(cmp.Compare(b.Depth, a.Depth), strings.Compare(a.Path, b.Path))
	})
	return items
}
