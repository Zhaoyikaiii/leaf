package index

import (
	"context"
	"database/sql"

	"leaf.local/app/internal/enum"
)

// Neighbor is one adjacent file regardless of the number of mentions. Direction
// is relative to the requested file: out, in, or both.
type Neighbor struct {
	Path      string             `json:"path"`
	Title     string             `json:"title"`
	Direction enum.EdgeDirection `json:"direction"`
}

type Neighbors struct {
	Items  []Neighbor `json:"items"`
	Total  int        `json:"total"`
	Offset int        `json:"offset"`
	Limit  int        `json:"limit"`
}

func (s *Store) Neighbors(ctx context.Context, path string, offset, limit int, filter EdgeFilter) (Neighbors, error) {
	if limit <= 0 {
		limit = 50
	}
	page := Neighbors{Items: []Neighbor{}, Offset: max(offset, 0), Limit: min(limit, 200)}
	g := s.graph
	g.mu.RLock()
	defer g.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return page, err
	}
	if _, found := g.nodes[path]; !found {
		return page, sql.ErrNoRows
	}
	for neighbor, direction := range g.adjacent(path, filter.matcher()) {
		if page.Total >= page.Offset && len(page.Items) < page.Limit {
			node := g.nodes[neighbor]
			page.Items = append(page.Items, Neighbor{Path: node.Path, Title: node.Title, Direction: direction})
		}
		page.Total++
	}
	return page, ctx.Err()
}
