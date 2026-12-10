// Package config 读写知识库的 .forest/config.toml，并解析相关路径。
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"theforest/cli/internal/model"
)

// Default 返回一份独立的知识库默认配置。
func Default() model.VaultConfig {
	return model.VaultConfig{
		Vault: model.VaultMeta{Name: "TheForest"},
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
			DefaultKanbanPath:   "kanban.md",
			Frontmatter: model.FrontmatterKeys{
				KindKey:      "kind",
				IDKey:        "id",
				StatusKey:    "status",
				ProjectKey:   "project",
				SprintKey:    "sprint",
				TaskKey:      "task",
				TagsKey:      "tags",
				OwnerKey:     "owner",
				AssigneeKey:  "assignee",
				EvidenceKey:  "evidence",
				DependsOnKey: "depends_on",
				RelatedKey:   "related",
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
	path := ConfigPath(vaultRoot)
	meta, err := toml.DecodeFile(path, &cfg)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return model.VaultConfig{}, fmt.Errorf("load %s: %w", path, err)
	}
	if keys := meta.Undecoded(); len(keys) > 0 {
		return model.VaultConfig{}, fmt.Errorf("load %s: unknown configuration key %s", path, keys[0])
	}
	return cfg, nil
}

// Save 先将完整配置写入同目录的临时文件，关闭成功后再替换目标文件。
func Save(vaultRoot string, cfg model.VaultConfig) error {
	path := ConfigPath(vaultRoot)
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
