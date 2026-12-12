package index

import (
	"bytes"
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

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
	Properties           map[string]PropertyRule `yaml:"properties"`
	Entities             []EntityRule            `yaml:"entities"`
	Relations            []RelationRule          `yaml:"relations"`
	Hierarchies          []HierarchyRule         `yaml:"hierarchies"`
	Views                []ViewRule              `yaml:"views"`
	Keys                 []string                `yaml:"keys"`
	Guidelines           string                  `yaml:"guidelines"`
	SupersessionRelation string                  `yaml:"supersession_relation"`
	Lint                 struct {
		Enforce bool `yaml:"enforce"`
	} `yaml:"lint"`
	relations        map[string]RelationRule
	queryProperties  map[string]PropertyRule
	scopedProperties []scopedPropertyMap
	localGuidelines  []scopedGuideline
	localFiles       []string
	allowedKeys      map[string]bool
	entityNames      []string
	outlines         []HierarchyRule
	folders          []string
	ignoreParts      map[string]bool
	ignoreGlobs      []string
	digest           string
}

type scopedPropertyMap struct {
	dir        string
	properties map[string]PropertyRule
}

type scopedGuideline struct {
	dir  string
	text string
}

type localSchemaFile struct {
	dir string
	raw []byte
}

type localSchemaYAML struct {
	Properties  map[string]PropertyRule `yaml:"properties"`
	Entities    []EntityRule            `yaml:"entities"`
	Relations   []RelationRule          `yaml:"relations"`
	Hierarchies []HierarchyRule         `yaml:"hierarchies"`
	Views       []ViewRule              `yaml:"views"`
	Keys        []string                `yaml:"keys"`
	Guidelines  string                  `yaml:"guidelines"`
}

// ViewRule defines a reusable vault-level saved query shipped inside schema.yaml.
type ViewRule struct {
	Name              string         `yaml:"name" json:"name"`
	Description       string         `yaml:"description,omitempty" json:"description,omitempty"`
	Anchor            string         `yaml:"anchor,omitempty" json:"anchor,omitempty"`
	Direction         string         `yaml:"direction,omitempty" json:"direction,omitempty"`
	Relation          string         `yaml:"relation,omitempty" json:"relation,omitempty"`
	TreeScope         string         `yaml:"tree_scope,omitempty" json:"tree_scope,omitempty"`
	MaxDepth          int            `yaml:"max_depth,omitempty" json:"max_depth,omitempty"`
	Entity            string         `yaml:"entity,omitempty" json:"entity,omitempty"`
	Folder            string         `yaml:"folder,omitempty" json:"folder,omitempty"`
	Tags              []string       `yaml:"tags,omitempty" json:"tags,omitempty"`
	Where             map[string]any `yaml:"where,omitempty" json:"where,omitempty"`
	Query             string         `yaml:"q,omitempty" json:"q,omitempty"`
	IncludeSuperseded bool           `yaml:"include_superseded,omitempty" json:"include_superseded,omitempty"`
	Ancestors         bool           `yaml:"ancestors,omitempty" json:"ancestors,omitempty"`
}

type EntityRule struct {
	Entity           string                  `yaml:"entity"`
	Description      string                  `yaml:"description"`
	ScopeDir         string                  `yaml:"scope_dir,omitempty"`
	RequiredKeys     []string                `yaml:"required_keys"`
	RequiredHeadings []string                `yaml:"required_headings"`
	Properties       map[string]PropertyRule `yaml:"properties"`
	ProtectedBlocks  map[string]string       `yaml:"protected_blocks"`
	Match           struct {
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

// StringOrSlice accepts either a single entity name or a list of names.
type StringOrSlice []string

func (s *StringOrSlice) UnmarshalYAML(value *yaml.Node) error {
	nodes := []*yaml.Node{value}
	if value.Kind == yaml.SequenceNode {
		nodes = value.Content
	}
	result := make(StringOrSlice, 0, len(nodes))
	for _, node := range nodes {
		if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" {
			return fmt.Errorf("line %d: expected an entity name or a list of entity names", node.Line)
		}
		if name := normalizeKey(node.Value); name != "" {
			result = append(result, name)
		}
	}
	*s = result
	return nil
}

type RelationRule struct {
	Name           string        `yaml:"name"`
	Description    string        `yaml:"description"`
	From           StringOrSlice `yaml:"from"`
	To             StringOrSlice `yaml:"to"`
	IsHierarchy    bool          `yaml:"is_hierarchy"`
	TreeScope      string        `yaml:"tree_scope"`
	Acyclic        bool          `yaml:"acyclic"`
	ExclusiveGroup string        `yaml:"exclusive_group"`
}

func (r RelationRule) allows(from, to string) bool {
	return allowsEntity(r.From, from) && allowsEntity(r.To, to)
}

func allowsEntity(entities StringOrSlice, entity string) bool {
	return len(entities) == 0 || slices.Contains(entities, entity)
}

type HierarchyRule struct {
	Name           string
	Source         enum.HierarchySource
	OnlyInEntities []string `yaml:"only_in_entities"`
	Enabled        *bool
}

func openVault(root string) (*os.Root, *Schema, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, err
	}
	rules, _, err := loadSchema(dir)
	if err != nil {
		dir.Close()
		return nil, nil, err
	}
	return dir, rules, nil
}

