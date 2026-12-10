package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// RelationEdge 表示两个 Note 节点之间的有向图关系边。
type RelationEdge struct {
	ent.Schema
}

func (RelationEdge) Fields() []ent.Field {
	return []ent.Field{
		field.String("relation"),
		field.String("label").Optional().Nillable(),
		field.String("link_kind").Optional().Nillable(),
	}
}

func (RelationEdge) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("from_note", Note.Type).
			Ref("outgoing_edges").
			Unique().
			Required(),
		edge.From("to_note", Note.Type).
			Ref("incoming_edges").
			Unique().
			Required(),
	}
}

func (RelationEdge) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("relation"),
		index.Fields("relation").Edges("from_note"),
		index.Fields("relation").Edges("to_note"),
	}
}
