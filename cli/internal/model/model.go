package model

import (
	"slices"
	"strings"
	"time"
)

type VaultConfig struct {
	Vault     VaultMeta       `toml:"vault" json:"vault"`
	Sync      SyncConfig      `toml:"sync" json:"sync"`
	Index     IndexConfig     `toml:"index" json:"index"`
	Embedding EmbeddingConfig `toml:"embedding" json:"embedding"`
	Schema    SchemaConfig    `toml:"schema" json:"schema"`
	Kanban    KanbanConfig    `toml:"kanban" json:"kanban"`
	Workflow  WorkflowConfig  `toml:"workflow" json:"workflow"`
}

type VaultMeta struct {
	Name string `toml:"name" json:"name"`
}

type SyncConfig struct {
	Remote     string `toml:"remote" json:"remote"`
	Branch     string `toml:"branch" json:"branch"`
	AutoPull   bool   `toml:"auto_pull" json:"auto_pull"`
	AutoKanban bool   `toml:"auto_kanban" json:"auto_kanban"`
}

type IndexConfig struct {
	DBPath     string   `toml:"db_path" json:"db_path"`
	IgnoreDirs []string `toml:"ignore_dirs" json:"ignore_dirs"`
}

type EmbeddingConfig struct {
	Enabled            bool   `toml:"enabled" json:"enabled"`
	Model              string `toml:"model" json:"model"`
	ModelDir           string `toml:"model_dir" json:"model_dir"`
	IdleTimeoutSeconds int    `toml:"idle_timeout_seconds" json:"idle_timeout_seconds"`
}

type SchemaConfig struct {
	DefaultProjectDir   string          `toml:"default_project_dir" json:"default_project_dir"`
	DefaultKnowledgeDir string          `toml:"default_knowledge_dir" json:"default_knowledge_dir"`
	DefaultLifeDir      string          `toml:"default_life_dir" json:"default_life_dir"`
	DefaultInboxDir     string          `toml:"default_inbox_dir" json:"default_inbox_dir"`
	DefaultRuleDir      string          `toml:"default_rule_dir" json:"default_rule_dir"`
	DefaultKanbanPath   string          `toml:"default_kanban_path" json:"default_kanban_path"`
	Frontmatter         FrontmatterKeys `toml:"frontmatter" json:"frontmatter"`
}

type FrontmatterKeys struct {
	KindKey      string `toml:"kind_key" json:"kind_key"`
	IDKey        string `toml:"id_key" json:"id_key"`
	TitleKey     string `toml:"title_key" json:"title_key"`
	StatusKey    string `toml:"status_key" json:"status_key"`
	ProjectKey   string `toml:"project_key" json:"project_key"`
	KanbanKey    string `toml:"kanban_key" json:"kanban_key"`
	SprintKey    string `toml:"sprint_key" json:"sprint_key"`
	TaskKey      string `toml:"task_key" json:"task_key"`
	RulesKey     string `toml:"rules_key" json:"rules_key"`
	ScopeKey     string `toml:"scope_key" json:"scope_key"`
	TagsKey      string `toml:"tags_key" json:"tags_key"`
	OwnerKey     string `toml:"owner_key" json:"owner_key"`
	AssigneeKey  string `toml:"assignee_key" json:"assignee_key"`
	DecisionKey  string `toml:"decision_key" json:"decision_key"`
	FromAgentKey string `toml:"from_agent_key" json:"from_agent_key"`
	ToAgentKey   string `toml:"to_agent_key" json:"to_agent_key"`
	EvidenceKey  string `toml:"evidence_key" json:"evidence_key"`
	DependsOnKey string `toml:"depends_on_key" json:"depends_on_key"`
	RelatedKey   string `toml:"related_key" json:"related_key"`
	NextFilesKey string `toml:"next_files_key" json:"next_files_key"`
	CreatedAtKey string `toml:"created_at_key" json:"created_at_key"`
	UpdatedAtKey string `toml:"updated_at_key" json:"updated_at_key"`
	ProducerKey  string `toml:"producer_key" json:"producer_key"`
	CommandKey   string `toml:"command_key" json:"command_key"`
	ResultKey    string `toml:"result_key" json:"result_key"`
	ArtifactsKey string `toml:"artifacts_key" json:"artifacts_key"`
	ReviewerKey  string `toml:"reviewer_key" json:"reviewer_key"`
}

type WorkflowConfig struct {
	AutoApprove AutoApproveConfig `toml:"auto_approve" json:"auto_approve"`
}

type AutoApproveConfig struct {
	Enabled               bool     `toml:"enabled" json:"enabled"`
	AllowedTags           []string `toml:"allowed_tags" json:"allowed_tags"`
	DeniedTags            []string `toml:"denied_tags" json:"denied_tags"`
	RequirePassedEvidence bool     `toml:"require_passed_evidence" json:"require_passed_evidence"`
}

