package index

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestSharedViewEdits(t *testing.T) {
	s, root := fixture(t)
	const schema = "properties: {priority: {type: integer}}\nentities: [{entity: task}]\n"
	write(t, root, schemaFilename, schema)
	check := func(got, want []ViewRule) {
		t.Helper()
		stored, err := loadViews(root)
		if err != nil || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(stored, want) {
			t.Fatalf("returned %+v, stored %+v, want %+v: %v", got, stored, want, err)
		}
	}
	save := func(view ViewRule, want ...ViewRule) {
		t.Helper()
		got, err := s.SaveSharedView(root, view)
		if err != nil {
			t.Fatal(err)
		}
		check(got, want)
	}
	first := ViewRule{Name: "重点", Entity: "task", Where: map[string]any{"priority": map[string]any{"gte": 4}}}
	padded := first
	padded.Name = "  重点  "
	save(padded, first)
	second := ViewRule{Name: "Related", Description: "Incoming links", Anchor: "A.md", Direction: "incoming", Tags: []string{"news"}}
	save(second, first, second)
	updated := ViewRule{Name: first.Name, Query: "cache"}
	save(updated, updated, second)

	before := readTestNote(t, root, ViewsFilename)
	for _, bad := range []ViewRule{
		{Name: "  "}, {Name: first.Name, Entity: "missing"},
		{Name: "Bad", Where: map[string]any{"unknown": 1}},
		{Name: "Bad", Where: map[string]any{"priority": "high"}},
	} {
		if _, err := s.SaveSharedView(root, bad); !errors.Is(err, ErrInvalidEdit) {
			t.Fatalf("save %+v: %v", bad, err)
		}
	}
	if _, err := s.DeleteSharedView(root, "absent"); !errors.Is(err, ErrInvalidEdit) || !strings.Contains(err.Error(), "absent") {
		t.Fatal(err)
	}
	if got := readTestNote(t, root, ViewsFilename); got != before {
		t.Fatalf("rejected edit changed views: %s", got)
	}
	got, err := s.DeleteSharedView(root, "  重点 ")
	if err != nil {
		t.Fatal(err)
	}
	check(got, []ViewRule{second})
	got, err = s.DeleteSharedView(root, second.Name)
	if err != nil {
		t.Fatal(err)
	}
	check(got, []ViewRule{})
	if got := readTestNote(t, root, ViewsFilename); got != "views: []\n" {
		t.Fatal(got)
	}
	if got := readTestNote(t, root, schemaFilename); got != schema {
		t.Fatal("schema changed")
	}
}

func TestSharedViewEditsProtectExistingFiles(t *testing.T) {
	s, root := fixture(t)
	const legacy = "views: [{name: Legacy}]"
	write(t, root, schemaFilename, legacy)
	if _, err := s.SaveSharedView(root, ViewRule{Name: "New"}); err == nil || !strings.Contains(err.Error(), schemaFilename) {
		t.Fatalf("expected same schema error as loadViews, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ViewsFilename)); !errors.Is(err, os.ErrNotExist) || readTestNote(t, root, schemaFilename) != legacy {
		t.Fatal("legacy schema was modified or shadowed")
	}
	write(t, root, schemaFilename, "{}")
	for _, raw := range []string{
		"views: [", "views: [{name: Old, typo: true}]", "views: [{name: Old}, {name: Broken, entity: unknown}]",
	} {
		write(t, root, ViewsFilename, raw)
		if _, err := s.SaveSharedView(root, ViewRule{Name: "New"}); !errors.Is(err, ErrInvalidEdit) {
			t.Fatal(raw, err)
		}
		if _, err := s.DeleteSharedView(root, "Old"); !errors.Is(err, ErrInvalidEdit) {
			t.Fatal(raw, err)
		}
		if got := readTestNote(t, root, ViewsFilename); got != raw {
			t.Fatalf("changed invalid file: %s", got)
		}
	}
}

func TestConcurrentSharedViewSaves(t *testing.T) {
	s, root := fixture(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, err := s.SaveSharedView(root, ViewRule{Name: fmt.Sprintf("View %d", i)}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if views, err := loadViews(root); err != nil || len(views) != 8 {
		t.Fatal(views, err)
	}
}

func TestLegacyLeafViewsFallback(t *testing.T) {
	s, root := fixture(t)
	write(t, root, LegacyViewsFilename, "views:\n  - name: 旧视图\n    folder: projects/\n")
	views, err := loadViews(root)
	if err != nil || len(views) != 1 || views[0].Name != "旧视图" {
		t.Fatalf("expected legacy views fallback, got %+v err=%v", views, err)
	}
	saved, err := s.SaveSharedView(root, ViewRule{Name: "新视图", Query: "alpha"})
	if err != nil || len(saved) != 2 || saved[0].Name != "旧视图" || saved[1].Name != "新视图" {
		t.Fatalf("expected save to preserve legacy views into %s, got %+v err=%v", ViewsFilename, saved, err)
	}
}
