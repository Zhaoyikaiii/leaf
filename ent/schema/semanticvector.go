// Package schema contains the entities persisted in the local SQLite index.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// SemanticVector is a reusable encoding of identical text under a specific
// local model. Multiple notes and chunk ordinals may refer to its content hash.
type SemanticVector struct{ ent.Schema }

func (SemanticVector) Fields() []ent.Field {
	return []ent.Field{
		field.String("model_key").NotEmpty(),
		field.String("content_hash").NotEmpty(),
		field.Bytes("vector"),
	}
}

func (SemanticVector) Indexes() []ent.Index {
	return []ent.Index{index.Fields("model_key", "content_hash").Unique()}
}
