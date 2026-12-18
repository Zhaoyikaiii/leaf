package index

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const taskPaths = `entities:
  - entity: task
    match: {path: "sprints/**", frontmatter: {key: kind, equals: task}}
    required_keys: [status]
    naming:
      filename: README.md
      parent_dir_regex: '^[0-9]{2}\.[a-z][a-zA-Z0-9]*$'
      unique_parent_prefix_regex: '^[0-9]{2}\.'
    layout:
      directories: sprints/*/*
      optional_files: [00.问题.md, 01.根因.md]
      allowed_directories: [evidence]
      allow_extra_files: false
`

const taskEntry = "---\nkind: task\nstatus: todo\n---\n# Task\n"

func TestEntityPathRules(t *testing.T) {
	s, root := fixture(t)
	ctx := t.Context()
	write(t, root, schemaFilename, "entities: [{entity: task}]\nignore: {paths: ['**/*.local.md']}\n")
	write(t, root, ".wuwei/schema.yaml", taskPaths)
	write(t, root, "sprints/a/01.good/README.md", taskEntry)
	write(t, root, "personal/one.md", taskEntry)
	write(t, root, "sprints/a/01.good/ignored.local.md", "# Private")
	write(t, root, "sprints/a/01.good/evidence/deep/name.md", "# Evidence")
	syncNow(t, s, root)
	for _, tc := range []struct {
		name, file, body, code string
	}{
		{"阶段可以缺省", "sprints/a/01.good/00.问题.md", "# Problem", ""},
		{"其他迭代可以复用序号", "sprints/b/01.other/README.md", taskEntry, ""},
		{"目录命名独立于实体分类", "sprints/a/bad-name/README.md", taskEntry, "parent_dir"},
		{"入口名错误不能绕过分类", "sprints/a/02.valid/task.md", taskEntry, "filename"},
		{"同一迭代中的重复序号", "sprints/a/01.another/README.md", taskEntry, "duplicate_prefix"},
		{"阶段名称拼错", "sprints/a/01.good/00.问题描述.md", "# Problem", "layout_file"},
		{"子目录名拼错", "sprints/a/01.good/logs/Example.md", "# Example", "layout_directory"},
		{"缺少入口", "sprints/a/02.valid/01.根因.md", "# Cause", "layout_entry"},
		{"只有嵌套笔记也需要入口", "sprints/a/02.valid/evidence/note.md", "# Evidence", "layout_entry"},
		{"入口类型错误", "sprints/a/01.good/README.md", "# Plain", "layout_entry"},
		{"入口仍检查必填字段", "sprints/a/01.good/README.md", "---\nkind: task\n---\n# Task", "required_key"},
		{"错误层级", "sprints/a/README.md", taskEntry, "layout_directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.LintVault(ctx, root, LintRequest{Path: tc.file, Content: &tc.body})
			if err != nil {
				t.Fatal(err)
			}
			if tc.code == "" {
				if len(got) != 0 {
					t.Fatal(got)
				}
			} else if !slices.ContainsFunc(got, func(i LintIssue) bool {
				return i.Code == tc.code && i.Path == tc.file && i.RuleSource == ".wuwei/schema.yaml" && i.Severity == "error"
			}) {
				t.Fatalf("want %s on %s, got %+v", tc.code, tc.file, got)
			}
		})
	}
	prompt, err := SchemaPrompt(root, "task", nil)
	if err != nil || !strings.Contains(prompt, "naming.filename=README.md") || !strings.Contains(prompt, "01.根因.md") {
		t.Fatal(prompt, err)
	}
	info, err := s.ExplainNote(ctx, root, "sprints/a/01.good/README.md")
	if err != nil || !slices.Contains(info.PathRules, "layout.directories=sprints/*/*") {
		t.Fatal(info, err)
	}
}

