package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Each occurrence keeps its unresolved spelling even if no destination exists.
type Link struct{ ent.Schema }

func (Link) Fields() []ent.Field {
	return []ent.Field{
		field.String("source"), field.Int("ordinal"),
		field.String("kind"), field.String("label"), field.String("raw"), field.String("fragment"),
		field.String("target").Default(""), field.String("status").Default(""),
		field.String("fragment_status").Default(""), field.Int("target_line").Default(0),
	}
}
func (Link) Edges() []ent.Edge {
	return []ent.Edge{edge.From("note", Note.Type).Ref("links").Field("source").Unique().Required()}
}
func (Link) Indexes() []ent.Index {
	return []ent.Index{index.Fields("source", "ordinal").Unique(), index.Fields("source", "target"), index.Fields("target", "source")}
}
