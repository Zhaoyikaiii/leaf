package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"leaf.local/app/internal/leaf"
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

func TestRememberOnlyOpenedFolder(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "preferences", "desktop.json")
	lib := leaf.NewLibrary(t.Context(), filepath.Join(dir, "cache"), filepath.Join(dir, "no-model"))
	defer leaf.CloseLibrary(lib)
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
		data, err := os.ReadFile(config)
		if err != nil {
			t.Fatal(err)
		}
		var got settings
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		canonical, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Root != canonical || got.Model != "model" || !reflect.DeepEqual(got, d.config) {
			t.Fatalf("invalid saved settings %+v", got)
		}
	}
}

func TestDesktopRecentAndAtlas(t *testing.T) {
	base := t.TempDir()
	lib := leaf.NewLibrary(t.Context(), filepath.Join(base, "cache"), "")
	defer leaf.CloseLibrary(lib)
	d := Desktop{library: lib, configPath: filepath.Join(base, "prefs", "desktop.json")}
	root, err := d.TryAtlas()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "schema.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "My.md"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.OpenRecent(base); err == nil {
		t.Fatal("opened unapproved path")
	}
	blank, err := initVault(base, "Blank", "blank")
	if err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(blank); err != nil || len(files) != 0 {
		t.Fatalf("空白库应为空目录，得到 %v, %v", files, err)
	}
	workspace, err := initVault(base, "MyWorkspace", "workspace")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "projects", "leaf-onboarding", "tasks", "design-quick-views.md")); err != nil {
		t.Fatal(err)
	}
	research, err := initVault(base, "MyResearch", "research")
	if err != nil {
		t.Fatal(err)
	}
	for _, vault := range []string{root, workspace, research} {
		// go:embed 默认忽略点目录，确保桌面版也能读取预置视图。
		if _, err := os.Stat(filepath.Join(vault, ".leaf", "views.yaml")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := initVault(base, "Blank", "atlas"); !os.IsExist(err) {
		t.Fatal(err)
	}
	if _, err := d.open(blank); err != nil {
		t.Fatal(err)
	}
	if dir, err := d.OpenRecent(root); dir != root || err != nil {
		t.Fatal(dir, err)
	}
	if _, err := d.TryAtlas(); err != nil {
		t.Fatal(err)
	}
	if got := d.Preferences().Recent; len(got) != 2 || got[0] != root {
		t.Fatal(got)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "My.md")); err != nil || string(raw) != "keep" {
		t.Fatal(err)
	}
}
