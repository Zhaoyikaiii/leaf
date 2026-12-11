package index

import (
	"context"
	"database/sql"
)

// Neighbor is one adjacent file regardless of the number of mentions. Direction
// is relative to the requested file: out, in, or both.
type Neighbor struct {
	Path      string `json:"path"`
	Title     string `json:"title"`
	Direction string `json:"direction"`
}

type Neighbors struct {
	Items  []Neighbor `json:"items"`
	Total  int        `json:"total"`
	Offset int        `json:"offset"`
	Limit  int        `json:"limit"`
}

func (s *Store) Neighbors(ctx context.Context, path string, offset, limit int) (Neighbors, error) {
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
	id, found := g.paths[path]
	if !found {
		return page, sql.ErrNoRows
	}
	for neighbor, direction := range g.adjacent(id) {
		if page.Total >= page.Offset && len(page.Items) < page.Limit {
			node := g.nodes[neighbor]
			page.Items = append(page.Items, Neighbor{Path: node.Path, Title: node.Title, Direction: direction})
		}
		page.Total++
	}
	return page, ctx.Err()
}
