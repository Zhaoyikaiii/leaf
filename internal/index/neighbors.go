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

// The two covering-index ranges visit only this file's outbound and inbound
// occurrences. Materialize the distinct neighbors once for both count and page.
// The left join retains the count on an empty page; a missing root has no row.
const neighborsSQL = `
WITH directed AS (
    SELECT DISTINCT target AS path, 'out' AS dir
    FROM links WHERE source=?1 AND target<>'' AND target<>?1
    UNION ALL
    SELECT DISTINCT source AS path, 'in' AS dir
    FROM links WHERE target=?1 AND source<>?1
), adjacent AS MATERIALIZED (
    SELECT path, CASE WHEN min(dir)=max(dir) THEN min(dir) ELSE 'both' END AS dir
    FROM directed GROUP BY path
), page AS (
    SELECT path,dir FROM adjacent ORDER BY path LIMIT ?2 OFFSET ?3
)
SELECT totals.n, page.path, neighbor.title, page.dir
FROM notes root CROSS JOIN (SELECT count(*) AS n FROM adjacent) totals
LEFT JOIN page ON true LEFT JOIN notes neighbor ON neighbor.path=page.path
WHERE root.path=?1 ORDER BY page.path`

func (s *Store) Neighbors(ctx context.Context, path string, offset, limit int) (Neighbors, error) {
	if limit <= 0 {
		limit = 50
	}
	page := Neighbors{Items: []Neighbor{}, Offset: max(offset, 0), Limit: min(limit, 200)}
	rows, err := s.db.QueryContext(ctx, neighborsSQL, path, page.Limit, page.Offset)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		found = true
		var p, t, d sql.NullString
		if err = rows.Scan(&page.Total, &p, &t, &d); err != nil {
			return page, err
		}
		if p.Valid {
			page.Items = append(page.Items, Neighbor{Path: p.String, Title: t.String, Direction: d.String})
		}
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if !found {
		return page, sql.ErrNoRows
	}
	return page, nil
}
