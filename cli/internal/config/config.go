// Package config 读写知识库的 .forest/config.toml，并解析相关路径。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/BurntSushi/toml"

	"theforest/cli/internal/model"
)

// Default 返回一份独立的知识库默认配置。
func Default() model.VaultConfig {
	return model.VaultConfig{
		Vault:     model.VaultMeta{Name: "Leaf"},
		Embedding: model.EmbeddingConfig{Enabled: true, Model: "BAAI/bge-small-en-v1.5", IdleTimeoutSeconds: 300},
		Sync: model.SyncConfig{
			Remote:     "origin",
			Branch:     "main",
			AutoPull:   true,
			AutoKanban: true,
		},
		Index: model.IndexConfig{
			DBPath:     ".forest/index.db",
			IgnoreDirs: []string{".git", ".obsidian", ".forest", "cli", "node_modules", ".trash", "templates"},
		},
		Schema: model.SchemaConfig{
			DefaultProjectDir:   "projects",
			DefaultKnowledgeDir: "knowledge",
			DefaultLifeDir:      "life",
			DefaultInboxDir:     "inbox",
			DefaultRuleDir:      "rules",
			DefaultKanbanPath:   "kanban.md",
			Frontmatter: model.FrontmatterKeys{
				KindKey:      "kind",
				IDKey:        "id",
				TitleKey:     "title",
				StatusKey:    "status",
				ProjectKey:   "project",
				KanbanKey:    "kanban",
				SprintKey:    "sprint",
				TaskKey:      "task",
				RulesKey:     "rules",
				ScopeKey:     "scope",
				TagsKey:      "tags",
				OwnerKey:     "owner",
				AssigneeKey:  "assignee",
				DecisionKey:  "decision",
				FromAgentKey: "from_agent",
				ToAgentKey:   "to_agent",
				EvidenceKey:  "evidence",
				DependsOnKey: "depends_on",
				RelatedKey:   "related",
				NextFilesKey: "next_files",
				CreatedAtKey: "created_at",
				UpdatedAtKey: "updated_at",
				ProducerKey:  "producer",
				CommandKey:   "command",
				ResultKey:    "result",
				ArtifactsKey: "artifacts",
				ReviewerKey:  "reviewer",
			},
		},
		Workflow: model.WorkflowConfig{AutoApprove: model.AutoApproveConfig{
			AllowedTags: []string{}, DeniedTags: []string{}, RequirePassedEvidence: true,
		}},
		Kanban: model.KanbanConfig{
			DefaultLane:          "To Do",
			ApprovalRequestState: "pending_approval",
			ApprovedTaskStatus:   "done",
			RejectedTaskStatus:   "in_progress",
			Lanes: []model.KanbanLaneConfig{
				{Name: "Blocked", Status: "blocked", Aliases: []string{"阻塞"}},
				{Name: "To Do", Status: "todo", Aliases: []string{"backlog", "pending", "待处理"}},
				{Name: "In Progress", Status: "in_progress", Aliases: []string{"in-progress", "doing", "active", "进行中"}},
				{Name: "Pending Approval", Status: "pending_approval", Aliases: []string{"review", "in_review", "待审批"}},
				{Name: "Done", Status: "done", Aliases: []string{"completed", "closed", "已完成"}, Done: true},
			},
		},
	}
}

// ConfigPath 返回知识库配置文件的路径。
func ConfigPath(vaultRoot string) string {
	return filepath.Join(vaultRoot, ".forest", "config.toml")
}

// Load 在默认配置上解码 TOML，保留文件中显式设置的 false 和空列表。
func Load(vaultRoot string) (model.VaultConfig, error) {
	cfg := Default()
	// TOML 解码会复用切片元素。单独保留默认泳道，以便自定义泳道整组替换。
	defaultLanes := cfg.Kanban.Lanes
	cfg.Kanban.Lanes = nil
	path := ConfigPath(vaultRoot)
	meta, err := toml.DecodeFile(path, &cfg)
	if err != nil && !os.IsNotExist(err) {
		return model.VaultConfig{}, fmt.Errorf("load %s: %w", path, err)
	}
	if keys := meta.Undecoded(); len(keys) > 0 {
		return model.VaultConfig{}, fmt.Errorf("load %s: unknown configuration key %s", path, keys[0])
	}
	if cfg.Kanban.Lanes == nil {
		cfg.Kanban.Lanes = defaultLanes
		// A partial config may name a default lane using its original Chinese heading.
		if lane, ok := LaneByHeading(cfg.Kanban, cfg.Kanban.DefaultLane); ok {
			cfg.Kanban.DefaultLane = lane.Name
		}
	} else if !meta.IsDefined("kanban", "default_lane") {
		// Older custom lane lists could inherit the original default lane name.
		for _, lane := range cfg.Kanban.Lanes {
			if strings.TrimSpace(lane.Name) == "待处理" {
				cfg.Kanban.DefaultLane = lane.Name
				break
			}
		}
	}
	if err := Validate(cfg); err != nil {
		return model.VaultConfig{}, fmt.Errorf("load %s: %w", path, err)
	}
	return cfg, nil
}

