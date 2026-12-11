package index

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"
)

const schemaFilename = "schema.yaml"

//go:embed default.yaml
var defaults []byte

type Schema struct {
	Ignore struct {
		Paths []string `yaml:"paths"`
	} `yaml:"ignore"`
	NodeTypes   []NodeTypeRule  `yaml:"node_types"`
	Relations   []RelationRule  `yaml:"relations"`
	Hierarchies []HierarchyRule `yaml:"hierarchies"`
	aliases     map[string]RelationRule
	outlines    map[string]bool
	folderTree  bool
}
type NodeTypeRule struct {
	Type  string `yaml:"type"`
	Match struct {
		Path          string `yaml:"path"`
		FilenameRegex string `yaml:"filename_regex"`
		TagPrefix     string `yaml:"tag_prefix"`
		Frontmatter   *struct {
			Key    string
			Equals string
		} `yaml:"frontmatter"`
	} `yaml:"match"`
	re *regexp.Regexp
}
type RelationRule struct {
	Keys        []string
	Relation    string
	IsHierarchy bool `yaml:"is_hierarchy"`
}
type HierarchyRule struct {
	Name            string
	Source          string
	OnlyInNodeTypes []string `yaml:"only_in_node_types"`
	Enabled         *bool
}

func loadSchema(root *os.Root) (*Schema, string, error) {
	var raw []byte
	info, err := root.Lstat(schemaFilename)
	if err == nil {
		if !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("%s must be a regular file", schemaFilename)
		}
		raw, err = root.ReadFile(schemaFilename)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	s, err := compileSchema(raw)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", schemaFilename, err)
	}
	if len(raw) == 0 {
		return s, "", nil
	}
	return s, digest(raw), nil
}
func compileSchema(raw []byte) (*Schema, error) {
	s := &Schema{aliases: map[string]RelationRule{}, outlines: map[string]bool{}}
	if err := yaml.Unmarshal(defaults, s); err != nil {
		return nil, err
	}
	defaultRelations := s.Relations
	if len(raw) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(s); err != nil && err != io.EOF {
			return nil, err
		}
		var extra yaml.Node
		if err := dec.Decode(&extra); err != io.EOF {
			return nil, fmt.Errorf("expected one YAML document")
		}
	}
	validGlob := func(glob string) bool {
		return fs.ValidPath(glob) && !strings.Contains(glob, "\\") && doublestar.ValidatePattern(glob)
	}
	for _, glob := range s.Ignore.Paths {
		if !validGlob(glob) {
			return nil, fmt.Errorf("invalid ignore glob %q", glob)
		}
	}
	for i := range s.NodeTypes {
		r := &s.NodeTypes[i]
		m := r.Match
		if strings.TrimSpace(r.Type) == "" || (m.Path == "" && m.FilenameRegex == "" && m.TagPrefix == "" && m.Frontmatter == nil) {
			return nil, fmt.Errorf("node_types[%d] requires type and a match condition", i)
		}
		if m.Path != "" && !validGlob(m.Path) {
			return nil, fmt.Errorf("invalid path glob %q", m.Path)
		}
		if m.Frontmatter != nil && m.Frontmatter.Key == "" {
			return nil, fmt.Errorf("empty frontmatter match key")
		}
		if m.FilenameRegex != "" {
			var err error
			r.re, err = regexp.Compile(m.FilenameRegex)
			if err != nil {
				return nil, err
			}
		}
	}
	for _, r := range defaultRelations {
		for _, k := range r.Keys {
			s.aliases[k] = r
		}
	}
	declared := make(map[string]bool)
	for _, r := range s.Relations {
		r.Relation = strings.ToLower(strings.TrimSpace(r.Relation))
		if r.Relation == "" || len(r.Keys) == 0 {
			return nil, fmt.Errorf("relation requires keys and a name")
		}
		for _, k := range r.Keys {
			k = strings.ToLower(strings.TrimSpace(k))
			if declared[k] || k == "" {
				return nil, fmt.Errorf("empty or duplicate relation key %q", k)
			}
			declared[k] = true
			s.aliases[k] = r
		}
	}
	for _, h := range s.Hierarchies {
		if h.Enabled != nil && !*h.Enabled {
			continue
		}
		switch h.Source {
		case "filesystem_path":
			s.folderTree = true
		case "indented_list":
			if len(h.OnlyInNodeTypes) == 0 {
				s.outlines[""] = true
			}
			for _, t := range h.OnlyInNodeTypes {
				s.outlines[t] = true
			}
		default:
			return nil, fmt.Errorf("unknown hierarchy source %q", h.Source)
		}
	}
	return s, nil
}
func (s *Schema) IsIgnored(p string) bool {
	for cur := p; cur != "." && cur != "/"; cur = path.Dir(cur) {
		for _, glob := range s.Ignore.Paths {
			if doublestar.MatchUnvalidated(glob, cur) {
				return true
			}
		}
	}
	return false
}
func (s *Schema) Classify(p, base string, props map[string]string, tags []string) string {
	for _, r := range s.NodeTypes {
		m := r.Match
		if m.Path != "" && !doublestar.MatchUnvalidated(m.Path, p) || r.re != nil && !r.re.MatchString(base) {
			continue
		}
		if fm := m.Frontmatter; fm != nil {
			v, ok := props[fm.Key]
			if !ok || v != fm.Equals {
				continue
			}
		}
		if m.TagPrefix != "" && !slices.ContainsFunc(tags, func(t string) bool { return strings.HasPrefix(t, strings.TrimPrefix(m.TagPrefix, "#")) }) {
			continue
		}
		return r.Type
	}
	return "note"
}
func (s *Schema) ResolveRelation(key string) (string, bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	if r, ok := s.aliases[key]; ok {
		return r.Relation, r.IsHierarchy
	}
	return key, false
}
