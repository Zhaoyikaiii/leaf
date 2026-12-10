package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"theforest/cli/internal/model"
)

// RelationEdge 表示两个 Note 节点之间的强类型有向边。
type RelationEdge struct {
	ent.Schema
}

func (RelationEdge) Fields() []ent.Field {
	return []ent.Field{
		field.Enum("relation").GoType(model.RelationKind("")),
		field.String("label").Optional().Nillable(),
		field.Enum("link_kind").GoType(model.LinkKind("")).Optional().Nillable(),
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
