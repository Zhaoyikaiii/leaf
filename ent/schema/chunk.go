package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type Chunk struct{ ent.Schema }

func (Chunk) Fields() []ent.Field {
	return []ent.Field{
		field.String("path"), field.Int("ordinal"), field.String("heading"), field.Text("content"), field.String("content_hash"),
	}
}
func (Chunk) Edges() []ent.Edge {
	return []ent.Edge{edge.From("note", Note.Type).Ref("chunks").Field("path").Unique().Required()}
}
func (Chunk) Indexes() []ent.Index {
	return []ent.Index{index.Fields("path", "ordinal").Unique(), index.Fields("content_hash")}
}