// Compiled schemas are immutable. Share just the last one by content across
// readers, always checking the actual YAML bytes (even after an atomic save).
var lastSchema atomic.Pointer[Schema]

func loadSchema(root *os.Root) (*Schema, string, error) {
	raw, locals, err := readSchemas(root)
	if err != nil {
		return nil, "", err
	}
	hash := schemasDigest(raw, locals)
	if s := lastSchema.Load(); s != nil && s.digest == hash {
		return s, hash, nil
	}
	s, err := compileSchemas(raw, locals)
	if err != nil {
		if !strings.Contains(err.Error(), schemaFilename) {
			return nil, "", fmt.Errorf("%s: %w", schemaFilename, err)
		}
		return nil, "", err
	}
	s.digest = hash
	lastSchema.Store(s)
	return s, hash, nil
}

func currentSchemaDigest(root *os.Root) (string, error) {
	raw, locals, err := readSchemas(root)
	if err != nil {
		return "", err
	}
	return schemasDigest(raw, locals), nil
}

func readSchema(root *os.Root) ([]byte, error) {
	var raw []byte
	info, err := root.Lstat(schemaFilename)
	if err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s must be a regular file", schemaFilename)
		}
		raw, err = root.ReadFile(schemaFilename)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func compileIgnoreFilter(raw []byte) (*Schema, error) {
	s := &Schema{}
	if err := yaml.Unmarshal(defaults, s); err != nil {
		return nil, err
	}
	defaultIgnore := s.Ignore.Paths
	if len(raw) > 0 {
		var onlyIgnore struct {
			Ignore struct {
				Paths []string `yaml:"paths"`
			} `yaml:"ignore"`
		}
		if err := yaml.Unmarshal(raw, &onlyIgnore); err == nil && len(onlyIgnore.Ignore.Paths) > 0 {
			s.Ignore.Paths = append(onlyIgnore.Ignore.Paths, defaultIgnore...)
		}
	}
	validGlob := func(glob string) bool {
		return fs.ValidPath(glob) && !strings.Contains(glob, "\\") && doublestar.ValidatePattern(glob)
	}
	s.ignoreParts = make(map[string]bool)
	for _, glob := range s.Ignore.Paths {
		if !validGlob(glob) {
			continue
		}
		part, prefix := strings.CutPrefix(glob, "**/")
		part, suffix := strings.CutSuffix(part, "/**")
		if prefix && suffix && !strings.ContainsAny(part, "/*?{[") {
			s.ignoreParts[part] = true
		} else {
			s.ignoreGlobs = append(s.ignoreGlobs, glob)
		}
	}
	return s, nil
}

func readSchemas(root *os.Root) ([]byte, []localSchemaFile, error) {
	raw, err := readSchema(root)
	if err != nil {
		return nil, nil, err
	}
	filter, err := compileIgnoreFilter(raw)
	if err != nil {
		return nil, nil, err
	}
	var locals []localSchemaFile
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if p == "." {
				return walkErr
			}
			return nil
		}
		if d.IsDir() {
			if p != "." && (p == ".leaf" || filter.IsIgnored(p)) {
				return fs.SkipDir
			}
			return nil
		}
		if p == schemaFilename || path.Base(p) != schemaFilename {
			return nil
		}
		if filter.IsIgnored(p) {
			return nil
		}
		info, err := root.Lstat(p)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s must be a regular file", p)
		}
		data, err := root.ReadFile(p)
		if err != nil {
			return err
		}
		locals = append(locals, localSchemaFile{dir: path.Dir(p), raw: data})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	// Deepest directories first so more specific local schemas take precedence.
	slices.SortFunc(locals, func(a, b localSchemaFile) int {
		da := strings.Count(a.dir, "/")
		db := strings.Count(b.dir, "/")
		return cmp.Or(cmp.Compare(db, da), strings.Compare(a.dir, b.dir))
	})
	return raw, locals, nil
}

