package index

import (
	"fmt"
	"maps"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
)

// These are assertions on a classified note, never additional match conditions.
type EntityNaming struct {
	Filename                 string `yaml:"filename,omitempty"`
	FilenameRegex            string `yaml:"filename_regex,omitempty"`
	ParentDirRegex           string `yaml:"parent_dir_regex,omitempty"`
	UniqueParentPrefixRegex  string `yaml:"unique_parent_prefix_regex,omitempty"`
	filename, parent, prefix *regexp.Regexp
}

type EntityLayout struct {
	Directories        string   `yaml:"directories,omitempty"`
	OptionalFiles      []string `yaml:"optional_files,omitempty"`
	AllowedDirectories []string `yaml:"allowed_directories,omitempty"`
	AllowExtraFiles    bool     `yaml:"allow_extra_files"`
}

func (r *EntityRule) compilePaths() error {
	n := r.Naming
	if n == nil || *n == (EntityNaming{}) {
		return fmt.Errorf("naming requires a filename or directory constraint")
	}
	if n.Filename != "" && (n.FilenameRegex != "" || !validEntry(n.Filename) || path.Base(n.Filename) != n.Filename || !markdownPath(n.Filename)) {
		return fmt.Errorf("naming.filename must be a Markdown basename and cannot accompany filename_regex")
	}
	for _, spec := range []struct {
		key, pattern string
		dst          **regexp.Regexp
	}{
		{"filename_regex", n.FilenameRegex, &n.filename},
		{"parent_dir_regex", n.ParentDirRegex, &n.parent},
		{"unique_parent_prefix_regex", n.UniqueParentPrefixRegex, &n.prefix},
	} {
		if spec.pattern == "" {
			continue
		}
		re, err := regexp.Compile(spec.pattern)
		if err != nil {
			return fmt.Errorf("naming.%s: %w", spec.key, err)
		}
		*spec.dst = re
	}
	if r.PathsSince != "" && !commitID.MatchString(r.PathsSince) {
		return fmt.Errorf("paths_since requires a full Git commit ID")
	}
	l := r.Layout
	if l == nil {
		return nil
	}
	if n.Filename == "" {
		return fmt.Errorf("layout requires a fixed naming.filename for the entry note")
	}
	if g := l.Directories; g != "" {
		if !validGlob(g) || strings.Contains(g, "\\") {
			return fmt.Errorf("invalid layout.directories glob %q", g)
		}
		if r.ScopeDir != "" {
			l.Directories = path.Join(r.ScopeDir, g)
		}
	}
	seen := map[string]bool{n.Filename: true}
	for _, name := range slices.Concat(l.OptionalFiles, l.AllowedDirectories) {
		if !validEntry(name) || path.Base(name) != name || seen[name] {
			return fmt.Errorf("layout requires distinct basenames, got %q", name)
		}
		seen[name] = true
	}
	return nil
}

var commitID = regexp.MustCompile("^[a-fA-F0-9]{40}([a-fA-F0-9]{24})?$")

