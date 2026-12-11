package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

// A database belongs to the single root recorded at ID 1.
type Vault struct{ ent.Schema }

func (Vault) Fields() []ent.Field {
	return []ent.Field{field.Int("id"), field.String("root").NotEmpty()}
}
