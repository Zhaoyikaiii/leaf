package model

import (
	"fmt"
	"slices"
	"strings"
)

// NodeKind 定义知识库图谱中节点的强类型分类，直接映射为 Ent Enum。
type NodeKind string

const (
	NodeKindNote     NodeKind = "note"
	NodeKindRule     NodeKind = "rule"
	NodeKindProject  NodeKind = "project"
	NodeKindKanban   NodeKind = "kanban"
	NodeKindSprint   NodeKind = "sprint"
	NodeKindTask     NodeKind = "task"
	NodeKindEvidence NodeKind = "evidence"
	NodeKindHandoff  NodeKind = "handoff"
	NodeKindApproval NodeKind = "approval"
)

func (NodeKind) Values() []string {
	return []string{
		string(NodeKindNote),
		string(NodeKindRule),
		string(NodeKindProject),
		string(NodeKindKanban),
		string(NodeKindSprint),
		string(NodeKindTask),
		string(NodeKindEvidence),
		string(NodeKindHandoff),
		string(NodeKindApproval),
	}
}

func ParseNodeKind(raw string) (NodeKind, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return NodeKindNote, nil
	}
	if !slices.Contains(NodeKind("").Values(), v) {
		return "", fmt.Errorf("invalid node kind %q (allowed: %s)", raw, strings.Join(NodeKind("").Values(), ", "))
	}
	return NodeKind(v), nil
}

// RelationKind 定义图谱有向边的强类型关系，直接映射为 Ent Enum。
type RelationKind string

const (
	RelationLinksTo     RelationKind = "links_to"
	RelationBelongsTo   RelationKind = "belongs_to"
	RelationGovernedBy  RelationKind = "governed_by"
	RelationEvidencedBy RelationKind = "evidenced_by"
	RelationDependsOn   RelationKind = "depends_on"
	RelationHandedOffBy RelationKind = "handed_off_by"
	RelationReviewedBy  RelationKind = "reviewed_by"
)

func (RelationKind) Values() []string {
	return []string{
		string(RelationLinksTo),
		string(RelationBelongsTo),
		string(RelationGovernedBy),
		string(RelationEvidencedBy),
		string(RelationDependsOn),
		string(RelationHandedOffBy),
		string(RelationReviewedBy),
	}
}

// ApprovalDecision 定义审批节点的强类型结论，直接映射为 Ent Enum。
type ApprovalDecision string

const (
	ApprovalPending          ApprovalDecision = "pending"
	ApprovalApproved         ApprovalDecision = "approved"
	ApprovalChangesRequested ApprovalDecision = "changes_requested"
)

func (ApprovalDecision) Values() []string {
	return []string{
		string(ApprovalPending),
		string(ApprovalApproved),
		string(ApprovalChangesRequested),
	}
}

func ParseApprovalDecision(raw string) (ApprovalDecision, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if !slices.Contains(ApprovalDecision("").Values(), v) {
		return "", fmt.Errorf("invalid approval decision %q (allowed: %s)", raw, strings.Join(ApprovalDecision("").Values(), ", "))
	}
	return ApprovalDecision(v), nil
}

// RuleScope 定义规则节点的生效范围，直接映射为 Ent Enum。
type RuleScope string

const (
	RuleScopeGlobal  RuleScope = "global"
	RuleScopeProject RuleScope = "project"
	RuleScopeSprint  RuleScope = "sprint"
	RuleScopeTask    RuleScope = "task"
)

func (RuleScope) Values() []string {
	return []string{
		string(RuleScopeGlobal),
		string(RuleScopeProject),
		string(RuleScopeSprint),
		string(RuleScopeTask),
	}
}

func ParseRuleScope(raw string) (RuleScope, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if !slices.Contains(RuleScope("").Values(), v) {
		return "", fmt.Errorf("invalid rule scope %q (allowed: %s)", raw, strings.Join(RuleScope("").Values(), ", "))
	}
	return RuleScope(v), nil
}

// LinkKind 定义文档链接来源类型，直接映射为 Ent Enum。
type LinkKind string

const (
	LinkKindWikilink LinkKind = "wikilink"
	LinkKindMarkdown LinkKind = "markdown"
	LinkKindRelated  LinkKind = "related"
)

func (LinkKind) Values() []string {
	return []string{
		string(LinkKindWikilink),
		string(LinkKindMarkdown),
		string(LinkKindRelated),
	}
}
