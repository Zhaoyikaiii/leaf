package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"theforest/cli/internal/model"
)

// Note 表示知识库中单个 Markdown 文件对应的图节点，rel_path 记录本地相对路径。
type Note struct {
	ent.Schema
}

func (Note) Fields() []ent.Field {
	return []ent.Field{
		field.String("record_key").Unique().Immutable(),
		field.String("rel_path").Unique(),
		field.String("note_id"),
		field.Enum("kind").GoType(model.NodeKind("")),
		field.String("title"),
		field.String("status").Optional().Nillable(),
		field.String("project").Optional().Nillable(),
		field.String("kanban").Optional().Nillable(),
		field.String("sprint").Optional().Nillable(),
		field.String("task").Optional().Nillable(),
		field.Enum("rule_scope").GoType(model.RuleScope("")).Optional().Nillable(),
		field.String("owner").Optional().Nillable(),
		field.String("assignee").Optional().Nillable(),
		field.Enum("decision").GoType(model.ApprovalDecision("")).Optional().Nillable(),
		field.String("from_agent").Optional().Nillable(),
		field.String("to_agent").Optional().Nillable(),
		field.JSON("tags", []string{}),
		field.JSON("rule_refs", []string{}),
		field.JSON("evidence_refs", []string{}),
		field.JSON("depends_on", []string{}),
		field.JSON("related", []string{}),
		field.JSON("next_files", []string{}),
		field.JSON("headings", []model.HeadingSummary{}),
		field.JSON("links", []model.LinkRef{}),
		field.Text("summary").Default(""),
		field.Text("content").Default(""),
		field.String("content_hash"),
		field.String("frontmatter_keys_hash").Default(""),
		field.Text("parse_warning").Optional().Nillable(),
		field.Text("frontmatter_json").Default("{}"),
		field.Time("indexed_at").Default(time.Now),
		field.Time("created_at").Optional().Nillable(),
		field.Time("updated_at").Optional().Nillable(),
	}
}

func (Note) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("outgoing_edges", RelationEdge.Type),
		edge.To("incoming_edges", RelationEdge.Type),
	}
}

func (Note) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("note_id"),
		index.Fields("kind"),
		index.Fields("project"),
		index.Fields("kanban"),
		index.Fields("sprint"),
		index.Fields("task"),
		index.Fields("status"),
		index.Fields("rule_scope"),
		index.Fields("created_at"),
		index.Fields("updated_at"),
	}
}
