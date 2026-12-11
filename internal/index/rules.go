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
	"leaf.local/app/internal/enum"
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
	outlines    []HierarchyRule
	folders     []string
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
	Source          enum.HierarchySource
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
	// Both layers affect persisted metadata, including when the vault has no
	// schema.yaml. A change to the effective rules must reclassify old notes.
	return s, digest(bytes.Join([][]byte{defaults, raw}, []byte{0})), nil
}
func compileSchema(raw []byte) (*Schema, error) {
	s := &Schema{aliases: map[string]RelationRule{}}
	if err := yaml.Unmarshal(defaults, s); err != nil {
		return nil, err
	}
	defaultRelations := s.Relations
	defaultIgnore := s.Ignore.Paths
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
		for _, glob := range defaultIgnore {
			if !slices.Contains(s.Ignore.Paths, glob) {
				s.Ignore.Paths = append(s.Ignore.Paths, glob)
			}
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
		if fm := m.Frontmatter; fm != nil {
			fm.Key = strings.ToLower(strings.TrimSpace(fm.Key))
			if fm.Key == "" {
				return nil, fmt.Errorf("empty frontmatter match key")
			}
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
	hierarchyNames := make(map[string]bool, len(s.Hierarchies))
	for i := range s.Hierarchies {
		h := &s.Hierarchies[i]
		h.Name = strings.TrimSpace(h.Name)
		if h.Name == "" || hierarchyNames[h.Name] {
			return nil, fmt.Errorf("empty or duplicate hierarchy name %q", h.Name)
		}
		hierarchyNames[h.Name] = true
		enabled := h.Enabled == nil || *h.Enabled
		switch h.Source {
		case enum.FilesystemPath:
			if enabled {
				s.folders = append(s.folders, h.Name)
			}
		case enum.IndentedList:
			if enabled {
				s.outlines = append(s.outlines, *h)
			}
		default:
			return nil, fmt.Errorf("unknown hierarchy source %q", h.Source)
		}
	}
	slices.Sort(s.folders)
	return s, nil
}

func (s *Schema) outlineNames(nodeType string) []string {
	var names []string
	for _, h := range s.outlines {
		if len(h.OnlyInNodeTypes) == 0 || slices.Contains(h.OnlyInNodeTypes, nodeType) {
			names = append(names, h.Name)
		}
	}
	return names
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
