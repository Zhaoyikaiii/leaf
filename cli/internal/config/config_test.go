package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/BurntSushi/toml"

	"theforest/cli/internal/model"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRepositoryConfig(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	// 独立读取仓库配置，文件缺失或内置默认值与实际配置不一致时测试会失败。
	var want model.VaultConfig
	if _, err := toml.DecodeFile(filepath.Join(root, ".forest", "config.toml"), &want); err != nil {
		t.Fatalf("repository config: %v", err)
	}
	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load(repository) = %+v, want %+v", got, want)
	}
	if got := Default(); !reflect.DeepEqual(got, want) {
		t.Errorf("Default() = %+v, want %+v", got, want)
	}
}

func TestLoadOverrides(t *testing.T) {
	legacy := Default()
	legacy.Vault.Name = "TheForest"
	legacy.Embedding.Model = "BAAI/bge-small-zh-v1.5"
	partial := Default()
	partial.Sync.AutoPull = false
	partial.Index.IgnoreDirs = []string{}
	partial.Schema.Frontmatter.IDKey = "编号"
	partialKanban := Default()
	partialKanban.Kanban.ApprovalRequestState = "review"
	workflowOverride := Default()
	workflowOverride.Workflow.AutoApprove.Enabled = true
	workflowOverride.Workflow.AutoApprove.RequirePassedEvidence = false
	workflowOverride.Workflow.AutoApprove.AllowedTags = []string{"docs"}
	singleLane := Default()
	singleLane.Kanban = model.KanbanConfig{
		DefaultLane:          "Queue",
		ApprovalRequestState: "queued",
		ApprovedTaskStatus:   "queued",
		RejectedTaskStatus:   "queued",
		Lanes:                []model.KanbanLaneConfig{{Name: "Queue", Status: "queued"}},
	}

	// 显式给出 false 或空列表都应该覆盖默认值，同级缺失字段则应保留。
	for _, tc := range []struct {
		name    string
		content string
		want    model.VaultConfig
	}{
		{"missing file", "", Default()},
		{"legacy vault", "[vault]\nname = 'TheForest'\n[embedding]\nmodel = 'BAAI/bge-small-zh-v1.5'\n[kanban]\ndefault_lane = '待处理'\n", legacy},
		{"explicit evidence override", "[workflow.auto_approve]\nenabled = true\nallowed_tags = [\"docs\"]\nrequire_passed_evidence = false\n", workflowOverride},
		{"custom lane without aliases", `[kanban]
default_lane = "Queue"
approval_request_status = "queued"
approved_task_status = "queued"
rejected_task_status = "queued"
[[kanban.lanes]]
name = "Queue"
status = "queued"
`, singleLane},
		{"partial kanban", "[kanban]\napproval_request_status = \"review\"\n", partialKanban},
		{"partial config", "[sync]\nauto_pull = false\n[index]\nignore_dirs = []\n[schema.frontmatter]\nid_key = \"编号\"\n", partial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.content != "" {
				writeTestFile(t, filepath.Join(root, ".forest", "config.toml"), tc.content)
			}
			got, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Load() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestLegacyCustomLanesInheritingDefault(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, ConfigPath(root), `[kanban]
approval_request_status = "queued"
approved_task_status = "queued"
rejected_task_status = "queued"
[[kanban.lanes]]
name = "待处理"
status = "queued"
`)
	cfg, err := Load(root)
	if err != nil || cfg.Kanban.DefaultLane != "待处理" || len(cfg.Kanban.Lanes) != 1 {
		t.Fatalf("legacy custom lanes = %+v, %v", cfg.Kanban, err)
	}
}

func TestLoadErrors(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"invalid syntax", "[sync\nbranch = \"dev\"\n"},
		{"wrong type", "[sync]\nauto_pull = \"yes\"\n"},
		{"unknown key", "[schema.frontmatter]\ntask_keey = \"task\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, ".forest", "config.toml"), tc.content)
			if _, err := Load(root); err == nil {
				t.Fatalf("Load() accepted %q", tc.content)
			}
		})
	}
}

