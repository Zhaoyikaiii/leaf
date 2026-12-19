package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/wuwei"
)

func TestDesktopMenuWithoutWindow(t *testing.T) {
	// 没有关联窗口时，不能把菜单操作发给其他窗口或当前打开的知识库。
	d := &Desktop{}
	for _, folder := range []bool{false, true} {
		if action := d.FileMenu(t.Context(), folder); action != "" {
			t.Errorf("folder=%v: unexpected action %q", folder, action)
		}
	}
}

func TestDesktopRejectsInvalidTheme(t *testing.T) {
	d := &Desktop{}
	for _, mode := range []string{"", "auto", "silver35"} {
		if err := d.SetTheme(mode); err == nil {
			t.Errorf("accepted invalid appearance %q", mode)
		}
	}
}

func TestDesktopInstallMCP(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	d := &Desktop{}
	if _, err := d.InstallMCP("cursor", ""); err == nil || err.Error() != uiText("请先打开一个知识库", "Open a vault first.") {
		t.Fatalf("install without vault: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ cli, want, root, model string }{
		{"  ", exe, "First vault", "BGE model"},
		{"custom-wuwei", "custom-wuwei", "Second vault", ""},
	} {
		d.setPreferences(settings{Root: tc.root, Model: tc.model})
		result, err := d.InstallMCP("cursor", tc.cli)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(home, ".cursor", "mcp.json")
		if result.Client != "cursor" || result.ConfigPath != path {
			t.Fatalf("unexpected result: %+v", result)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			MCPServers map[string]struct {
				Command string
				Args    []string
			}
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		want := []string{"mcp", "-root", tc.root}
		if tc.model != "" {
			want = append(want, "-model", tc.model)
		}
		if got := cfg.MCPServers["wuwei"]; got.Command != tc.want || !slices.Equal(got.Args, want) {
			t.Fatalf("unexpected registration: %+v", got)
		}
	}
}

func savedSettings(t *testing.T, path string) settings {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved settings
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestRememberOnlyOpenedFolder(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "preferences", "desktop.json")
	lib := wuwei.NewLibrary(t.Context(), filepath.Join(dir, "cache"), filepath.Join(dir, "no-model"))
	defer wuwei.CloseLibrary(lib)
	d := Desktop{library: lib, configPath: config, config: settings{Model: "model"}}
	for _, name := range []string{"first", "第二个知识库"} {
		root := filepath.Join(dir, name)
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := d.open(root); err != nil {
			t.Fatal(err)
		}
		if _, err := d.open(filepath.Join(dir, "missing")); err == nil {
			t.Fatal("opened nonexistent folder")
		}
		got := savedSettings(t, config)
		canonical, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Root != canonical || got.Model != "model" || !reflect.DeepEqual(got, d.config) {
			t.Fatalf("invalid saved settings %+v", got)
		}
	}
}

func TestDesktopRemoveRecent(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, second, third := filepath.Join(base, "first"), filepath.Join(base, "第二个知识库"), filepath.Join(base, "third")
	missing, file := filepath.Join(base, "missing"), filepath.Join(third, "note.md")
	// 每个库都放一篇内容不同的笔记，确认移除、切换和关闭均不改写或删除文件。
	notes := make(map[string]os.FileInfo)
	for _, root := range []string{first, second, third} {
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "note.md")
		if err := os.WriteFile(path, []byte("# "+filepath.Base(root)), 0600); err != nil {
			t.Fatal(err)
		}
		notes[path], err = os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name       string
		recent     []string
		remove     string
		wantRoot   string
		wantRecent []string
	}{
		{"inactive", []string{first, second, third}, second, first, []string{first, third}},
		{"active", []string{first, second, third}, first, second, []string{second, third}},
		// 自动切换应跳过已消失或变成文件的目录，但保留其在最近列表中的位置。
		{"first valid", []string{first, missing, file, second, third}, first, second, []string{missing, file, second, third}},
		{"last", []string{first}, first, "", nil},
		{"none valid", []string{first, missing}, first, "", nil},
		{"already removed", []string{first, third}, second, first, []string{first, third}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			lib := wuwei.NewLibrary(t.Context(), filepath.Join(dir, "cache"), "")
			defer wuwei.CloseLibrary(lib)
			d := Desktop{library: lib, configPath: filepath.Join(dir, "desktop.json"), config: settings{Model: "model", Recent: tc.recent}}
			d.agent = newAgent(&d, nil)
			if _, err := d.open(first); err != nil {
				t.Fatal(err)
			}
			root, err := d.RemoveRecent(tc.remove)
			if err != nil || root != tc.wantRoot {
				t.Fatalf("RemoveRecent = %q, %v, want %q", root, err, tc.wantRoot)
			}
			saved := savedSettings(t, d.configPath)
			want := settings{Root: tc.wantRoot, Recent: tc.wantRecent, Model: "model"}
			if got := d.Preferences(); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(saved, want) {
				t.Fatalf("preferences %+v, saved %+v, want %+v", got, saved, want)
			}
			checkStatus := func(want string) {
				t.Helper()
				status, err := lib.Status(t.Context())
				if err != nil || status.(map[string]any)["root"] != want {
					t.Fatalf("status = %+v, %v, want root %q", status, err, want)
				}
			}
			checkStatus(tc.wantRoot)
			if tc.wantRoot == "" {
				// 空状态不应返回旧图谱，仍应能在原 Library 上打开新库。
				graph, err := lib.Graph(t.Context())
				if err != nil || len(graph.(index.Graph).Nodes) != 0 || len(graph.(index.Graph).Edges) != 0 {
					t.Fatalf("expected empty graph, got %+v, %v", graph, err)
				}
				if _, err := d.open(third); err != nil {
					t.Fatal(err)
				}
				checkStatus(third)
			}
			for path, before := range notes {
				raw, err := os.ReadFile(path)
				if err != nil || string(raw) != "# "+filepath.Base(filepath.Dir(path)) {
					t.Fatalf("note %q: %q, %v", path, raw, err)
				}
				if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
					t.Fatalf("note %q was replaced or modified: %v", path, err)
				}
			}
		})
	}
}