func schemaDigest(raw []byte) string {
	return schemasDigest(raw, nil)
}

func schemasDigest(raw []byte, locals []localSchemaFile) string {
	// All schema layers affect persisted metadata, including when the vault has no
	// schema.yaml. Any change to root or local rules must reclassify notes.
	parts := make([][]byte, 0, 2+len(locals)*2)
	parts = append(parts, defaults, raw)
	for _, local := range locals {
		parts = append(parts, []byte(local.dir), local.raw)
	}
	return digest(bytes.Join(parts, []byte{0}))
}

func compileSchema(raw []byte) (*Schema, error) {
	return compileSchemas(raw, nil)
}

func compileSchemas(raw []byte, locals []localSchemaFile) (*Schema, error) {
	s := &Schema{relations: map[string]RelationRule{}, allowedKeys: map[string]bool{}}
	if err := yaml.Unmarshal(defaults, s); err != nil {
		return nil, err
	}
	defaultIgnore := s.Ignore.Paths
	defaultKeys := s.Keys
	if len(raw) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(s); err != nil && err != io.EOF {
			return nil, fmt.Errorf("%s: %w", schemaFilename, err)
		}
		var extra yaml.Node
		if err := dec.Decode(&extra); err != io.EOF {
			return nil, fmt.Errorf("%s: expected one YAML document", schemaFilename)
		}
		for _, glob := range defaultIgnore {
			if !slices.Contains(s.Ignore.Paths, glob) {
				s.Ignore.Paths = append(s.Ignore.Paths, glob)
			}
		}
	}

	// Parse and layer local subdirectory schema.yaml files (deepest first).
	var localEntities []EntityRule
	for _, local := range locals {
		filePath := path.Join(local.dir, schemaFilename)
		if len(bytes.TrimSpace(local.raw)) == 0 {
			continue
		}
		var sub localSchemaYAML
		dec := yaml.NewDecoder(bytes.NewReader(local.raw))
		dec.KnownFields(true)
		if err := dec.Decode(&sub); err != nil && err != io.EOF {
			return nil, fmt.Errorf("%s: %w", filePath, err)
		}
		var extra yaml.Node
		if err := dec.Decode(&extra); err != io.EOF {
			return nil, fmt.Errorf("%s: expected one YAML document", filePath)
		}
		s.localFiles = append(s.localFiles, filePath)
		for i := range sub.Entities {
			e := &sub.Entities[i]
			e.ScopeDir = local.dir
			if e.Match.Path != "" {
				if strings.HasPrefix(e.Match.Path, "/") || strings.Contains(e.Match.Path, "..") {
					return nil, fmt.Errorf("%s: entity %q path %q must be relative to %s/", filePath, e.Entity, e.Match.Path, local.dir)
				}
				e.Match.Path = path.Join(local.dir, e.Match.Path)
			} else {
				e.Match.Path = local.dir + "/**"
			}
			localEntities = append(localEntities, *e)
		}
		if len(sub.Properties) > 0 {
			s.scopedProperties = append(s.scopedProperties, scopedPropertyMap{
				dir:        local.dir,
				properties: sub.Properties,
			})
		}
		s.Relations = append(s.Relations, sub.Relations...)
		s.Hierarchies = append(s.Hierarchies, sub.Hierarchies...)
		for _, v := range sub.Views {
			if v.Anchor != "" {
				if strings.HasPrefix(v.Anchor, "/") {
					v.Anchor = strings.TrimPrefix(v.Anchor, "/")
				} else if !pathInDir(v.Anchor, local.dir) {
					v.Anchor = path.Join(local.dir, v.Anchor)
				}
			} else if v.Folder == "" {
				v.Folder = local.dir
			}
			s.Views = append(s.Views, v)
		}
		s.Keys = append(s.Keys, sub.Keys...)
		if g := strings.TrimSpace(sub.Guidelines); g != "" {
			s.localGuidelines = append(s.localGuidelines, scopedGuideline{dir: local.dir, text: g})
		}
	}
	if len(localEntities) > 0 {
		s.Entities = append(localEntities, s.Entities...)
	}
	for _, key := range slices.Concat(defaultKeys, s.Keys) {
		if key = normalizeKey(key); key == "" {
			return nil, fmt.Errorf("empty property key")
		}
		s.allowedKeys[key] = true
	}
	validGlob := func(glob string) bool {
		return fs.ValidPath(glob) && !strings.Contains(glob, "\\") && doublestar.ValidatePattern(glob)
	}
	s.ignoreParts = make(map[string]bool)
	for _, glob := range s.Ignore.Paths {
		if !validGlob(glob) {
			return nil, fmt.Errorf("invalid ignore glob %q", glob)
		}
		// **/literal/** excludes a path containing that whole component.
		part, prefix := strings.CutPrefix(glob, "**/")
		part, suffix := strings.CutSuffix(part, "/**")
		if prefix && suffix && !strings.ContainsAny(part, "/*?{[") {
			s.ignoreParts[part] = true
		} else {
			s.ignoreGlobs = append(s.ignoreGlobs, glob)
		}
	}
	entities := map[string]bool{"note": true}
	for i := range s.Entities {
		r := &s.Entities[i]
		r.Entity = normalizeKey(r.Entity)
		m := r.Match
		if r.Entity == "" || (m.Path == "" && m.FilenameRegex == "" && m.TagPrefix == "" && m.Frontmatter == nil) {
			return nil, fmt.Errorf("entities[%d] requires an entity and a match condition", i)
		}
		entities[r.Entity] = true
		if m.Path != "" && !validGlob(m.Path) {
			return nil, fmt.Errorf("invalid path glob %q", m.Path)
		}
		if fm := m.Frontmatter; fm != nil {
			fm.Key = normalizeKey(fm.Key)
			if fm.Key == "" {
				return nil, fmt.Errorf("empty frontmatter match key")
			}
			s.allowedKeys[fm.Key] = true
		}
		if m.FilenameRegex != "" {
			var err error
			r.re, err = regexp.Compile(m.FilenameRegex)
			if err != nil {
				return nil, err
			}
		}
		for i, key := range r.RequiredKeys {
			key = normalizeKey(key)
			if key == "" {
				return nil, fmt.Errorf("entity %q has an empty required key", r.Entity)
			}
			r.RequiredKeys[i] = key
			s.allowedKeys[key] = true
		}
		for i, heading := range r.RequiredHeadings {
			heading = strings.TrimSpace(heading)
			if heading == "" {
				return nil, fmt.Errorf("entity %q has an empty required heading", r.Entity)
			}
			r.RequiredHeadings[i] = heading
		}
		for _, block := range slices.Sorted(maps.Keys(r.ProtectedBlocks)) {
			content := r.ProtectedBlocks[block]
			if !fieldName.MatchString(block) || strings.Contains(content, "<!-- leaf:") || strings.Contains(content, "<!-- /leaf:") {
				return nil, fmt.Errorf("invalid protected block %q in entity %q", block, r.Entity)
			}
		}
	}
	s.entityNames = slices.Sorted(maps.Keys(entities))
	for i := range s.Relations {
		r := &s.Relations[i]
		r.Name = normalizeKey(r.Name)
		r.ExclusiveGroup = normalizeKey(r.ExclusiveGroup)
		r.TreeScope = strings.TrimSpace(r.TreeScope)
		if _, exists := s.relations[r.Name]; r.Name == "" || exists {
			return nil, fmt.Errorf("empty or duplicate relation name %q", r.Name)
		}
		for _, entity := range slices.Concat(r.From, r.To) {
			if !entities[entity] {
				return nil, fmt.Errorf("relation %q references undeclared entity %q", r.Name, entity)
			}
		}
		s.relations[r.Name] = *r
		s.allowedKeys[r.Name] = true
	}
	if err := s.compileProperties(); err != nil {
		return nil, err
	}
	s.SupersessionRelation = normalizeKey(s.SupersessionRelation)
	if _, ok := s.relations[s.SupersessionRelation]; s.SupersessionRelation != "" && !ok {
		return nil, fmt.Errorf("supersession_relation %q must name a declared relation", s.SupersessionRelation)
	}

	hierarchyNames := make(map[string]bool, len(s.Hierarchies))
	for i := range s.Hierarchies {
		h := &s.Hierarchies[i]
		h.Name = strings.TrimSpace(h.Name)
		if h.Name == "" || hierarchyNames[h.Name] {
			return nil, fmt.Errorf("empty or duplicate hierarchy name %q", h.Name)
		}
		hierarchyNames[h.Name] = true
		for i, entity := range h.OnlyInEntities {
			h.OnlyInEntities[i] = normalizeKey(entity)
		}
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
	for _, r := range s.Relations {
		if r.TreeScope != "" && slices.Contains(s.folders, r.TreeScope) {
			return nil, fmt.Errorf("relation %q tree_scope conflicts with folder hierarchy %q", r.Name, r.TreeScope)
		}
	}
	slices.Sort(s.folders)
	if err := s.compileViews(entities); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Schema) compileViews(entities map[string]bool) error {
	seen := make(map[string]bool, len(s.Views))
	for i := range s.Views {
		v := &s.Views[i]
		v.Name = strings.TrimSpace(v.Name)
		v.Description = strings.TrimSpace(v.Description)
		v.Anchor = strings.TrimPrefix(strings.TrimSpace(v.Anchor), "/")
		v.Direction = normalizeKey(v.Direction)
		v.Relation = normalizeKey(v.Relation)
		v.TreeScope = strings.TrimSpace(v.TreeScope)
		v.Entity = normalizeKey(v.Entity)
		v.Folder = strings.Trim(strings.TrimSpace(v.Folder), "/")
		v.Query = strings.TrimSpace(v.Query)
		if v.Name == "" || seen[v.Name] {
			return fmt.Errorf("empty or duplicate view name %q", v.Name)
		}
		seen[v.Name] = true
		if v.Direction != "" {
			switch v.Direction {
			case "self", "ancestors", "descendants", "siblings", "outgoing", "incoming", "neighbors":
			default:
				return fmt.Errorf("view %q: unknown direction %q", v.Name, v.Direction)
			}
		}
		if v.MaxDepth < 0 {
			return fmt.Errorf("view %q: max_depth must be non-negative", v.Name)
		}
		if v.Entity != "" && !entities[v.Entity] {
			return fmt.Errorf("view %q: unknown entity %q", v.Name, v.Entity)
		}
		for ti, tag := range v.Tags {
			v.Tags[ti] = strings.TrimPrefix(strings.TrimSpace(tag), "#")
		}
		if len(v.Where) > 0 {
			normalized := make(map[string]any, len(v.Where))
			for rawKey, cond := range v.Where {
				key := normalizeKey(rawKey)
				if !s.hasTypedProperty(key) {
					return fmt.Errorf("view %q: where references undeclared property %q", v.Name, rawKey)
				}
				if opMap, ok := cond.(map[string]any); ok {
					cleanOps := make(map[string]any, len(opMap))
					for op, val := range opMap {
						op = normalizeKey(op)
						switch op {
						case "eq", "ne", "gt", "gte", "lt", "lte":
							cleanOps[op] = val
						default:
							return fmt.Errorf("view %q: where property %q has unknown operator %q", v.Name, key, op)
						}
					}
					normalized[key] = cleanOps
				} else {
					normalized[key] = cond
				}
			}
			v.Where = normalized
		}
	}
	return nil
}

