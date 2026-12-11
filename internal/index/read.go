package index

import (
	"context"
	"database/sql"

	"leaf.local/app/ent"
	"leaf.local/app/ent/link"
	"leaf.local/app/ent/note"
)

func (s *Store) Graph(ctx context.Context) (Graph, error) {
	g := Graph{Nodes: []Node{}, Edges: []Edge{}}
	tx, err := s.client.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return g, err
	}
	defer tx.Rollback()
	ns, err := tx.Note.Query().Select(note.FieldID, note.FieldTitle).Order(note.ByID()).All(ctx)
	if err != nil {
		return g, err
	}
	for _, n := range ns {
		g.Nodes = append(g.Nodes, Node{Path: n.ID, Title: n.Title})
	}
	// Distinct source-target pairs collapse repeated mentions. The Note API
	// exposes each occurrence, including self-anchors and unresolved targets.
	var pairs []struct{ Source, Target string }
	err = tx.Link.Query().Where(link.TargetNEQ("")).Order(link.BySource(), link.ByTarget()).Unique(true).Select(link.FieldSource, link.FieldTarget).Scan(ctx, &pairs)
	if err != nil {
		return g, err
	}
	for _, p := range pairs {
		if p.Source != p.Target {
			g.Edges = append(g.Edges, Edge{Source: p.Source, Target: p.Target, Relation: "links_to"})
		}
	}
	return g, tx.Commit()
}

func (s *Store) Note(ctx context.Context, path string) (Note, error) {
	var n Note
	tx, err := s.client.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return n, err
	}
	defer tx.Rollback()
	row, err := tx.Note.Query().Where(note.IDEQ(path)).WithLinks(func(q *ent.LinkQuery) { q.Order(link.ByOrdinal()) }).Only(ctx)
	if ent.IsNotFound(err) {
		return n, sql.ErrNoRows
	}
	if err != nil {
		return n, err
	}
	n = Note{Path: row.ID, Title: row.Title, Content: row.Content, Headings: row.Headings, Links: []Link{}}
	for _, l := range row.Edges.Links {
		n.Links = append(n.Links, Link{Kind: l.Kind, Label: l.Label, Raw: l.Raw, Fragment: l.Fragment, Target: l.Target, Status: l.Status, FragmentStatus: l.FragmentStatus, TargetLine: l.TargetLine})
	}
	return n, tx.Commit()
}