type KanbanConfig struct {
	DefaultLane          string             `toml:"default_lane" json:"default_lane"`
	ApprovalRequestState string             `toml:"approval_request_status" json:"approval_request_status"`
	ApprovedTaskStatus   string             `toml:"approved_task_status" json:"approved_task_status"`
	RejectedTaskStatus   string             `toml:"rejected_task_status" json:"rejected_task_status"`
	Lanes                []KanbanLaneConfig `toml:"lanes" json:"lanes"`
}

type KanbanLaneConfig struct {
	Name    string   `toml:"name" json:"name"`
	Status  string   `toml:"status" json:"status"`
	Aliases []string `toml:"aliases" json:"aliases"`
	Done    bool     `toml:"done" json:"done"`
}

func (lane KanbanLaneConfig) MatchesStatus(status string) bool {
	status = strings.TrimSpace(status)
	matches := func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), status) }
	return status != "" && (matches(lane.Status) || slices.ContainsFunc(lane.Aliases, matches))
}

func (board KanbanConfig) TodoLane() KanbanLaneConfig {
	var fallback KanbanLaneConfig
	for _, lane := range board.Lanes {
		if strings.EqualFold(strings.TrimSpace(lane.Status), "todo") {
			return lane
		}
		if strings.EqualFold(strings.TrimSpace(lane.Name), strings.TrimSpace(board.DefaultLane)) {
			fallback = lane
		}
	}
	return fallback
}

func (board KanbanConfig) IsDone(status string) bool {
	return slices.ContainsFunc(board.Lanes, func(lane KanbanLaneConfig) bool {
		return lane.Done && lane.MatchesStatus(status)
	})
}

type Heading struct {
	Level     int    `json:"level"`
	Text      string `json:"text"`
	Line      int    `json:"line"`
	ByteStart int    `json:"byte_start"`
	ByteEnd   int    `json:"byte_end"`
	BodyStart int    `json:"-"` // First byte after the heading's source lines.
}

type HeadingSummary struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line"`
}

type LinkRef struct {
	Target  string   `json:"target"`
	Display string   `json:"display"`
	Kind    LinkKind `json:"kind"`
}

type ParsedNote struct {
	CreatedAt    *time.Time        `json:"created_at,omitempty"`
	UpdatedAt    *time.Time        `json:"updated_at,omitempty"`
	RelPath      string            `json:"rel_path"`
	ContentHash  string            `json:"content_hash"`
	NoteID       string            `json:"note_id"`
	Kind         NodeKind          `json:"kind"`
	Title        string            `json:"title"`
	Status       *string           `json:"status"`
	Project      *string           `json:"project"`
	Kanban       *string           `json:"kanban"`
	Sprint       *string           `json:"sprint"`
	Task         *string           `json:"task"`
	RuleScope    *RuleScope        `json:"rule_scope"`
	Owner        *string           `json:"owner"`
	Assignee     *string           `json:"assignee"`
	Decision     *ApprovalDecision `json:"decision"`
	FromAgent    *string           `json:"from_agent"`
	ToAgent      *string           `json:"to_agent"`
	Tags         []string          `json:"tags"`
	RuleRefs     []string          `json:"rule_refs"`
	EvidenceRefs []string          `json:"evidence_refs"`
	DependsOn    []string          `json:"depends_on"`
	Related      []string          `json:"related"`
	NextFiles    []string          `json:"next_files"`
	Headings     []Heading         `json:"headings"`
	Links        []LinkRef         `json:"links"`
	Summary      string            `json:"summary"`
	Content      string            `json:"content"`
	Frontmatter  map[string]any    `json:"frontmatter"`
}

type NoteSummary struct {
	CreatedAt   *time.Time        `json:"created_at,omitempty"`
	UpdatedAt   *time.Time        `json:"updated_at,omitempty"`
	RecordKey   string            `json:"record_key"`
	RelPath     string            `json:"rel_path"`
	NoteID      string            `json:"note_id"`
	Kind        NodeKind          `json:"kind"`
	Title       string            `json:"title"`
	Status      *string           `json:"status"`
	Project     *string           `json:"project"`
	Kanban      *string           `json:"kanban"`
	Sprint      *string           `json:"sprint"`
	Task        *string           `json:"task"`
	RuleScope   *RuleScope        `json:"rule_scope"`
	Assignee    *string           `json:"assignee"`
	Decision    *ApprovalDecision `json:"decision"`
	FromAgent   *string           `json:"from_agent"`
	ToAgent     *string           `json:"to_agent"`
	Tags        []string          `json:"tags"`
	Headings    []HeadingSummary  `json:"headings"`
	Summary     string            `json:"summary"`
	ContentHash string            `json:"content_hash"`
}