func TestInitVaultBlank(t *testing.T) {
	for _, template := range []string{"", "blank"} {
		t.Run("template="+template, func(t *testing.T) {
			parent := t.TempDir()
			root, err := initVault(parent, "空白库", template)
			if err != nil || root != filepath.Join(parent, "空白库") {
				t.Fatalf("initVault = %q, %v", root, err)
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("expected empty vault directory, got %d entries", len(entries))
			}
		})
	}
}

func TestInitVaultTemplates(t *testing.T) {
	for _, tc := range []struct {
		template string
		files    []string
		views    map[string]string
	}{
		{
			"personal",
			[]string{"README.md", "notes/Reading.md", "tasks/First-Steps.md"},
			map[string]string{"待办任务": "tasks/First-Steps.md", "主题索引": "notes/Reading.md"},
		},
		{
			"workspace",
			[]string{"README.md", ".wuwei/workflows.yaml", "projects/wuwei-onboarding/README.md"},
			map[string]string{"进行中的任务": "projects/wuwei-onboarding/tasks/design-quick-views.md"},
		},
		{
			"research",
			[]string{"experiments/Cache.md", "experiments/Eviction.md", "projects/Wuwei.md", "topics/Caching.md"},
			map[string]string{"进行中的实验": "experiments/Cache.md"},
		},
		{
			"cs329z",
			[]string{"README.md", "Course.md", "learning/Progress.md", "lectures/01.Agent-Architecture.md"},
			map[string]string{"待开始讲次": "lectures/01.Agent-Architecture.md"},
		},
	} {
		t.Run(tc.template, func(t *testing.T) {
			parent := t.TempDir()
			root, err := initVault(parent, "我的笔记", tc.template)
			if err != nil || root != filepath.Join(parent, "我的笔记") {
				t.Fatalf("initVault = %q, %v", root, err)
			}
			// go:embed skips hidden directories unless explicitly included.
			for _, path := range append([]string{"schema.yaml", index.ViewsFilename}, tc.files...) {
				info, err := os.Stat(filepath.Join(root, path))
				if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
					t.Fatalf("expected non-empty %s: %v", path, err)
				}
			}
			if issues, err := index.Lint(t.Context(), root); err != nil || len(issues) != 0 {
				t.Fatalf("strict lint: %v, %v", issues, err)
			}
			if err := index.ValidateViews(root); err != nil {
				t.Fatal(err)
			}
			store, err := index.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err := store.Sync(t.Context(), root); err != nil {
				t.Fatal(err)
			}
			if graph, err := store.Graph(t.Context()); err != nil || len(graph.Edges) == 0 {
				t.Fatalf("expected linked starter notes: %v, %v", graph, err)
			}
			for name, want := range tc.views {
				paths, err := store.ViewPaths(t.Context(), root, index.ViewRequest{Name: name})
				if err != nil || !slices.Contains(paths, want) {
					t.Errorf("view %q = %v, %v, want %q", name, paths, err, want)
				}
			}
		})
	}
}