func customKanban() model.KanbanConfig {
	return model.KanbanConfig{
		DefaultLane:          "Intake",
		ApprovalRequestState: "checking",
		ApprovedTaskStatus:   "released",
		RejectedTaskStatus:   "queued",
		Lanes: []model.KanbanLaneConfig{
			{Name: "Intake", Status: "queued", Aliases: []string{"retry"}},
			{Name: "Inspection", Status: "checking", Aliases: []string{"inspect"}},
			{Name: "Archive", Status: "released", Aliases: []string{"ship"}, Done: true},
		},
	}
}

func TestCustomKanbanRoundTrip(t *testing.T) {
	for _, tc := range []struct{ name, request, approved, rejected string }{
		{"lane statuses", "checking", "released", "queued"},
		{"lane aliases", "inspect", "ship", "retry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			want := Default()
			want.Kanban = customKanban()
			want.Kanban.ApprovalRequestState = tc.request
			want.Kanban.ApprovedTaskStatus = tc.approved
			want.Kanban.RejectedTaskStatus = tc.rejected
			if err := Save(root, want); err != nil {
				t.Fatal(err)
			}
			got, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Kanban, want.Kanban) {
				t.Errorf("Load() kanban = %+v, want %+v", got.Kanban, want.Kanban)
			}
		})
	}
}

func TestValidateRejectsInvalidKanban(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*model.KanbanConfig)
	}{
		{"empty lanes", func(k *model.KanbanConfig) { k.Lanes = []model.KanbanLaneConfig{} }},
		{"blank lane name", func(k *model.KanbanConfig) { k.Lanes[1].Name = " \t " }},
		{"blank lane status", func(k *model.KanbanConfig) {
			k.Lanes[1].Status = " \t "
			k.ApprovalRequestState = "inspect"
		}},
		{"duplicate lane name", func(k *model.KanbanConfig) { k.Lanes[1].Name = "INTAKE" }},
		{"duplicate lane status", func(k *model.KanbanConfig) {
			k.Lanes[1].Status = "QUEUED"
			k.ApprovalRequestState = "inspect"
		}},
		{"unknown default lane", func(k *model.KanbanConfig) { k.DefaultLane = "missing" }},
		{"status as default lane", func(k *model.KanbanConfig) { k.DefaultLane = "queued" }},
		{"alias as default lane", func(k *model.KanbanConfig) { k.DefaultLane = "retry" }},
		{"blank default lane", func(k *model.KanbanConfig) { k.DefaultLane = " \t " }},
		{"lane name as workflow status", func(k *model.KanbanConfig) { k.ApprovalRequestState = "Inspection" }},
		{"unknown approval request status", func(k *model.KanbanConfig) { k.ApprovalRequestState = "missing" }},
		{"unknown approved task status", func(k *model.KanbanConfig) { k.ApprovedTaskStatus = "missing" }},
		{"unknown rejected task status", func(k *model.KanbanConfig) { k.RejectedTaskStatus = "missing" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			cfg.Kanban = customKanban()
			tc.change(&cfg.Kanban)
			if err := Validate(cfg); err == nil {
				t.Errorf("Validate() accepted %s", tc.name)
			}
		})
	}
}

func TestLoadRejectsBlankFrontmatterKeys(t *testing.T) {
	for _, field := range reflect.VisibleFields(reflect.TypeOf(model.FrontmatterKeys{})) {
		key := field.Tag.Get("toml")
		t.Run(key, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, ConfigPath(root), fmt.Sprintf("[schema.frontmatter]\n%s = \" \\t \"\n", key))
			if _, err := Load(root); err == nil {
				t.Errorf("Load() accepted blank frontmatter key %s", key)
			}
		})
	}
}

func TestEmptyLanesRejectedOnLoadAndSave(t *testing.T) {
	root := t.TempDir()
	path := ConfigPath(root)
	writeTestFile(t, path, "[kanban]\nlanes = []\n")
	if _, err := Load(root); err == nil {
		t.Error("Load() accepted an explicitly empty lanes array")
	}

	const original = "[vault]\nname = \"original\"\n"
	writeTestFile(t, path, original)
	invalid := Default()
	invalid.Kanban.Lanes = nil
	if err := Save(root, invalid); err == nil {
		t.Error("Save() accepted a config with no lanes")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf("Save() overwrote the existing config with %q", got)
	}
}

