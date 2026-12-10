package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

// BoardBaseline preserves the last applied or rendered board across index-only syncs.
// Its key is the vault-relative path, independent of rebuildable Note row IDs.
type BoardBaseline struct{ ent.Schema }

func (BoardBaseline) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("rel_path").Immutable(),
		field.String("content_hash"),
		field.Text("content"),
	}
}