func TestInitVaultDefault(t *testing.T) {
	root, err := initVault(t.TempDir(), "Notes", "")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty vault directory, got %d entries", len(entries))
	}
}

func TestDesktopRecentAndDemo(t *testing.T) {
	base := t.TempDir()
	lib := wuwei.NewLibrary(t.Context(), filepath.Join(base, "cache"), "")
	defer wuwei.CloseLibrary(lib)
	d := Desktop{library: lib, configPath: filepath.Join(base, "prefs", "desktop.json")}
	root, err := d.TryDemo()
	if err != nil {
		t.Fatal(err)
	}
	if want, err := filepath.EvalSymlinks(filepath.Join(base, "prefs", "CS329Z")); err != nil || root != want {
		t.Fatalf("demo path = %q, want %q, err = %v", root, want, err)
	}
	if _, err := d.OpenRecent(base); err == nil {
		t.Fatal("opened unapproved path")
	}
	course, err := initVault(base, "MyCourse", "cs329z")
	if err != nil {
		t.Fatal(err)
	}
	// 一键体验与自选目录创建的课程库都应包含讲义和配图。go:embed 默认忽略 .wuwei，单独验证共享配置。
	courseFiles := []string{"lectures/01.Agent-Architecture.md", "learning/Progress.md"}
	for _, dir := range []string{root, course} {
		for _, path := range append([]string{"schema.yaml", ".wuwei/views.yaml", "README.md"}, courseFiles...) {
			if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
				t.Fatal(err)
			}
		}
		if figures, err := filepath.Glob(filepath.Join(dir, "attachments", "*.jpg")); err != nil || len(figures) == 0 {
			t.Fatalf("missing course figures in %s: %v", dir, err)
		}
	}
	// 未知模板应在创建目录前报错，避免留下空库。
	for _, template := range []string{"atlas", "unknown"} {
		if _, err := initVault(base, template, template); err == nil || err.Error() != uiText("未知模板", "Unknown vault template") {
			t.Fatalf("initVault(%q): expected unknown template, got %v", template, err)
		}
		if _, err := os.Stat(filepath.Join(base, template)); !os.IsNotExist(err) {
			t.Fatalf("unexpected directory for %q: %v", template, err)
		}
	}
	if _, err := initVault(base, "MyCourse", "cs329z"); !os.IsExist(err) {
		t.Fatal(err)
	}

	// 切换知识库后再次体验示例，不能覆盖用户对原有笔记的修改。
	home := filepath.Join(root, "README.md")
	original, err := os.ReadFile(home)
	if err != nil {
		t.Fatal(err)
	}
	edited := string(original) + "\n下次从第 04 讲继续。\n"
	if err := os.WriteFile(home, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.open(course); err != nil {
		t.Fatal(err)
	}
	if dir, err := d.OpenRecent(root); dir != root || err != nil {
		t.Fatal(dir, err)
	}
	if dir, err := d.TryDemo(); dir != root || err != nil {
		t.Fatal(dir, err)
	}
	if got := d.Preferences().Recent; len(got) != 2 || got[0] != root {
		t.Fatal(got)
	}
	if raw, err := os.ReadFile(home); err != nil || string(raw) != edited {
		t.Fatalf("demo edit lost: %v", err)
	}
}
