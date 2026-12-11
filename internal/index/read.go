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
	n := Note{Path: row.Path, Title: row.Title, NodeType: row.NodeType, Content: row.Content, ContentHash: row.ContentHash, Links: []Link{}}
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
			Relation: l.Relation, Hierarchy: l.Hierarchy, IsHierarchy: l.IsHierarchy != 0, TreeScope: l.TreeScope,
			Label: l.Label, Raw: l.Raw, Fragment: l.Fragment, Target: l.Target,
			Status: l.Status, FragmentStatus: l.FragmentStatus, TargetLine: int(l.TargetLine),
		})
	}
	return n, tx.Commit()
}

func (s *Store) keyword(ctx context.Context, query string, limit int, allowed sql.NullString) ([]Hit, error) {
	needle := strings.TrimSpace(query)
	if needle == "" || limit <= 0 {
		return []Hit{}, nil
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := dbsql.New(tx)
	var paths []string
	if utf8.RuneCountInString(needle) >= 3 && !strings.ContainsRune(needle, '\x00') {
		phrase := `"` + strings.ReplaceAll(needle, `"`, `""`) + `"`
		paths, err = q.SearchFtsPaths(ctx, dbsql.SearchFtsPathsParams{Phrase: phrase, Needle: needle, Allowed: allowed, MaxHits: int64(limit)})
	} else {
		paths, err = q.SearchSubstringPaths(ctx, dbsql.SearchSubstringPathsParams{Needle: needle, Allowed: allowed, MaxHits: int64(limit)})
	}
	if err != nil {
		return nil, err
	}
	// Fetch one body at a time so matching many long notes does not keep them all in memory.
	hits := make([]Hit, 0, len(paths))
	for _, p := range paths {
		n, err := q.SearchResultContent(ctx, p)
		if err != nil {
			return nil, err
		}
		hits = append(hits, Hit{Path: p, Title: n.Title, Snippet: searchSnippet(n.Content, needle)})
	}
	return hits, tx.Commit()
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
	// Find the short excerpt on UTF-8 boundaries without making a []rune
	// copy of the entire note.
	first, last, runes := 0, len(body), 0
	for pos := range body {
		if runes == start {
			first = pos
		}
		if runes == start+135 {
			last = pos
			break
		}
		runes++
	}
	words := strings.Fields(body[first:last])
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
	start, ok := g.paths[path]
	if !ok {
		return nil, sql.ErrNoRows
	}
	spec := ScopeSpec{Direction: enum.ScopeAncestors, MaxDepth: 6}
	depths, err := g.reachable(ctx, start, spec, filter.matcher().inTree(scope))
	if err != nil {
		return nil, err
	}
	items := make([]Ancestor, 0, len(depths))
	for path, depth := range depths {
		items = append(items, Ancestor{Path: path, Title: g.nodes[g.paths[path]].Title, Depth: depth})
	}
	slices.SortFunc(items, func(a, b Ancestor) int {
		if order := cmp.Compare(b.Depth, a.Depth); order != 0 {
			return order
		}
		return cmp.Compare(a.Path, b.Path)
	})
	return items, ctx.Err()
}