func (s *Schema) outlineNames(entity string) []string {
	var names []string
	for _, h := range s.outlines {
		if allowsEntity(h.OnlyInEntities, entity) {
			names = append(names, h.Name)
		}
	}
	return names
}
func (s *Schema) IsIgnored(p string) bool {
	for part := range strings.SplitSeq(p, "/") {
		if s.ignoreParts[part] {
			return true
		}
	}
	for cur := p; len(s.ignoreGlobs) != 0 && cur != "." && cur != "/"; cur = path.Dir(cur) {
		for _, glob := range s.ignoreGlobs {
			if doublestar.MatchUnvalidated(glob, cur) {
				return true
			}
		}
	}
	return false
}
func (s *Schema) Classify(p, base string, props map[string]string, tags []string) string {
	if r := s.matchEntity(p, base, props, tags); r != nil {
		return r.Entity
	}
	return "note"
}

func (r *EntityRule) matchesPath(p, base string) bool {
	return (r.Match.Path == "" || doublestar.MatchUnvalidated(r.Match.Path, p)) && (r.re == nil || r.re.MatchString(base))
}

func (s *Schema) matchEntity(p, base string, props map[string]string, tags []string) *EntityRule {
	for i := range s.Entities {
		r := &s.Entities[i]
		m := r.Match
		if !r.matchesPath(p, base) {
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
		return r
	}
	return nil
}
func (s *Schema) ResolveRelation(key string) (string, bool) {
	key = normalizeKey(key)
	return key, s.relations[key].IsHierarchy
}

func (s *Schema) propertyScope(relation, fallback string) string {
	return cmp.Or(s.relations[relation].TreeScope, fallback)
}

func (s *Schema) relationNames(from string, match func(RelationRule) bool) []string {
	var names []string
	for _, r := range s.Relations {
		if allowsEntity(r.From, from) && match(r) {
			names = append(names, r.Name)
		}
	}
	return names
}

func normalizeKey(key string) string { return strings.ToLower(strings.TrimSpace(key)) }

func pathInDir(notePath, dir string) bool {
	if dir == "" {
		return true
	}
	return notePath == dir || strings.HasPrefix(notePath, dir+"/")
}

// MergedYAML serializes the effective vault schema (root + all local schemas)
// for the frontend UI.
func (s *Schema) MergedYAML() (string, error) {
	type exportProperty struct {
		Type    string   `yaml:"type"`
		Values  []string `yaml:"values,omitempty"`
		Min     *float64 `yaml:"min,omitempty"`
		Max     *float64 `yaml:"max,omitempty"`
		Default any      `yaml:"default,omitempty"`
	}
	exportProps := func(in map[string]PropertyRule) map[string]exportProperty {
		if len(in) == 0 {
			return nil
		}
		out := make(map[string]exportProperty, len(in))
		for k, r := range in {
			out[k] = exportProperty{Type: r.Type, Values: r.Values, Min: r.Min, Max: r.Max, Default: r.Default}
		}
		return out
	}
	type exportEntity struct {
		Entity           string                    `yaml:"entity"`
		Description      string                    `yaml:"description,omitempty"`
		ScopeDir         string                    `yaml:"scope_dir,omitempty"`
		RequiredKeys     []string                  `yaml:"required_keys,omitempty"`
		RequiredHeadings []string                  `yaml:"required_headings,omitempty"`
		Properties       map[string]exportProperty `yaml:"properties,omitempty"`
		ProtectedBlocks  map[string]string         `yaml:"protected_blocks,omitempty"`
		Match            any                       `yaml:"match"`
	}
	type exportScopedProps struct {
		ScopeDir   string                    `yaml:"scope_dir"`
		Properties map[string]exportProperty `yaml:"properties"`
	}
	type exportDoc struct {
		Properties           map[string]exportProperty `yaml:"properties,omitempty"`
		ScopedProperties     []exportScopedProps       `yaml:"scoped_properties,omitempty"`
		Entities             []exportEntity            `yaml:"entities,omitempty"`
		Relations            []RelationRule            `yaml:"relations,omitempty"`
		Views                []ViewRule                `yaml:"views,omitempty"`
		Keys                 []string                  `yaml:"keys,omitempty"`
		SupersessionRelation string                    `yaml:"supersession_relation,omitempty"`
		Lint                 struct {
			Enforce bool `yaml:"enforce,omitempty"`
		} `yaml:"lint,omitempty"`
	}
	doc := exportDoc{
		Properties:           exportProps(s.Properties),
		Relations:            s.Relations,
		Views:                s.Views,
		Keys:                 s.Keys,
		SupersessionRelation: s.SupersessionRelation,
	}
	doc.Lint.Enforce = s.Lint.Enforce
	for _, sp := range s.scopedProperties {
		doc.ScopedProperties = append(doc.ScopedProperties, exportScopedProps{
			ScopeDir:   sp.dir,
			Properties: exportProps(sp.properties),
		})
	}
	for _, e := range s.Entities {
		doc.Entities = append(doc.Entities, exportEntity{
			Entity:           e.Entity,
			Description:      e.Description,
			ScopeDir:         e.ScopeDir,
			RequiredKeys:     e.RequiredKeys,
			RequiredHeadings: e.RequiredHeadings,
			Properties:       exportProps(e.Properties),
			ProtectedBlocks:  e.ProtectedBlocks,
			Match:            e.Match,
		})
	}
	data, err := yaml.Marshal(doc)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
