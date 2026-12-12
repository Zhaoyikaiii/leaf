package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"leaf.local/app/internal/leaf"
)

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
		if got.Root != canonical || got.Model != "model" || got != d.config {
			t.Fatalf("invalid saved settings %+v", got)
		}
	}
}
