package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

type Heading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line"`
}

// A note's identity is its unambiguous vault-relative path. Keep the SQLite
// column named path so full-text and vector queries use the same key.
type Note struct{ ent.Schema }

func (Note) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("path").NotEmpty(),
		field.String("title"), field.Text("content"), field.String("content_hash"),
		field.JSON("headings", []Heading{}),
	}
}
func (Note) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("links", Link.Type).Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("chunks", Chunk.Type).Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}