func TestPathRuleSchemas(t *testing.T) {
	for _, tc := range []struct{ rule, want string }{
		{"naming: {filename_regex: '['}", "filename_regex"},
		{"naming: {parent_dir_regex: '['}", "parent_dir_regex"},
		{"naming: {filename: ../x.md}", "filename"},
		{"naming: {filename: x.md, filename_regex: '.*'}", "cannot accompany"},
		{"naming: {filename: x.md}, layout: {optional_files: [x.md]}", "distinct"},
		{"naming: {filename: x.md}, layout: {directories: '../outside'}", "glob"},
		{"naming: {filename: x.md}, paths_since: HEAD", "commit"},
		{"layout: {directories: 'sprints/*/*'}", "naming"},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			_, err := compileSchema([]byte("entities: [{entity: task, " + tc.rule + "}]"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestLocalPathRulesAndStrictWrites(t *testing.T) {
	ctx := t.Context()
	s, root := fixture(t)
	write(t, root, schemaFilename, "lint: {enforce: true}\nentities:\n  - entity: idea\n    naming: {filename_regex: '^[a-z-]+\\.md$'}\n")
	write(t, root, "team/schema.yaml", taskPaths)
	write(t, root, "sprints/a/unmanaged/example.md", "# Unmanaged")
	syncNow(t, s, root)
	// 多篇草稿共同补齐任务入口。缺少入口时检查应在创建目录之前失败。
	body, entry := "# Stage", taskEntry
	dir := "team/sprints/a/02.valid"
	stage := BatchEditOp{Action: "create", Path: dir + "/00.问题.md", Content: &body}
	owner := BatchEditOp{Action: "create", Path: dir + "/README.md", Content: &entry}
	var rejected *LintError
	if _, err := s.BatchEdit(ctx, root, BatchEditRequest{Operations: []BatchEditOp{stage}}); !errors.As(err, &rejected) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := s.BatchEdit(ctx, root, BatchEditRequest{Operations: []BatchEditOp{stage, owner}}); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s, root)
	if _, err := s.RenameFolder(ctx, root, dir, "team/sprints/a/Bad"); !errors.As(err, &rejected) {
		t.Fatal(err)
	}
	if _, err := s.MoveNote(ctx, root, ArchiveRequest{Path: stage.Path, Destination: dir + "/Unknown.md", ExpectedHash: digest([]byte(body))}); !errors.As(err, &rejected) {
		t.Fatal(err)
	}
	if _, err := s.Scaffold(ctx, root, ScaffoldRequest{Entity: "idea", Path: "Incorrect.md"}); !errors.As(err, &rejected) {
		t.Fatal(err)
	}
	if got := readTestNote(t, root, stage.Path); got != body {
		t.Fatal(got)
	}
}

func TestPathRulesPreserveOnlyExistingPaths(t *testing.T) {
	_, root := fixture(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	const old = "sprints/a/01.old-name/"
	write(t, root, old+"README.md", taskEntry)
	write(t, root, old+"old.md", "# Original")
	git("init", "-q")
	git("add", ".")
	git("-c", "user.name=Wuwei", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "commit", "-qm", "baseline")
	write(t, root, ".wuwei/schema.yaml", taskPaths+"    paths_since: "+git("rev-parse", "HEAD")+"\n")
	// 相同配置复制到没有 Git 历史的知识库，索引可读，但不能复用另一个库的豁免记录。
	s, copyRoot := fixture(t)
	write(t, copyRoot, ".wuwei/schema.yaml", readTestNote(t, root, ".wuwei/schema.yaml"))
	write(t, copyRoot, old+"README.md", taskEntry)
	write(t, root, old+"old.md", "# Changed")
	if got, err := Lint(t.Context(), root); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	syncNow(t, s, copyRoot)
	if _, err := s.Note(t.Context(), old+"README.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := Lint(t.Context(), copyRoot); err == nil || !strings.Contains(err.Error(), "paths_since") {
		t.Fatal(err)
	}
	for _, tc := range []struct{ file, body, code string }{
		{old + "new.md", "# New", "layout_file"},
		{"sprints/a/01.new/README.md", taskEntry, "duplicate_prefix"},
		{"sprints/a/new-dir/README.md", taskEntry, "parent_dir"},
		{old + "README.md", "---\nkind: task\n---\n# Task", "required_key"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			got, err := LintVault(t.Context(), root, LintRequest{Path: tc.file, Content: &tc.body, Incremental: true})
			if err != nil || len(got) != 1 || got[0].Code != tc.code || got[0].Path != tc.file {
				t.Fatal(got, err)
			}
		})
	}
}