type NoteDetail struct {
	NoteSummary
	Owner        *string        `json:"owner"`
	RuleRefs     []string       `json:"rule_refs"`
	EvidenceRefs []string       `json:"evidence_refs"`
	DependsOn    []string       `json:"depends_on"`
	Related      []string       `json:"related"`
	NextFiles    []string       `json:"next_files"`
	Frontmatter  map[string]any `json:"frontmatter"`
	Content      string         `json:"content"`
}

type SyncReport struct {
	ChunksEmbedded  int           `json:"chunks_embedded,omitempty"`
	Warnings        []SyncWarning `json:"warnings,omitempty"`
	Added           int           `json:"added"`
	Updated         int           `json:"updated"`
	Deleted         int           `json:"deleted"`
	Unchanged       int           `json:"unchanged"`
	TotalNotes      int           `json:"total_notes"`
	EdgesWritten    int           `json:"edges_written"`
	UnresolvedLinks int           `json:"unresolved_links"`
	FullRebuild     bool          `json:"full_rebuild"`
	DurationMS      int64         `json:"duration_ms"`
}

type SemanticRecommendation struct {
	Note           NoteSummary `json:"note"`
	Score          float32     `json:"score"`
	MatchedHeading string      `json:"matched_heading"`
}

type LinkSuggestion struct {
	FromNoteID  string  `json:"from_note_id"`
	FromRelPath string  `json:"from_rel_path"`
	ToNoteID    string  `json:"to_note_id"`
	ToRelPath   string  `json:"to_rel_path"`
	ToTitle     string  `json:"to_title"`
	Score       float32 `json:"score"`
}

type SyncWarning struct {
	RelPath string `json:"rel_path"`
	Error   string `json:"error"`
}

type IndexStats struct {
	TotalNotes int                  `json:"total_notes"`
	ByKind     map[NodeKind]int     `json:"by_kind"`
	TotalEdges int                  `json:"total_edges"`
	ByEdge     map[RelationKind]int `json:"by_edge"`
}

type SearchFilter struct {
	ReadyOnly bool     `json:"ready_only,omitempty" jsonschema:"Only return tasks in the todo lane whose declared dependencies all resolve to tasks in done lanes."`
	Query     string   `json:"query,omitempty"`
	Kind      NodeKind `json:"kind,omitempty"`
	Project   string   `json:"project,omitempty"`
	Kanban    string   `json:"kanban,omitempty"`
	Sprint    string   `json:"sprint,omitempty"`
	Task      string   `json:"task,omitempty"`
	Status    string   `json:"status,omitempty"`
	Tag       string   `json:"tag,omitempty"`
	Limit     int      `json:"limit,omitempty"`
}

type GraphEdgeView struct {
	Relation  RelationKind `json:"relation"`
	Direction string       `json:"direction"`
	FromID    string       `json:"from_id"`
	ToID      string       `json:"to_id"`
	FromKey   string       `json:"from_key"`
	ToKey     string       `json:"to_key"`
	Label     *string      `json:"label"`
}

type GraphResult struct {
	Root  NoteSummary     `json:"root"`
	Depth int             `json:"depth"`
	Nodes []NoteSummary   `json:"nodes"`
	Edges []GraphEdgeView `json:"edges"`
}

func parseWorkflowDate(value string) time.Time {
	date, err := time.Parse(time.RFC3339, value)
	if err != nil {
		date, _ = time.Parse(time.DateOnly, value)
	}
	return date
}

// WorkflowDate uses creation time for handoffs and the last update for approvals.
// Older notes record these events in headings or the initial request paragraph.
func WorkflowDate(kind NodeKind, createdAt, updatedAt *time.Time, headings []HeadingSummary, summary string) time.Time {
	primary, fallback := updatedAt, createdAt
	if kind == NodeKindHandoff {
		primary, fallback = createdAt, updatedAt
	}
	if primary != nil {
		return *primary
	}
	if fallback != nil {
		return *fallback
	}
	for _, h := range slices.Backward(headings) {
		label, stamp, ok := strings.Cut(h.Text, " · ")
		if h.Level != 2 || !ok {
			continue
		}
		handoff := kind == NodeKindHandoff && (label == "Handoff time" || label == "交接时间")
		approval := kind == NodeKindApproval && slices.Contains([]string{"Approval decision", "Approval resubmitted", "审批记录", "重新提交审批"}, label)
		if !handoff && !approval {
			continue
		}
		if date := parseWorkflowDate(stamp); !date.IsZero() {
			return date
		}
	}
	if kind == NodeKindApproval {
		for _, prefix := range []string{"Submitted at: ", "提交时间："} {
			if stamp, ok := strings.CutPrefix(summary, prefix); ok {
				return parseWorkflowDate(stamp)
			}
		}
	}
	return time.Time{}
}
