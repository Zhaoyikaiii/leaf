package index

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os/exec"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// NewFindings 比较两次全库校验。即使引用方没改，移动目标产生的断链也会被发现。
func NewFindings(ctx context.Context, root, revision string, current []LintIssue) ([]LintIssue, error) {
	files, err := revisionFiles(ctx, root, revision)
	if err != nil {
		return nil, err
	}
	raw := files[schemaFilename]
	filter, err := compileIgnoreFilter(raw)
	if err != nil {
		return nil, err
	}
	var locals []localSchemaFile
	for name, data := range files {
		if name != schemaFilename && path.Base(name) == schemaFilename && !filter.IsIgnored(name) {
			locals = append(locals, localSchemaFile{dir: path.Dir(name), raw: data})
		}
	}
	sortSchemas(locals)
	rules, err := compileSchemas(raw, locals)
	if err != nil {
		return nil, fmt.Errorf("schema at %s: %w", revision, err)
	}
	notes := make(map[string]parsed)
	for name, data := range files {
		if markdownPath(name) && !rules.IsIgnored(name) && utf8.Valid(data) {
			notes[name] = rules.parseNote(name, data, false)
		}
	}
	before, err := rules.lintNotes(ctx, notes)
	if err != nil {
		return nil, err
	}
	// 行号可能因插入段落而变化，同一问题出现的次数仍需比较。
	counts := make(map[LintIssue]int)
	for _, issue := range before {
		issue.Line = 0
		counts[issue]++
	}
	return slices.DeleteFunc(current, func(issue LintIssue) bool {
		issue.Line = 0
		counts[issue]--
		return counts[issue] >= 0
	}), nil
}

// 只读取指定提交中的笔记和规则。Git 输出直接在内存中解析，不切换工作区。
func revisionFiles(ctx context.Context, root, revision string) (map[string][]byte, error) {
	git := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(stderr.String()))
		}
		return out, nil
	}
	commit, err := git("rev-parse", "--verify", "--end-of-options", revision+"^{commit}")
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(string(commit))
	names, err := git("ls-tree", "-rz", "--name-only", id)
	if err != nil {
		return nil, err
	}
	patterns := make(map[string]bool)
	for name := range strings.SplitSeq(string(names), "\x00") {
		if markdownPath(name) {
			patterns["*"+path.Ext(name)] = true
		} else if path.Base(name) == schemaFilename {
			patterns["*"+schemaFilename] = true
		}
	}
	files := make(map[string][]byte)
	if len(patterns) == 0 {
		return files, nil
	}
	data, err := git(append([]string{"archive", "--format=tar", id, "--"}, slices.Sorted(maps.Keys(patterns))...)...)
	if err != nil {
		return nil, err
	}
	reader := tar.NewReader(bytes.NewReader(data))
	for {
		entry, err := reader.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if entry.Typeflag != tar.TypeReg || !fs.ValidPath(entry.Name) {
			continue
		}
		files[entry.Name], err = io.ReadAll(reader)
		if err != nil {
			return nil, err
		}
	}
}
