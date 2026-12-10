package model

type VaultConfig struct {
	Vault  VaultMeta    `toml:"vault" json:"vault"`
	Sync   SyncConfig   `toml:"sync" json:"sync"`
	Index  IndexConfig  `toml:"index" json:"index"`
	Schema SchemaConfig `toml:"schema" json:"schema"`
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

type SchemaConfig struct {
	DefaultProjectDir   string          `toml:"default_project_dir" json:"default_project_dir"`
	DefaultKnowledgeDir string          `toml:"default_knowledge_dir" json:"default_knowledge_dir"`
	DefaultLifeDir      string          `toml:"default_life_dir" json:"default_life_dir"`
	DefaultInboxDir     string          `toml:"default_inbox_dir" json:"default_inbox_dir"`
	DefaultKanbanPath   string          `toml:"default_kanban_path" json:"default_kanban_path"`
	Frontmatter         FrontmatterKeys `toml:"frontmatter" json:"frontmatter"`
}

type FrontmatterKeys struct {
	KindKey      string `toml:"kind_key" json:"kind_key"`
	IDKey        string `toml:"id_key" json:"id_key"`
	StatusKey    string `toml:"status_key" json:"status_key"`
	ProjectKey   string `toml:"project_key" json:"project_key"`
	SprintKey    string `toml:"sprint_key" json:"sprint_key"`
	TaskKey      string `toml:"task_key" json:"task_key"`
	TagsKey      string `toml:"tags_key" json:"tags_key"`
	OwnerKey     string `toml:"owner_key" json:"owner_key"`
	AssigneeKey  string `toml:"assignee_key" json:"assignee_key"`
	EvidenceKey  string `toml:"evidence_key" json:"evidence_key"`
	DependsOnKey string `toml:"depends_on_key" json:"depends_on_key"`
	RelatedKey   string `toml:"related_key" json:"related_key"`
}

type Heading struct {
	Level     int    `json:"level"`
	Text      string `json:"text"`
	Line      int    `json:"line"`
	ByteStart int    `json:"byte_start"`
	ByteEnd   int    `json:"byte_end"`
}

type HeadingSummary struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line"`
}

type LinkKind string

const (
	LinkKindWikilink LinkKind = "wikilink"
	LinkKindMarkdown LinkKind = "markdown"
)

type LinkRef struct {
	Target  string   `json:"target"`
	Display string   `json:"display"`
	Kind    LinkKind `json:"kind"`
}

type ParsedNote struct {
	RelPath      string         `json:"rel_path"`
	ContentHash  string         `json:"content_hash"`
	NoteID       string         `json:"note_id"`
	Kind         string         `json:"kind"`
	Title        string         `json:"title"`
	Status       *string        `json:"status"`
	Project      *string        `json:"project"`
	Sprint       *string        `json:"sprint"`
	Task         *string        `json:"task"`
	Owner        *string        `json:"owner"`
	Assignee     *string        `json:"assignee"`
	Decision     *string        `json:"decision"`
	FromAgent    *string        `json:"from_agent"`
	ToAgent      *string        `json:"to_agent"`
	Tags         []string       `json:"tags"`
	EvidenceRefs []string       `json:"evidence_refs"`
	DependsOn    []string       `json:"depends_on"`
	Related      []string       `json:"related"`
	NextFiles    []string       `json:"next_files"`
	Headings     []Heading      `json:"headings"`
	Links        []LinkRef      `json:"links"`
	Summary      string         `json:"summary"`
	Content      string         `json:"content"`
	Frontmatter  map[string]any `json:"frontmatter"`
}

type NoteSummary struct {
	RecordKey   string           `json:"record_key"`
	RelPath     string           `json:"rel_path"`
	NoteID      string           `json:"note_id"`
	Kind        string           `json:"kind"`
	Title       string           `json:"title"`
	Status      *string          `json:"status"`
	Project     *string          `json:"project"`
	Sprint      *string          `json:"sprint"`
	Task        *string          `json:"task"`
	Assignee    *string          `json:"assignee"`
	Decision    *string          `json:"decision"`
	FromAgent   *string          `json:"from_agent"`
	ToAgent     *string          `json:"to_agent"`
	Tags        []string         `json:"tags"`
	Headings    []HeadingSummary `json:"headings"`
	Summary     string           `json:"summary"`
	ContentHash string           `json:"content_hash"`
}

type NoteDetail struct {
	NoteSummary
	Owner        *string        `json:"owner"`
	EvidenceRefs []string       `json:"evidence_refs"`
	DependsOn    []string       `json:"depends_on"`
	Related      []string       `json:"related"`
	NextFiles    []string       `json:"next_files"`
	Frontmatter  map[string]any `json:"frontmatter"`
	Content      string         `json:"content"`
}

type SyncReport struct {
	Added           int   `json:"added"`
	Updated         int   `json:"updated"`
	Deleted         int   `json:"deleted"`
	Unchanged       int   `json:"unchanged"`
	TotalNotes      int   `json:"total_notes"`
	EdgesWritten    int   `json:"edges_written"`
	UnresolvedLinks int   `json:"unresolved_links"`
	FullRebuild     bool  `json:"full_rebuild"`
	DurationMS      int64 `json:"duration_ms"`
}

type IndexStats struct {
	TotalNotes int            `json:"total_notes"`
	ByKind     map[string]int `json:"by_kind"`
	TotalEdges int            `json:"total_edges"`
	ByEdge     map[string]int `json:"by_edge"`
}

type SearchFilter struct {
	Query   string `json:"query,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Project string `json:"project,omitempty"`
	Sprint  string `json:"sprint,omitempty"`
	Task    string `json:"task,omitempty"`
	Status  string `json:"status,omitempty"`
	Tag     string `json:"tag,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

type GraphEdgeView struct {
	Relation  string  `json:"relation"`
	Direction string  `json:"direction"`
	FromID    string  `json:"from_id"`
	ToID      string  `json:"to_id"`
	FromKey   string  `json:"from_key"`
	ToKey     string  `json:"to_key"`
	Label     *string `json:"label"`
}

type GraphResult struct {
	Root  NoteSummary     `json:"root"`
	Depth int             `json:"depth"`
	Nodes []NoteSummary   `json:"nodes"`
	Edges []GraphEdgeView `json:"edges"`
}