// Validate 校验所有 frontmatter 字段映射以及看板泳道和状态引用。
func Validate(cfg model.VaultConfig) error {
	for field, value := range reflect.ValueOf(cfg.Schema.Frontmatter).Fields() {
		if strings.TrimSpace(value.String()) == "" {
			return fmt.Errorf("schema.frontmatter.%s must not be empty", field.Tag.Get("toml"))
		}
	}

	board := cfg.Kanban
	if len(board.Lanes) == 0 {
		return fmt.Errorf("kanban.lanes must contain at least one lane")
	}
	var names, statuses, aliases []string
	for i, lane := range board.Lanes {
		if strings.TrimSpace(lane.Name) == "" {
			return fmt.Errorf("kanban.lanes[%d].name must not be empty", i)
		}
		if strings.TrimSpace(lane.Status) == "" {
			return fmt.Errorf("kanban.lanes[%d].status must not be empty", i)
		}
		if containsFold(names, lane.Name) {
			return fmt.Errorf("kanban.lanes[%d].name duplicates lane name %q", i, lane.Name)
		}
		if containsFold(statuses, lane.Status) {
			return fmt.Errorf("kanban.lanes[%d].status duplicates lane status %q", i, lane.Status)
		}
		names = append(names, lane.Name)
		statuses = append(statuses, lane.Status)
		aliases = append(aliases, lane.Aliases...)
	}
	if !containsFold(names, board.DefaultLane) {
		return fmt.Errorf("kanban.default_lane %q must match a lane name", board.DefaultLane)
	}
	for _, field := range []struct{ key, value string }{
		{"approval_request_status", board.ApprovalRequestState},
		{"approved_task_status", board.ApprovedTaskStatus},
		{"rejected_task_status", board.RejectedTaskStatus},
	} {
		if !containsFold(statuses, field.value) && !containsFold(aliases, field.value) {
			return fmt.Errorf("kanban.%s %q must match a lane status or alias", field.key, field.value)
		}
	}
	return nil
}

// LaneByHeading prefers the configured display name and recognizes the original
// Chinese headings when retained as aliases. Other headings are not task lanes.
func LaneByHeading(board model.KanbanConfig, heading string) (model.KanbanLaneConfig, bool) {
	heading = strings.TrimSpace(heading)
	for _, lane := range board.Lanes {
		if strings.EqualFold(strings.TrimSpace(lane.Name), heading) {
			return lane, true
		}
	}
	switch heading {
	case "阻塞", "待处理", "进行中", "待审批", "已完成":
		for _, lane := range board.Lanes {
			if containsFold(lane.Aliases, heading) {
				return lane, true
			}
		}
	}
	return model.KanbanLaneConfig{}, false
}

func containsFold(values []string, target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return false
	}
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}

// Save 先将完整配置写入同目录的临时文件，关闭成功后再替换目标文件。
func Save(vaultRoot string, cfg model.VaultConfig) error {
	path := ConfigPath(vaultRoot)
	if err := Validate(cfg); err != nil {
		return fmt.Errorf("save %s: %w", path, err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := toml.NewEncoder(tmp).Encode(cfg); err != nil {
		tmp.Close()
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ResolvedDBPath 以知识库根目录为基准解析相对路径，保留绝对路径。
func ResolvedDBPath(vaultRoot string, cfg model.VaultConfig) string {
	if filepath.IsAbs(cfg.Index.DBPath) {
		return cfg.Index.DBPath
	}
	return filepath.Join(vaultRoot, cfg.Index.DBPath)
}

// ResolveVaultRoot 校验指定目录；若未指定，则从当前目录向上查找最近的知识库。
func ResolveVaultRoot(explicit string) (string, error) {
	if explicit != "" {
		if explicit[0] == '~' && (len(explicit) == 1 || os.IsPathSeparator(explicit[1])) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			explicit = filepath.Join(home, explicit[1:])
		}
		root, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(root)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("vault root %q is not a directory", root)
		}
		return root, nil
	}

	start, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for dir := start; ; {
		for _, marker := range []string{".forest/config.toml", ".obsidian", ".git"} {
			info, err := os.Stat(filepath.Join(dir, marker))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			if info.IsDir() && (marker == ".obsidian" || marker == ".git") {
				return dir, nil
			}
			// Git 的链接工作树使用普通 .git 文件指向实际的元数据目录。
			if info.Mode().IsRegular() && (marker == ".forest/config.toml" || marker == ".git") {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no vault root found from %q (looked for .forest/config.toml, .obsidian or .git)", start)
		}
		dir = parent
	}
}