func TestSaveRoundTrip(t *testing.T) {
	root := t.TempDir()
	first := Default()
	first.Vault.Name = "我的 \"Forest\""
	first.Index.IgnoreDirs = []string{"临时目录", "drafts"}
	first.Schema.Frontmatter.IDKey = "note-id"
	second := first
	second.Vault.Name = "新库"
	second.Sync.AutoKanban = false
	second.Index.IgnoreDirs = []string{}

	// 使用同一知识库连续保存两次，检验首次建目录和覆盖较长旧配置两条路径。
	for _, tc := range []struct {
		name string
		cfg  model.VaultConfig
	}{
		{"create", first},
		{"replace", second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := Save(root, tc.cfg); err != nil {
				t.Fatal(err)
			}
			got, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.cfg) {
				t.Errorf("Load() after Save() = %+v, want %+v", got, tc.cfg)
			}
		})
	}
}

func TestSaveCleansUpOnRenameError(t *testing.T) {
	root := t.TempDir()
	path := ConfigPath(root)
	// 用目录占据目标路径，确保最后的重命名失败。
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(root, Default()); err == nil {
		t.Fatal("Save() succeeded with a directory at the destination")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) || !entries[0].IsDir() {
		t.Errorf("expected only the original directory after Save() failed, got %v", entries)
	}
}

func TestConfigPaths(t *testing.T) {
	root := t.TempDir()
	if got, want := ConfigPath(root), filepath.Join(root, ".forest", "config.toml"); got != want {
		t.Errorf("ConfigPath() = %q, want %q", got, want)
	}
	external := filepath.Join(t.TempDir(), "outside.db")
	for _, tc := range []struct{ name, db, want string }{
		{"relative", "cache/custom.db", filepath.Join(root, "cache", "custom.db")},
		{"absolute", external, external},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			cfg.Index.DBPath = tc.db
			if got := ResolvedDBPath(root, cfg); got != tc.want {
				t.Errorf("ResolvedDBPath() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveExplicitRoot(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	nested := filepath.Join(home, "知识库")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "file"), "plain file")

	for _, tc := range []struct{ name, input, want string }{
		{"absolute directory", root, root},
		{"relative directory", ".", root},
		{"home", "~", home},
		{"under home", "~/知识库", nested},
		{"missing", "absent", ""},
		{"ordinary file", "file", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveVaultRoot(tc.input)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("ResolveVaultRoot(%q) returned %q, want error", tc.input, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("ResolveVaultRoot(%q) = (%q, %v), want (%q, nil)", tc.input, got, err, tc.want)
			}
		})
	}
}

func TestDiscoverAncestorRoot(t *testing.T) {
	for _, marker := range []string{".forest/config.toml", ".obsidian", ".git"} {
		t.Run(marker, func(t *testing.T) {
			root := t.TempDir()
			markerPath := filepath.Join(root, marker)
			if marker == ".forest/config.toml" {
				writeTestFile(t, markerPath, "[vault]\nname = \"fixture\"\n")
			} else if err := os.Mkdir(markerPath, 0o755); err != nil {
				t.Fatal(err)
			}
			// 从多层子目录启动，以确保根目录发现确实向上查找。
			nested := filepath.Join(root, "a", "b")
			if err := os.MkdirAll(nested, 0o755); err != nil {
				t.Fatal(err)
			}
			t.Chdir(nested)
			got, err := ResolveVaultRoot("")
			if err != nil || got != root {
				t.Errorf("ResolveVaultRoot() = (%q, %v), want (%q, nil)", got, err, root)
			}
		})
	}
}

func TestLegacyAndDisabledEmbeddingConfig(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, ConfigPath(root), "[vault]\nname = 'old'\n")
	cfg, err := Load(root)
	if err != nil || cfg.Embedding != (model.EmbeddingConfig{Enabled: true, Model: "BAAI/bge-small-en-v1.5", IdleTimeoutSeconds: 300}) {
		t.Fatalf("legacy embedding = %+v, %v", cfg.Embedding, err)
	}
	writeTestFile(t, ConfigPath(root), "[embedding]\nenabled = false\nidle_timeout_seconds = 0\n")
	cfg, err = Load(root)
	if err != nil || cfg.Embedding.Enabled || cfg.Embedding.IdleTimeoutSeconds != 0 || cfg.Embedding.Model == "" {
		t.Fatalf("explicit overrides = %+v, %v", cfg.Embedding, err)
	}
}