// 只在校验时读取固定提交的文件名。没有 Git 历史的副本仍可用于普通索引和阅读。
func (s *Schema) bindPathBaselines(root string) {
	trees := map[string]func() (map[string]bool, error){}
	for _, r := range s.pathRules {
		id := r.PathsSince
		if id == "" {
			continue
		}
		s.baselineRoot = root
		if trees[id] == nil {
			trees[id] = sync.OnceValues(func() (map[string]bool, error) {
				cmd := exec.Command("git", "--no-replace-objects", "ls-tree", "-rz", "--name-only", id+"^{commit}", "--", ".")
				cmd.Dir = root
				cmd.Env = append(cmd.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
				data, err := cmd.Output()
				if err != nil {
					return nil, fmt.Errorf("cannot read paths_since commit %s in %s: %w", id, root, err)
				}
				paths := map[string]bool{}
				for name := range strings.SplitSeq(string(data), "\x00") {
					if markdownPath(name) {
						paths[name] = true
					}
				}
				return paths, nil
			})
		}
		r.legacyPaths = trees[id]
	}
}

func (r *EntityRule) pathSpecs() []string {
	if r.Naming == nil {
		return nil
	}
	var specs []string
	add := func(key, value string) {
		if value != "" {
			specs = append(specs, key+"="+value)
		}
	}
	n := r.Naming
	add("naming.filename", n.Filename)
	add("naming.filename_regex", n.FilenameRegex)
	add("naming.parent_dir_regex", n.ParentDirRegex)
	add("naming.unique_parent_prefix_regex", n.UniqueParentPrefixRegex)
	if l := r.Layout; l != nil {
		add("layout.directories", l.Directories)
		add("layout.optional_files", fmt.Sprint(l.OptionalFiles))
		add("layout.allowed_directories", fmt.Sprint(l.AllowedDirectories))
		add("layout.allow_extra_files", fmt.Sprint(l.AllowExtraFiles))
	}
	add("paths_since", r.PathsSince)
	return specs
}

func (s *Schema) lintPaths(notes map[string]parsed, names []string) ([]LintIssue, error) {
	var issues []LintIssue
	for _, r := range s.pathRules {
		var legacy map[string]bool
		if r.legacyPaths != nil {
			var err error
			legacy, err = r.legacyPaths()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r.source, err)
			}
		}
		add := func(name, code, field, actual, want string) {
			issues = append(issues, LintIssue{
				Path: name, Line: 1, Code: code, Field: field, Actual: actual, Expected: want,
				RuleSource: r.source,
				Message:    fmt.Sprintf("%s %s: got %q, expected %s", r.Entity, field, actual, want),
			})
		}
		n, l := r.Naming, r.Layout
		owners := map[string]string{}
		for _, name := range names {
			if notes[name].entityRule != r {
				continue
			}
			dir, file := path.Dir(name), path.Base(name)
			parent := path.Base(dir)
			if !legacy[name] {
				if n.Filename != "" && file != n.Filename {
					add(name, "filename", "naming.filename", file, n.Filename)
				}
				if n.filename != nil && !n.filename.MatchString(file) {
					add(name, "filename", "naming.filename_regex", file, n.FilenameRegex)
				}
				if n.parent != nil && (dir == "." || !n.parent.MatchString(parent)) {
					add(name, "parent_dir", "naming.parent_dir_regex", parent, n.ParentDirRegex)
				}
				if l != nil && l.Directories != "" && !doublestar.MatchUnvalidated(l.Directories, dir) {
					add(name, "layout_directory", "layout.directories", dir, l.Directories)
				}
			}
			if (l != nil && l.Directories == "") || (l == nil && n.prefix != nil) {
				owners[dir] = name
			}
		}
		if l == nil && n.prefix == nil {
			continue
		}
		// Discover directories from their descendants too. Otherwise a missing
		// or misclassified entry could turn off all checks on the other files.
		if l != nil && l.Directories != "" {
			for _, name := range names {
				for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
					if owners[dir] == "" && doublestar.MatchUnvalidated(l.Directories, dir) {
						owners[dir] = name
					}
				}
			}
		}
		prefixes := map[string][]string{}
		for _, dir := range slices.Sorted(maps.Keys(owners)) {
			entry := owners[dir]
			if l != nil {
				entry = path.Join(dir, n.Filename)
				if p, ok := notes[entry]; !ok || p.entityRule != r {
					add(iff(ok, entry, owners[dir]), "layout_entry", "naming.filename", dir, fmt.Sprintf("%s with entity %s", entry, r.Entity))
					continue
				}
			}
			if n.prefix != nil {
				parent := path.Base(dir)
				part := n.prefix.FindString(parent)
				if part == "" || !strings.HasPrefix(parent, part) {
					continue
				}
				key := path.Join(path.Dir(dir), part)
				prefixes[key] = append(prefixes[key], entry)
			}
		}
		for key, entries := range prefixes {
			if len(entries) < 2 {
				continue
			}
			for _, entry := range entries {
				if !legacy[entry] {
					other := iff(entry == entries[0], entries[1], entries[0])
					add(entry, "duplicate_prefix", "naming.unique_parent_prefix_regex", path.Base(key), "a sibling prefix distinct from "+other)
				}
			}
		}
		if l == nil {
			continue
		}
		for _, name := range names {
			if legacy[name] {
				continue
			}
			for dir := path.Dir(name); ; dir = path.Dir(dir) {
				if _, ok := owners[dir]; ok {
					rel := strings.TrimPrefix(name, dir+"/")
					base, _, sub := strings.Cut(rel, "/")
					if sub && !slices.Contains(l.AllowedDirectories, base) {
						add(name, "layout_directory", "layout.allowed_directories", base, fmt.Sprint(l.AllowedDirectories))
					} else if !sub && !l.AllowExtraFiles && base != n.Filename && !slices.Contains(l.OptionalFiles, base) {
						add(name, "layout_file", "layout.optional_files", base, fmt.Sprint(append([]string{n.Filename}, l.OptionalFiles...)))
					}
				}
				if dir == "." {
					break
				}
			}
		}
	}
	return issues, nil
}
