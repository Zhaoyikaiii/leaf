package index

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	schemaFilename  = "schema.yaml"
	propertyInstant = "2006-01-02T15:04:05.000000000Z"
)

//go:embed default.yaml
var defaults []byte

type ConditionalConstraint struct {
	When    map[string]string `yaml:"when" json:"when"`
	Require []string          `yaml:"require,omitempty" json:"require,omitempty"`
	Forbid  []string          `yaml:"forbid,omitempty" json:"forbid,omitempty"`
	Message string            `yaml:"message,omitempty" json:"message,omitempty"`
}

type Schema struct {
	Ignore               struct{ Paths []string } `yaml:"ignore"`
	Properties           map[string]PropertyRule  `yaml:"properties" json:"properties,omitempty"`
	Entities             []EntityRule             `yaml:"entities" json:"entities,omitempty"`
	Relations            []RelationRule           `yaml:"relations" json:"relations,omitempty"`
	Hierarchies          []HierarchyRule          `yaml:"hierarchies" json:"-"`
	Constraints          []ConditionalConstraint  `yaml:"constraints,omitempty" json:"constraints,omitempty"`
	Keys                 []string                 `yaml:"keys" json:"keys,omitempty"`
	Guidelines           string                   `yaml:"guidelines" json:"-"`
	SupersessionRelation string                   `yaml:"supersession_relation" json:"supersession_relation,omitempty"`
	Lint                 struct{ Enforce bool }   `yaml:"lint"`
	relations            map[string]RelationRule
	queryProperties      map[string]PropertyRule
	scopedProperties     []scopedPropertyMap
	scopedConstraints    []scopedConstraintSet
	hasTransitions       bool
	localGuidelines      []scopedGuideline
	localFiles           []string
	allowedKeys          map[string]bool
	entityNames          []string
	outlines             []HierarchyRule
	folders              []string
	ignoreParts          map[string]bool
	ignoreGlobs          []string
	digest               string
	hasTagEntity         bool
	pathRules            []*EntityRule
	baselineRoot         string
}
type scopedPropertyMap struct {
	Dir        string                  `yaml:"scope_dir"`
	Properties map[string]PropertyRule `yaml:"properties"`
}
type scopedConstraintSet struct {
	Dir         string                  `yaml:"scope_dir"`
	Constraints []ConditionalConstraint `yaml:"constraints"`
	allowedKeys map[string]bool
}
type scopedGuideline struct{ dir, text string }
type localSchemaFile struct {
	dir string
	raw []byte
}
type frontmatterMatch struct{ Key, Equals string }
type EntityRule struct {
	Entity           string                  `yaml:"entity"`
	Description      string                  `yaml:"description,omitempty"`
	ScopeDir         string                  `yaml:"scope_dir,omitempty"`
	RequiredKeys     []string                `yaml:"required_keys,omitempty"`
	RequiredHeadings []string                `yaml:"required_headings,omitempty"`
	Naming           *EntityNaming           `yaml:"naming,omitempty"`
	Layout           *EntityLayout           `yaml:"layout,omitempty"`
	PathsSince       string                  `yaml:"paths_since,omitempty"`
	Properties       map[string]PropertyRule `yaml:"properties,omitempty"`
	ProtectedBlocks  map[string]string       `yaml:"protected_blocks,omitempty"`
	Constraints      []ConditionalConstraint `yaml:"constraints,omitempty"`
	Match            struct {
		Path          string            `yaml:"path,omitempty"`
		FilenameRegex string            `yaml:"filename_regex,omitempty"`
		TagPrefix     string            `yaml:"tag_prefix,omitempty"`
		Frontmatter   *frontmatterMatch `yaml:"frontmatter,omitempty"`
	} `yaml:"match"`
	re          *regexp.Regexp
	source      string
	legacyPaths func() (map[string]bool, error)
}
type StringOrSlice []string

func (s *StringOrSlice) UnmarshalYAML(v *yaml.Node) error {
	nodes := iff(v.Kind == yaml.SequenceNode, v.Content, []*yaml.Node{v})
	res := make(StringOrSlice, 0, len(nodes))
	for _, n := range nodes {
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
			return fmt.Errorf("line %d: expected an entity name or a list of entity names", n.Line)
		}
		if name := normalizeKey(n.Value); name != "" {
			res = append(res, name)
		}
	}
	*s = res
	return nil
}

type RelationRule struct {
	Name           string        `yaml:"name"`
	Description    string        `yaml:"description,omitempty"`
	From           StringOrSlice `yaml:"from,omitempty"`
	To             StringOrSlice `yaml:"to,omitempty"`
	IsHierarchy    bool          `yaml:"is_hierarchy,omitempty"`
	TreeScope      string        `yaml:"tree_scope,omitempty"`
	Acyclic        bool          `yaml:"acyclic,omitempty"`
	ExclusiveGroup string        `yaml:"exclusive_group,omitempty"`
}

func (r RelationRule) allows(from, to string) bool {
	return allowsEntity(r.From, from) && allowsEntity(r.To, to)
}
func allowsEntity(es StringOrSlice, e string) bool { return len(es) == 0 || slices.Contains(es, e) }

type HierarchyRule struct {
	Name           string
	Source         HierarchySource
	OnlyInEntities []string `yaml:"only_in_entities"`
	Enabled        *bool
}
type PropertyRule struct {
	Type        string              `yaml:"type" json:"type"`
	Values      []string            `yaml:"values,omitempty" json:"values,omitempty"`
	Min         *float64            `yaml:"min,omitempty" json:"min,omitempty"`
	Max         *float64            `yaml:"max,omitempty" json:"max,omitempty"`
	Unique      bool                `yaml:"unique,omitempty" json:"unique,omitempty"`
	Transitions map[string][]string `yaml:"transitions,omitempty" json:"transitions,omitempty"`
	DefaultNode yaml.Node           `yaml:"default,omitempty" json:"-"`
	Default     any                 `yaml:"-" json:"-"`
}

func (r PropertyRule) MarshalYAML() (any, error) {
	return struct {
		Type        string              `yaml:"type"`
		Values      []string            `yaml:"values,omitempty"`
		Min         *float64            `yaml:"min,omitempty"`
		Max         *float64            `yaml:"max,omitempty"`
		Unique      bool                `yaml:"unique,omitempty"`
		Transitions map[string][]string `yaml:"transitions,omitempty"`
		Default     any                 `yaml:"default,omitempty"`
	}{r.Type, r.Values, r.Min, r.Max, r.Unique, r.Transitions, r.Default}, nil
}

type dirStamp struct {
	rel                  string
	mtimeNsec, ctimeNsec int64
}

func (d dirStamp) matches(v fileVersion) bool {
	return d.ctimeNsec != 0 && d.ctimeNsec == v.ctimeNsec && d.mtimeNsec == v.mtimeNsec
}

type fileStamp struct {
	rel string
	fileVersion
	present bool
}
type cachedVaultSchema struct {
	rules   *Schema
	dirs    []dirStamp
	schemas []fileStamp
}

var (
	lastSchema    atomic.Pointer[Schema]
	schemaCacheMu sync.RWMutex
	schemaCache   = map[string]*cachedVaultSchema{}
)

func checkSchemaDirs(absRoot string, rootVersion fileVersion, rootEntries []fastDirent, c *cachedVaultSchema) bool {
	if c == nil || len(c.dirs) == 0 || !c.dirs[0].matches(rootVersion) {
		return false
	}
	for _, ds := range c.dirs[1:] {
		if rootEntries != nil && !strings.Contains(ds.rel, "/") {
			if e, ok := findRootEntry(rootEntries, ds.rel); !ok || e.kind != 2 || !ds.matches(e.fileVersion) {
				return false
			}
		} else if info, err := os.Lstat(filepath.Join(absRoot, filepath.FromSlash(ds.rel))); err != nil || !info.IsDir() || !ds.matches(versionOf(info)) {
			return false
		}
	}
	return true
}

func findRootEntry(entries []fastDirent, name string) (fastDirent, bool) {
	if i, ok := slices.BinarySearchFunc(entries, name, func(e fastDirent, t string) int { return strings.Compare(e.name, t) }); ok {
		return entries[i], true
	}
	return fastDirent{}, false
}

func checkSchemaFiles(absRoot string, rootEntries []fastDirent, c *cachedVaultSchema) bool {
	for _, file := range c.schemas {
		if file.rel == schemaFilename {
			if e, ok := findRootEntry(rootEntries, schemaFilename); ok != file.present || (ok && (e.kind != 1 || !e.fileVersion.matches(file.fileVersion))) {
				return false
			}
		} else if info, err := os.Lstat(filepath.Join(absRoot, filepath.FromSlash(file.rel))); err != nil || !info.Mode().IsRegular() || !file.fileVersion.matches(versionOf(info)) {
			return false
		}
	}
	return true
}
func openVaultFast(root string) (string, *Schema, []fastDirent, error) {
	abs, err := filepath.Abs(root)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return "", nil, nil, err
	}
	rootInfo, err := os.Stat(abs)
	if err != nil || !rootInfo.IsDir() {
		return "", nil, nil, cmp.Or(err, fmt.Errorf("%s is not a directory", root))
	}
	rootVersion := versionOf(rootInfo)
	rootEntries, err := readDirFast(abs, nil)
	if err != nil {
		return "", nil, nil, err
	}
	schemaCacheMu.RLock()
	cached := schemaCache[abs]
	schemaCacheMu.RUnlock()
	if checkSchemaDirs(abs, rootVersion, rootEntries, cached) && checkSchemaFiles(abs, rootEntries, cached) {
		return abs, cached.rules, rootEntries, nil
	}
	dir, err := os.OpenRoot(abs)
	if err != nil {
		return "", nil, nil, err
	}
	defer dir.Close()
	rules, _, err := loadSchema(dir)
	return abs, rules, rootEntries, err
}
func openVault(root string) (*os.Root, *Schema, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, err
	}
	if _, rules, _, fastErr := openVaultFast(root); fastErr == nil {
		return dir, rules, nil
	}
	rules, _, err := loadSchema(dir)
	if err != nil {
		dir.Close()
		return nil, nil, err
	}
	return dir, rules, nil
}
func compileOrReuseSchema(root string, raw []byte, locals []localSchemaFile) (*Schema, string, error) {
	hash := schemasDigest(raw, locals)
	if s := lastSchema.Load(); s != nil && s.digest == hash && (s.baselineRoot == "" || s.baselineRoot == root) {
		return s, hash, nil
	}
	s, err := compileSchemas(raw, locals)
	if err != nil {
		return nil, "", iff(strings.Contains(err.Error(), schemaFilename), err, fmt.Errorf("%s: %w", schemaFilename, err))
	}
	s.bindPathBaselines(root)
	s.digest = hash
	lastSchema.Store(s)
	return s, hash, nil
}
func loadSchema(root *os.Root) (*Schema, string, error) {
	abs, err := filepath.Abs(root.Name())
	if err != nil {
		return nil, "", err
	}
	info, err := root.Stat(".")
	if err != nil {
		return nil, "", err
	}
	v := versionOf(info)
	raw, stamp, err := readRootSchema(root)
	if err != nil {
		return nil, "", err
	}
	// 只有根配置时，每次都核对配置内容。目录未变即可确定没有新增局部配置。
	schemaCacheMu.RLock()
	cached := schemaCache[abs]
	schemaCacheMu.RUnlock()
	if cached != nil && len(cached.schemas) == 1 && cached.rules.digest == schemasDigest(raw, nil) {
		if current, err := os.Stat(abs); err == nil && os.SameFile(info, current) && checkSchemaDirs(abs, v, nil, cached) {
			return cached.rules, cached.rules.digest, nil
		}
	}
	locals, dirs, schemas, err := scanLocalSchemas(root, raw, stamp, v)
	if err != nil {
		return nil, "", err
	}
	rules, hash, err := compileOrReuseSchema(abs, raw, locals)
	if err != nil {
		return nil, "", err
	}
	schemaCacheMu.Lock()
	schemaCache[abs] = &cachedVaultSchema{rules: rules, dirs: dirs, schemas: schemas}
	schemaCacheMu.Unlock()
	return rules, hash, nil
}
func currentSchemaDigest(root *os.Root) (string, error) {
	_, hash, err := loadSchema(root)
	return hash, err
}
func validGlob(glob string) bool {
	return fs.ValidPath(glob) && !strings.Contains(glob, "\\") && doublestar.ValidatePattern(glob)
}
func (s *Schema) buildIgnore(strict bool) error {
	s.ignoreParts, s.ignoreGlobs = map[string]bool{}, nil
	for _, glob := range s.Ignore.Paths {
		if !validGlob(glob) {
			if strict {
				return fmt.Errorf("invalid ignore glob %q", glob)
			}
			continue
		}
		part, pfx := strings.CutPrefix(glob, "**/")
		part, sfx := strings.CutSuffix(part, "/**")
		if pfx && sfx && !strings.ContainsAny(part, "/*?{[") {
			s.ignoreParts[part] = true
		} else {
			s.ignoreGlobs = append(s.ignoreGlobs, glob)
		}
	}
	return nil
}
func compileIgnoreFilter(raw []byte) (*Schema, error) {
	s := &Schema{}
	if err := yaml.Unmarshal(defaults, s); err != nil {
		return nil, err
	}
	var only Schema
	if len(raw) > 0 && yaml.Unmarshal(raw, &only) == nil && len(only.Ignore.Paths) > 0 {
		s.Ignore.Paths = append(only.Ignore.Paths, s.Ignore.Paths...)
	}
	_ = s.buildIgnore(false)
	return s, nil
}
func readSchemas(root *os.Root) ([]byte, []localSchemaFile, error) {
	raw, stamp, err := readRootSchema(root)
	if err != nil {
		return nil, nil, err
	}
	locals, _, _, err := scanLocalSchemas(root, raw, stamp, fileVersion{})
	return raw, locals, err
}
func readRootSchema(root *os.Root) ([]byte, fileStamp, error) {
	stamp := fileStamp{rel: schemaFilename}
	info, err := root.Lstat(schemaFilename)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, stamp, nil
	}
	if err != nil {
		return nil, stamp, err
	}
	if !info.Mode().IsRegular() {
		return nil, stamp, fmt.Errorf("%s must be a regular file", schemaFilename)
	}
	raw, err := root.ReadFile(schemaFilename)
	return raw, fileStamp{schemaFilename, versionOf(info), true}, err
}
func scanLocalSchemas(root *os.Root, raw []byte, stamp fileStamp, v fileVersion) ([]localSchemaFile, []dirStamp, []fileStamp, error) {
	schemas := []fileStamp{stamp}
	filter, _ := compileIgnoreFilter(raw)
	dirs := []dirStamp{{"", v.mtimeNsec, v.ctimeNsec}}
	var locals []localSchemaFile
	err := fs.WalkDir(schemaWalkFS(root), ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return iff(p == ".", walkErr, nil)
		}
		if d.IsDir() {
			if p == "." {
				return nil
			}
			if p != ".wuwei" && filter.IsIgnored(p) {
				return fs.SkipDir
			}
			if v.ctimeNsec != 0 {
				info, err := d.Info()
				if err != nil {
					return err
				}
				dirs = append(dirs, dirStamp{p, info.ModTime().UnixNano(), changeTime(info)})
			}
			return nil
		}
		if p == schemaFilename || path.Base(p) != schemaFilename || (p != ".wuwei/schema.yaml" && filter.IsIgnored(p)) {
			return nil
		}
		info, err := root.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			return cmp.Or(err, fmt.Errorf("%s must be a regular file", p))
		}
		data, err := root.ReadFile(p)
		if err == nil {
			schemas = append(schemas, fileStamp{p, versionOf(info), true})
			locals = append(locals, localSchemaFile{dir: path.Dir(p), raw: data})
		}
		return err
	})
	sortSchemas(locals)
	return locals, dirs, schemas, err
}
func sortSchemas(locals []localSchemaFile) {
	slices.SortFunc(locals, func(a, b localSchemaFile) int {
		// .wuwei/schema.yaml adds vault-wide entities after directory-specific rules.
		if a.dir != b.dir && (a.dir == ".wuwei" || b.dir == ".wuwei") {
			return iff(a.dir == ".wuwei", 1, -1)
		}
		return cmp.Or(cmp.Compare(strings.Count(b.dir, "/"), strings.Count(a.dir, "/")), strings.Compare(a.dir, b.dir))
	})
}
func schemasDigest(raw []byte, locals []localSchemaFile) string {
	// Reclassify cached links when inline relation boundaries change, even
	// if neither the note nor its schema has changed on disk.
	parts := [][]byte{[]byte("inline-relations-v2"), defaults, raw}
	for _, l := range locals {
		parts = append(parts, []byte(l.dir), l.raw)
	}
	return digest(bytes.Join(parts, []byte{0}))
}
func compileSchema(raw []byte) (*Schema, error) { return compileSchemas(raw, nil) }
func decodeSingleYAML(file string, raw []byte, dst any) error {
	wrap := func(err error) error { return iff(file == "", err, fmt.Errorf("%s: %w", file, err)) }
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil && err != io.EOF {
		return wrap(err)
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return wrap(errors.New("expected one YAML document"))
	}
	return nil
}
func compileSchemas(raw []byte, locals []localSchemaFile) (*Schema, error) {
	s := &Schema{relations: map[string]RelationRule{}, allowedKeys: map[string]bool{}}
	if err := yaml.Unmarshal(defaults, s); err != nil {
		return nil, err
	}
	defIgnore, defKeys := s.Ignore.Paths, s.Keys
	if len(raw) > 0 {
		if err := decodeSingleYAML(schemaFilename, raw, s); err != nil {
			return nil, err
		}
		for _, g := range defIgnore {
			if !slices.Contains(s.Ignore.Paths, g) {
				s.Ignore.Paths = append(s.Ignore.Paths, g)
			}
		}
	}
	var localEnts []EntityRule
	for _, l := range locals {
		if len(bytes.TrimSpace(l.raw)) == 0 {
			continue
		}
		fp, sub := path.Join(l.dir, schemaFilename), Schema{}
		if l.dir == ".wuwei" {
			var extra struct {
				Entities []EntityRule `yaml:"entities"`
			}
			if err := decodeSingleYAML(fp, l.raw, &extra); err != nil {
				return nil, err
			}
			sub.Entities = extra.Entities
		} else if err := decodeSingleYAML(fp, l.raw, &sub); err != nil {
			return nil, err
		}
		s.localFiles = append(s.localFiles, fp)
		for _, e := range sub.Entities {
			e.source, e.ScopeDir = fp, iff(l.dir == ".wuwei", "", l.dir)
			if e.Match.Path != "" && (strings.HasPrefix(e.Match.Path, "/") || strings.Contains(e.Match.Path, "..")) {
				return nil, fmt.Errorf("%s: entity %q path %q must be relative to %s/", fp, e.Entity, e.Match.Path, l.dir)
			}
			if l.dir != ".wuwei" {
				e.Match.Path = iff(e.Match.Path != "", path.Join(l.dir, e.Match.Path), l.dir+"/**")
			}
			localEnts = append(localEnts, e)
		}
		if len(sub.Properties) > 0 {
			s.scopedProperties = append(s.scopedProperties, scopedPropertyMap{l.dir, sub.Properties})
		}
		if len(sub.Constraints) > 0 {
			scope := scopedConstraintSet{Dir: l.dir, Constraints: sub.Constraints, allowedKeys: make(map[string]bool)}
			if err := compileConstraints(scope.Constraints, scope.allowedKeys, fp+" "); err != nil {
				return nil, err
			}
			s.scopedConstraints = append(s.scopedConstraints, scope)
		}
		s.Relations, s.Hierarchies, s.Keys = append(s.Relations, sub.Relations...), append(s.Hierarchies, sub.Hierarchies...), append(s.Keys, sub.Keys...)
		if g := strings.TrimSpace(sub.Guidelines); g != "" {
			s.localGuidelines = append(s.localGuidelines, scopedGuideline{l.dir, g})
		}
	}
	s.Entities = append(localEnts, s.Entities...)
	for _, k := range slices.Concat(defKeys, s.Keys) {
		if k = normalizeKey(k); k == "" {
			return nil, errors.New("empty property key")
		}
		s.allowedKeys[k] = true
	}
	if err := s.buildIgnore(true); err != nil {
		return nil, err
	}
	entities := map[string]bool{"note": true}
	for i := range s.Entities {
		r := &s.Entities[i]
		r.source = cmp.Or(r.source, sourceFileForDir(r.ScopeDir))
		if r.Entity = normalizeKey(r.Entity); r.Entity == "" {
			return nil, fmt.Errorf("entities[%d] requires an entity", i)
		}
		if r.Match.Path == "" && r.Match.FilenameRegex == "" && r.Match.TagPrefix == "" && r.Match.Frontmatter == nil {
			r.Match.Frontmatter = &frontmatterMatch{"kind", r.Entity}
		}
		entities[r.Entity], s.hasTagEntity = true, s.hasTagEntity || r.Match.TagPrefix != ""
		if r.Match.Path != "" && !validGlob(r.Match.Path) {
			return nil, fmt.Errorf("invalid path glob %q", r.Match.Path)
		}
		if fm := r.Match.Frontmatter; fm != nil {
			if fm.Key = normalizeKey(fm.Key); fm.Key == "" {
				return nil, errors.New("empty frontmatter match key")
			}
			s.allowedKeys[fm.Key] = true
		}
		if r.Match.FilenameRegex != "" {
			var err error
			if r.re, err = regexp.Compile(r.Match.FilenameRegex); err != nil {
				return nil, err
			}
		}
		if r.Naming != nil || r.Layout != nil || r.PathsSince != "" {
			if err := r.compilePaths(); err != nil {
				return nil, fmt.Errorf("%s: entity %q: %w", r.source, r.Entity, err)
			}
			s.pathRules = append(s.pathRules, r)
		}
		for j, k := range r.RequiredKeys {
			if k = normalizeKey(k); k == "" {
				return nil, fmt.Errorf("entity %q has an empty required key", r.Entity)
			}
			r.RequiredKeys[j], s.allowedKeys[k] = k, true
		}
		for j, h := range r.RequiredHeadings {
			if h = strings.TrimSpace(h); h == "" {
				return nil, fmt.Errorf("entity %q has an empty required heading", r.Entity)
			}
			r.RequiredHeadings[j] = h
		}
		for blk, c := range r.ProtectedBlocks {
			if !fieldName.MatchString(blk) || strings.Contains(c, "<!-- wuwei:") || strings.Contains(c, "<!-- /wuwei:") {
				return nil, fmt.Errorf("invalid protected block %q in entity %q", blk, r.Entity)
			}
		}
		if err := compileConstraints(r.Constraints, s.allowedKeys, fmt.Sprintf("entity %q ", r.Entity)); err != nil {
			return nil, err
		}
	}
	if err := compileConstraints(s.Constraints, s.allowedKeys, ""); err != nil {
		return nil, err
	}
	s.entityNames = slices.Sorted(maps.Keys(entities))
	for i := range s.Relations {
		r := &s.Relations[i]
		r.Name, r.ExclusiveGroup, r.TreeScope = normalizeKey(r.Name), normalizeKey(r.ExclusiveGroup), strings.TrimSpace(r.TreeScope)
		if _, dup := s.relations[r.Name]; r.Name == "" || dup {
			return nil, fmt.Errorf("empty or duplicate relation name %q", r.Name)
		}
		for _, ent := range slices.Concat(r.From, r.To) {
			if !entities[ent] {
				return nil, fmt.Errorf("relation %q references undeclared entity %q", r.Name, ent)
			}
		}
		s.relations[r.Name], s.allowedKeys[r.Name] = *r, true
	}
	if err := s.compileProperties(); err != nil {
		return nil, err
	}
	s.SupersessionRelation = normalizeKey(s.SupersessionRelation)
	if _, ok := s.relations[s.SupersessionRelation]; s.SupersessionRelation != "" && !ok {
		return nil, fmt.Errorf("supersession_relation %q must name a declared relation", s.SupersessionRelation)
	}
	hNames := map[string]bool{}
	for i := range s.Hierarchies {
		h := &s.Hierarchies[i]
		if h.Name = strings.TrimSpace(h.Name); h.Name == "" || hNames[h.Name] {
			return nil, fmt.Errorf("empty or duplicate hierarchy name %q", h.Name)
		}
		hNames[h.Name] = true
		for j, ent := range h.OnlyInEntities {
			h.OnlyInEntities[j] = normalizeKey(ent)
		}
		switch on := h.Enabled == nil || *h.Enabled; h.Source {
		case FilesystemPath:
			if on {
				s.folders = append(s.folders, h.Name)
			}
		case IndentedList:
			if on {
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
	return s, nil
}
func (s *Schema) outlineNames(entity string) (names []string) {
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
		if slices.ContainsFunc(s.ignoreGlobs, func(g string) bool { return doublestar.MatchUnvalidated(g, cur) }) {
			return true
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
		if !r.matchesPath(p, base) {
			continue
		}
		if fm := r.Match.Frontmatter; fm != nil {
			if v, ok := props[fm.Key]; !ok || v != fm.Equals {
				continue
			}
		}
		if pfx := strings.TrimPrefix(r.Match.TagPrefix, "#"); r.Match.TagPrefix != "" && !slices.ContainsFunc(tags, func(t string) bool { return strings.HasPrefix(t, pfx) }) {
			continue
		}
		return r
	}
	return nil
}
func (s *Schema) ResolveRelation(key string) (string, bool) {
	k := normalizeKey(key)
	return k, s.relations[k].IsHierarchy
}
func (s *Schema) propertyScope(rel, fb string) string { return cmp.Or(s.relations[rel].TreeScope, fb) }
func (s *Schema) relationNames(from string, match func(RelationRule) bool) (names []string) {
	for _, r := range s.Relations {
		if allowsEntity(r.From, from) && match(r) {
			names = append(names, r.Name)
		}
	}
	return names
}
func normalizeKey(key string) string             { return strings.ToLower(strings.TrimSpace(key)) }
func safeInteger(v float64) bool                 { return math.Trunc(v) == v && math.Abs(v) < 1<<53 }
func (s *Schema) hasTypedProperty(k string) bool { _, ok := s.queryProperties[k]; return ok }
func pathInDir(p, d string) bool                 { return d == "" || p == d || strings.HasPrefix(p, d+"/") }
func sourceFileForDir(d string) string {
	return iff(d == "", schemaFilename, path.Join(d, schemaFilename))
}

func (s *Schema) compilePropertyMap(raw map[string]PropertyRule, owner string) (map[string]PropertyRule, error) {
	rules, pfx := make(map[string]PropertyRule, len(raw)), iff(owner != "", fmt.Sprintf("entity %q ", owner), "")
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		key, r := normalizeKey(name), raw[name]
		_, dup := rules[key]
		_, rel := s.relations[key]
		if key == "" || dup || rel || key == "entity" || key == "tags" || key == "tree_scope" {
			return nil, fmt.Errorf("%sempty, duplicate, reserved or conflicting property name %q", pfx, name)
		}
		if err := r.validate(); err != nil {
			return nil, fmt.Errorf("%sproperty %q: %w", pfx, key, err)
		}
		if r.DefaultNode.Kind != 0 {
			v, err := r.fromYAML(&r.DefaultNode)
			if err != nil {
				return nil, fmt.Errorf("%sproperty %q default: %w", pfx, key, err)
			}
			r.Default, r.DefaultNode = v, yaml.Node{}
		}
		s.hasTransitions = s.hasTransitions || len(r.Transitions) > 0
		rules[key], s.allowedKeys[key] = r, true
	}
	return rules, nil
}
func (s *Schema) compileProperties() error {
	rules, err := s.compilePropertyMap(s.Properties, "")
	if err != nil {
		return err
	}
	s.Properties = rules
	merged := maps.Clone(rules)
	if merged == nil {
		merged = map[string]PropertyRule{}
	}
	addScope := func(owner string, raw map[string]PropertyRule) (map[string]PropertyRule, error) {
		compiled, err := s.compilePropertyMap(raw, owner)
		if err != nil {
			return nil, err
		}
		for k, r := range compiled {
			ex, ok := merged[k]
			if !ok {
				merged[k] = r
				continue
			}
			if ex.Type != r.Type {
				return nil, fmt.Errorf("%s property %q type %q conflicts with %q", owner, k, r.Type, ex.Type)
			}
			if ex.Type == "enum" {
				ex.Values = slices.Clone(ex.Values)
				for _, v := range r.Values {
					if !slices.Contains(ex.Values, v) {
						ex.Values = append(ex.Values, v)
					}
				}
			}
			ex.Min = iff(ex.Min != nil && r.Min != nil, iff(ex.Min != nil && r.Min != nil && *r.Min < *ex.Min, r.Min, ex.Min), nil)
			ex.Max = iff(ex.Max != nil && r.Max != nil, iff(ex.Max != nil && r.Max != nil && *r.Max > *ex.Max, r.Max, ex.Max), nil)
			merged[k] = ex
		}
		return compiled, nil
	}
	for i := range s.scopedProperties {
		sp := &s.scopedProperties[i]
		if sp.Properties, err = addScope(sp.Dir+"/"+schemaFilename, sp.Properties); err != nil {
			return err
		}
	}
	for i := range s.Entities {
		if e := &s.Entities[i]; len(e.Properties) > 0 {
			owner := iff(e.ScopeDir != "", e.ScopeDir+"/"+schemaFilename+" ", "") + "entity " + e.Entity
			if e.Properties, err = addScope(owner, e.Properties); err != nil {
				return err
			}
		}
	}
	s.queryProperties = merged
	return nil
}
func (s *Schema) propertyRule(entityRule *EntityRule, notePath, key string) (PropertyRule, bool) {
	r, _, ok := s.propertyRuleWithSource(entityRule, notePath, key)
	return r, ok
}
func (s *Schema) propertyRuleWithSource(entityRule *EntityRule, notePath, key string) (PropertyRule, string, bool) {
	if entityRule != nil {
		if r, ok := entityRule.Properties[key]; ok {
			return r, entityRule.source, true
		}
	}
	for _, sp := range s.scopedProperties {
		if pathInDir(notePath, sp.Dir) {
			if r, ok := sp.Properties[key]; ok {
				return r, sourceFileForDir(sp.Dir), true
			}
		}
	}
	r, ok := s.Properties[key]
	return r, schemaFilename, ok
}
func (r PropertyRule) validate() error {
	switch r.Type {
	case "integer", "number", "string", "boolean", "date", "datetime":
		if len(r.Values) != 0 {
			return errors.New("values requires type enum")
		}
	case "enum":
		if len(r.Values) == 0 {
			return errors.New("enum requires values")
		}
		seen := map[string]bool{}
		for _, v := range r.Values {
			if strings.TrimSpace(v) == "" || seen[v] {
				return fmt.Errorf("empty or repeated enum value %q", v)
			}
			seen[v] = true
		}
	default:
		return fmt.Errorf("unsupported type %q", r.Type)
	}
	for _, b := range []*float64{r.Min, r.Max} {
		if b != nil && (r.Type != "number" && r.Type != "integer" || math.IsInf(*b, 0) || math.IsNaN(*b) || (r.Type == "integer" && !safeInteger(*b))) {
			return iff(r.Type != "number" && r.Type != "integer", errors.New("min and max require number or integer"), fmt.Errorf("invalid %s bound %v", r.Type, *b))
		}
	}
	if r.Min != nil && r.Max != nil && *r.Min > *r.Max {
		return errors.New("min exceeds max")
	}
	if len(r.Transitions) > 0 {
		if r.Type != "enum" {
			return errors.New("transitions requires type enum")
		}
		for from, targets := range r.Transitions {
			if !slices.Contains(r.Values, from) {
				return fmt.Errorf("transition source %q is not in enum values", from)
			}
			for _, to := range targets {
				if !slices.Contains(r.Values, to) {
					return fmt.Errorf("transition target %q from %q is not in enum values", to, from)
				}
			}
		}
	}
	return nil
}
func compileConstraints(constraints []ConditionalConstraint, allowedKeys map[string]bool, pfx string) error {
	for i := range constraints {
		c := &constraints[i]
		if len(c.When) == 0 {
			return fmt.Errorf("%sconstraints[%d] requires a nonempty when map", pfx, i)
		}
		if len(c.Require) == 0 && len(c.Forbid) == 0 {
			return fmt.Errorf("%sconstraints[%d] requires at least one require or forbid key", pfx, i)
		}
		normWhen := make(map[string]string, len(c.When))
		for k, v := range c.When {
			nk := normalizeKey(k)
			if nk == "" {
				return fmt.Errorf("%sconstraints[%d] has empty when key", pfx, i)
			}
			normWhen[nk] = v
			allowedKeys[nk] = true
		}
		c.When = normWhen
		for j, k := range c.Require {
			nk := normalizeKey(k)
			if nk == "" {
				return fmt.Errorf("%sconstraints[%d] has empty require key", pfx, i)
			}
			c.Require[j] = nk
			allowedKeys[nk] = true
		}
		for j, k := range c.Forbid {
			nk := normalizeKey(k)
			if nk == "" {
				return fmt.Errorf("%sconstraints[%d] has empty forbid key", pfx, i)
			}
			c.Forbid[j] = nk
			allowedKeys[nk] = true
		}
	}
	return nil
}
func (r PropertyRule) normalize(value any, checkBounds bool) (any, error) {
	text, isText := value.(string)
	switch r.Type {
	case "string":
		if isText {
			return text, nil
		}
	case "enum":
		if isText && slices.Contains(r.Values, text) {
			return text, nil
		}
		return nil, fmt.Errorf("expected one of %q", r.Values)
	case "boolean":
		if b, ok := value.(bool); ok {
			return b, nil
		}
	case "integer", "number":
		n, ok := toFloat(value)
		if !ok || math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, fmt.Errorf("expected %s", r.Type)
		}
		if r.Type == "integer" && !safeInteger(n) {
			return nil, errors.New("expected integer with absolute value below 2^53")
		}
		if checkBounds && r.Min != nil && n < *r.Min {
			return nil, fmt.Errorf("minimum is %g", *r.Min)
		}
		if checkBounds && r.Max != nil && n > *r.Max {
			return nil, fmt.Errorf("maximum is %g", *r.Max)
		}
		return iff[any](r.Type == "integer", int64(n), n), nil
	case "date":
		if _, err := time.Parse(time.DateOnly, text); err == nil {
			return text, nil
		}
		return nil, errors.New("expected date YYYY-MM-DD")
	case "datetime":
		if t, err := time.Parse(time.RFC3339Nano, text); err == nil && t.UTC().Year() >= 0 && t.UTC().Year() <= 9999 {
			return t.UTC().Format(propertyInstant), nil
		}
		return nil, errors.New("expected RFC3339 datetime with time zone")
	}
	return nil, fmt.Errorf("expected %s", r.Type)
}
func (r PropertyRule) fromYAML(node *yaml.Node) (any, error) {
	if node == nil || node.Kind != yaml.ScalarNode {
		return nil, fmt.Errorf("expected a scalar %s in frontmatter", r.Type)
	}
	if node.ShortTag() == "!!timestamp" && (r.Type == "date" || r.Type == "datetime") {
		return r.normalize(node.Value, true)
	}
	var v any
	if err := node.Decode(&v); err != nil {
		return nil, err
	}
	return r.normalize(v, true)
}
func (r PropertyRule) scaffoldValue(text string) any {
	switch r.Type {
	case "integer":
		if v, err := strconv.ParseInt(text, 10, 64); err == nil {
			return v
		}
	case "number":
		if v, err := strconv.ParseFloat(text, 64); err == nil {
			return v
		}
	case "boolean":
		if text == "true" || text == "false" {
			return text == "true"
		}
	}
	return text
}
func (r PropertyRule) expectedSpec() any {
	switch r.Type {
	case "enum":
		return slices.Clone(r.Values)
	case "integer", "number":
		if r.Min != nil || r.Max != nil {
			spec := map[string]any{"type": r.Type}
			if r.Min != nil {
				spec["min"] = *r.Min
			}
			if r.Max != nil {
				spec["max"] = *r.Max
			}
			return spec
		}
		return r.Type
	case "date":
		return "YYYY-MM-DD"
	case "datetime":
		return "RFC3339 datetime"
	default:
		return r.Type
	}
}
func (r PropertyRule) suggestionsFor(key string, actual any) []LintSuggestion {
	switch r.Type {
	case "enum":
		var out []LintSuggestion
		if s, ok := actual.(string); ok && s != "" {
			closest, dist := "", 4
			for _, v := range r.Values {
				if d := editDistance(strings.ToLower(s), strings.ToLower(v)); d < dist {
					closest, dist = v, d
				}
			}
			if closest != "" {
				out = append(out, LintSuggestion{Action: "replace", Field: key, Value: closest, Description: fmt.Sprintf("replace %q with %q", s, closest)})
			}
		}
		if len(out) == 0 && len(r.Values) > 0 {
			for _, v := range r.Values {
				out = append(out, LintSuggestion{Action: "replace", Field: key, Value: v})
			}
		}
		return out
	case "integer", "number":
		if n, ok := toFloat(actual); ok && !math.IsInf(n, 0) && !math.IsNaN(n) {
			if r.Min != nil && n < *r.Min {
				val := iff[any](r.Type == "integer", int64(*r.Min), *r.Min)
				return []LintSuggestion{{Action: "replace", Field: key, Value: val, Description: fmt.Sprintf("clamp to minimum %v", val)}}
			}
			if r.Max != nil && n > *r.Max {
				val := iff[any](r.Type == "integer", int64(*r.Max), *r.Max)
				return []LintSuggestion{{Action: "replace", Field: key, Value: val, Description: fmt.Sprintf("clamp to maximum %v", val)}}
			}
		}
		return []LintSuggestion{{Action: "replace", Field: key, Value: r.scaffoldValue(r.example())}}
	default:
		return []LintSuggestion{{Action: "replace", Field: key, Value: r.scaffoldValue(r.example())}}
	}
}
func (r PropertyRule) example() string {
	if r.Default != nil {
		return fmt.Sprint(r.Default)
	}
	switch r.Type {
	case "enum":
		return r.Values[0]
	case "number", "integer":
		if b := cmp.Or(r.Min, r.Max); b != nil {
			return strconv.FormatFloat(*b, 'f', -1, 64)
		}
		return "0"
	case "boolean":
		return "true"
	case "date":
		return "2026-01-01"
	case "datetime":
		return "2026-01-01T00:00:00Z"
	}
	return "example"
}
func formatPropertySpec(k string, r PropertyRule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s", k, r.Type)
	putIf(&b, len(r.Values) > 0, " %q", r.Values)
	if r.Min != nil {
		fmt.Fprintf(&b, " min=%g", *r.Min)
	}
	if r.Max != nil {
		fmt.Fprintf(&b, " max=%g", *r.Max)
	}
	if r.Unique {
		b.WriteString(" unique")
	}
	if len(r.Transitions) > 0 {
		parts := make([]string, 0, len(r.Transitions))
		for _, from := range slices.Sorted(maps.Keys(r.Transitions)) {
			parts = append(parts, fmt.Sprintf("%s->[%s]", from, strings.Join(r.Transitions[from], ",")))
		}
		fmt.Fprintf(&b, " transitions={%s}", strings.Join(parts, "; "))
	}
	putIf(&b, r.Default != nil, " default=%v", r.Default)
	return b.String()
}
func formatConstraintSpec(c ConditionalConstraint) string {
	var whenParts []string
	for _, k := range slices.Sorted(maps.Keys(c.When)) {
		whenParts = append(whenParts, fmt.Sprintf("%s=%s", k, c.When[k]))
	}
	var out strings.Builder
	fmt.Fprintf(&out, "when {%s}", strings.Join(whenParts, ", "))
	if len(c.Require) > 0 {
		fmt.Fprintf(&out, " require [%s]", strings.Join(c.Require, ", "))
	}
	if len(c.Forbid) > 0 {
		fmt.Fprintf(&out, " forbid [%s]", strings.Join(c.Forbid, ", "))
	}
	return out.String()
}
func (s *Schema) MergedYAML() (string, error) {
	out := struct {
		Properties           map[string]PropertyRule `yaml:"properties,omitempty"`
		ScopedProperties     []scopedPropertyMap     `yaml:"scoped_properties,omitempty"`
		Constraints          []ConditionalConstraint `yaml:"constraints,omitempty"`
		ScopedConstraints    []scopedConstraintSet   `yaml:"scoped_constraints,omitempty"`
		Entities             []EntityRule            `yaml:"entities,omitempty"`
		Relations            []RelationRule          `yaml:"relations,omitempty"`
		Keys                 []string                `yaml:"keys,omitempty"`
		SupersessionRelation string                  `yaml:"supersession_relation,omitempty"`
		Lint                 any                     `yaml:"lint,omitempty"`
	}{
		Properties: s.Properties, ScopedProperties: s.scopedProperties,
		Constraints: s.Constraints, ScopedConstraints: s.scopedConstraints,
		Entities: s.Entities, Relations: s.Relations, Keys: s.Keys,
		SupersessionRelation: s.SupersessionRelation,
		Lint:                 iff[any](s.Lint.Enforce, map[string]bool{"enforce": true}, nil),
	}
	data, err := yaml.Marshal(out)
	return string(data), err
}

type SchemaFileInfo struct {
	Path        string `json:"path"`
	ScopeDir    string `json:"scope_dir,omitempty"`
	EntityCount int    `json:"entity_count"`
	PropCount   int    `json:"prop_count"`
	KeyCount    int    `json:"key_count"`
	HasGuide    bool   `json:"has_guidelines"`
}
type SchemaNamingInfo struct {
	Filename                string `json:"filename,omitempty"`
	FilenameRegex           string `json:"filename_regex,omitempty"`
	ParentDirRegex          string `json:"parent_dir_regex,omitempty"`
	UniqueParentPrefixRegex string `json:"unique_parent_prefix_regex,omitempty"`
}
type SchemaLayoutInfo struct {
	Directories        string   `json:"directories,omitempty"`
	OptionalFiles      []string `json:"optional_files,omitempty"`
	AllowedDirectories []string `json:"allowed_directories,omitempty"`
	AllowExtraFiles    bool     `json:"allow_extra_files,omitempty"`
}
type SchemaConstraintInfo struct {
	When    map[string]string `json:"when"`
	Require []string          `json:"require,omitempty"`
	Forbid  []string          `json:"forbid,omitempty"`
	Message string            `json:"message,omitempty"`
	Source  string            `json:"source,omitempty"`
}
type SchemaObservedEdge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Relation string `json:"relation"`
	Count    int    `json:"count"`
}
type SchemaPropertyInfo struct {
	Name        string              `json:"name"`
	Type        string              `json:"type"`
	Values      []string            `json:"values,omitempty"`
	Min         *float64            `json:"min,omitempty"`
	Max         *float64            `json:"max,omitempty"`
	Unique      bool                `json:"unique,omitempty"`
	Transitions map[string][]string `json:"transitions,omitempty"`
	Default     string              `json:"default,omitempty"`
	Source      string              `json:"source,omitempty"`
}
type SchemaEntityInfo struct {
	Entity           string                 `json:"entity"`
	Description      string                 `json:"description,omitempty"`
	ScopeDir         string                 `json:"scope_dir,omitempty"`
	MatchPath        string                 `json:"match_path,omitempty"`
	SourceFile       string                 `json:"source_file"`
	Conditions       []string               `json:"conditions"`
	RequiredKeys     []string               `json:"required_keys,omitempty"`
	RequiredHeadings []string               `json:"required_headings,omitempty"`
	Properties       []SchemaPropertyInfo   `json:"properties,omitempty"`
	ProtectedBlocks  []string               `json:"protected_blocks,omitempty"`
	NoteCount        int                    `json:"note_count"`
	PathRules        []string               `json:"path_rules,omitempty"`
	Naming           *SchemaNamingInfo      `json:"naming,omitempty"`
	Layout           *SchemaLayoutInfo      `json:"layout,omitempty"`
	PathsSince       string                 `json:"paths_since,omitempty"`
	Constraints      []SchemaConstraintInfo `json:"constraints,omitempty"`
}
type SchemaRelationInfo struct {
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	From           []string `json:"from,omitempty"`
	To             []string `json:"to,omitempty"`
	IsHierarchy    bool     `json:"is_hierarchy,omitempty"`
	TreeScope      string   `json:"tree_scope,omitempty"`
	Acyclic        bool     `json:"acyclic,omitempty"`
	ExclusiveGroup string   `json:"exclusive_group,omitempty"`
	IsSupersession bool     `json:"is_supersession,omitempty"`
}
type SchemaHierarchyInfo struct {
	Name           string   `json:"name"`
	Source         string   `json:"source"`
	OnlyInEntities []string `json:"only_in_entities,omitempty"`
	Enabled        bool     `json:"enabled"`
}
type SchemaGuidelineInfo struct {
	ScopeDir   string `json:"scope_dir,omitempty"`
	SourceFile string `json:"source_file"`
	Text       string `json:"text"`
}
type SchemaOverview struct {
	HasRootSchema        bool                   `json:"has_root_schema"`
	EnforceLint          bool                   `json:"enforce_lint"`
	SupersessionRelation string                 `json:"supersession_relation,omitempty"`
	TotalNotes           int                    `json:"total_notes"`
	FallbackNoteCount    int                    `json:"fallback_note_count"`
	EntityCounts         map[string]int         `json:"entity_counts"`
	FolderCounts         map[string]int         `json:"folder_counts,omitempty"`
	FolderSubdirs        map[string][]string    `json:"folder_subdirs,omitempty"`
	FolderEdges          []SchemaObservedEdge   `json:"folder_edges,omitempty"`
	RelationCounts       map[string]int         `json:"relation_counts,omitempty"`
	ObservedEdges        []SchemaObservedEdge   `json:"observed_edges,omitempty"`
	Files                []SchemaFileInfo       `json:"files"`
	Entities             []SchemaEntityInfo     `json:"entities"`
	Properties           []SchemaPropertyInfo   `json:"properties"`
	Relations            []SchemaRelationInfo   `json:"relations"`
	Constraints          []SchemaConstraintInfo `json:"constraints,omitempty"`
	Hierarchies          []SchemaHierarchyInfo  `json:"hierarchies"`
	Views                []ViewRule             `json:"views"`
	ViewsError           string                 `json:"views_error,omitempty"`
	Guidelines           []SchemaGuidelineInfo  `json:"guidelines"`
	IgnorePaths          []string               `json:"ignore_paths"`
	RawRootYAML          string                 `json:"raw_root_yaml"`
}
type NoteSchemaExplanation struct {
	Path                string                 `json:"path"`
	Entity              string                 `json:"entity"`
	Fallback            bool                   `json:"fallback"`
	SourceFile          string                 `json:"source_file,omitempty"`
	RuleIndex           int                    `json:"rule_index,omitempty"`
	Description         string                 `json:"description,omitempty"`
	MatchedConditions   []string               `json:"matched_conditions"`
	PathRules           []string               `json:"path_rules,omitempty"`
	Naming              *SchemaNamingInfo      `json:"naming,omitempty"`
	Layout              *SchemaLayoutInfo      `json:"layout,omitempty"`
	PathsSince          string                 `json:"paths_since,omitempty"`
	RequiredKeys        []string               `json:"required_keys,omitempty"`
	RequiredHeadings    []string               `json:"required_headings,omitempty"`
	Constraints         []SchemaConstraintInfo `json:"constraints,omitempty"`
	EffectiveProperties []SchemaPropertyInfo   `json:"effective_properties"`
	Guidelines          []SchemaGuidelineInfo  `json:"guidelines"`
}

func formatRuleConditions(e EntityRule) []string {
	conds := []string{
		iff(e.Match.Path != "", fmt.Sprintf("路径匹配 %q", e.Match.Path), ""),
		iff(e.Match.FilenameRegex != "", fmt.Sprintf("文件名匹配正则 %q", e.Match.FilenameRegex), ""),
		iff(e.Match.TagPrefix != "", fmt.Sprintf("包含标签前缀 #%s", strings.TrimPrefix(e.Match.TagPrefix, "#")), ""),
	}
	if fm := e.Match.Frontmatter; fm != nil {
		conds = append(conds, fmt.Sprintf("Frontmatter 字段 %s = %q", fm.Key, fm.Equals))
	}
	return slices.DeleteFunc(conds, func(s string) bool { return s == "" })
}
func toSchemaPropInfo(name string, r PropertyRule, src string) SchemaPropertyInfo {
	var trans map[string][]string
	if len(r.Transitions) > 0 {
		trans = make(map[string][]string, len(r.Transitions))
		for k, v := range r.Transitions {
			trans[k] = slices.Clone(v)
		}
	}
	return SchemaPropertyInfo{
		Name:        name,
		Type:        r.Type,
		Values:      slices.Clone(r.Values),
		Min:         r.Min,
		Max:         r.Max,
		Unique:      r.Unique,
		Transitions: trans,
		Default:     iff(r.Default != nil, fmt.Sprint(r.Default), ""),
		Source:      src,
	}
}
func toSchemaNamingInfo(n *EntityNaming) *SchemaNamingInfo {
	if n == nil || *n == (EntityNaming{}) {
		return nil
	}
	return &SchemaNamingInfo{
		Filename:                n.Filename,
		FilenameRegex:           n.FilenameRegex,
		ParentDirRegex:          n.ParentDirRegex,
		UniqueParentPrefixRegex: n.UniqueParentPrefixRegex,
	}
}
func toSchemaLayoutInfo(l *EntityLayout) *SchemaLayoutInfo {
	if l == nil {
		return nil
	}
	return &SchemaLayoutInfo{
		Directories:        l.Directories,
		OptionalFiles:      slices.Clone(l.OptionalFiles),
		AllowedDirectories: slices.Clone(l.AllowedDirectories),
		AllowExtraFiles:    l.AllowExtraFiles,
	}
}
func toSchemaConstraints(list []ConditionalConstraint, src string) []SchemaConstraintInfo {
	if len(list) == 0 {
		return nil
	}
	out := make([]SchemaConstraintInfo, 0, len(list))
	for _, c := range list {
		out = append(out, SchemaConstraintInfo{
			When:    maps.Clone(c.When),
			Require: slices.Clone(c.Require),
			Forbid:  slices.Clone(c.Forbid),
			Message: c.Message,
			Source:  src,
		})
	}
	return out
}
func (s *Store) InspectSchema(ctx context.Context, root string) (SchemaOverview, error) {
	out := SchemaOverview{EntityCounts: map[string]int{}, FolderCounts: map[string]int{}, RelationCounts: map[string]int{}, Files: []SchemaFileInfo{}, Entities: []SchemaEntityInfo{},
		Properties: []SchemaPropertyInfo{}, Relations: []SchemaRelationInfo{}, Hierarchies: []SchemaHierarchyInfo{},
		Guidelines: []SchemaGuidelineInfo{}, IgnorePaths: []string{}}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return out, err
	}
	defer dir.Close()
	rawRoot, locals, err := readSchemas(dir)
	if err != nil {
		return out, err
	}
	rules, err := compileSchemas(rawRoot, locals)
	if err != nil {
		return out, err
	}
	out.HasRootSchema, out.EnforceLint, out.SupersessionRelation, out.RawRootYAML = len(rawRoot) > 0, rules.Lint.Enforce, rules.SupersessionRelation, string(rawRoot)
	if len(rules.Ignore.Paths) > 0 {
		out.IgnorePaths = slices.Clone(rules.Ignore.Paths)
	}
	byEntity := map[string][]*EntityRule{}
	for i := range rules.Entities {
		byEntity[rules.Entities[i].Entity] = append(byEntity[rules.Entities[i].Entity], &rules.Entities[i])
	}
	g, err := s.ensureFresh(ctx)
	if err != nil {
		return out, err
	}
	hits := map[*EntityRule]int{}
	docEntity := make(map[string]string, len(g.docs))
	docFolder := make(map[string]string, len(g.docs))
	folderSubdirSets := map[string]map[string]struct{}{}
	for i := range g.docs {
		d := &g.docs[i]
		ent := cmp.Or(d.Entity, "note")
		docEntity[d.Path] = ent
		out.EntityCounts[ent]++
		topDir := "."
		if slash := strings.IndexByte(d.Path, '/'); slash > 0 {
			topDir = d.Path[:slash]
			rest := d.Path[slash+1:]
			if next := strings.IndexByte(rest, '/'); next > 0 {
				if folderSubdirSets[topDir] == nil {
					folderSubdirSets[topDir] = map[string]struct{}{}
				}
				folderSubdirSets[topDir][rest[:next]+"/"] = struct{}{}
			}
		}
		docFolder[d.Path] = topDir
		out.FolderCounts[topDir]++
		out.TotalNotes++
		if grp := byEntity[ent]; len(grp) == 0 && ent == "note" {
			out.FallbackNoteCount++
		} else if len(grp) == 1 && ent != "note" {
			hits[grp[0]]++
		} else if len(grp) > 0 {
			if note, _ := rules.metadataWithTags(d.Path, d.content, d.tags); note.entityRule == nil {
				out.FallbackNoteCount++
			} else {
				hits[note.entityRule]++
			}
		}
	}
	if len(folderSubdirSets) > 0 {
		out.FolderSubdirs = make(map[string][]string, len(folderSubdirSets))
		for dirName, subs := range folderSubdirSets {
			list := slices.Sorted(maps.Keys(subs))
			if len(list) > 8 {
				list = list[:8]
			}
			out.FolderSubdirs[dirName] = list
		}
	}
	type edgeTriple struct{ from, to, rel string }
	observedCounts := map[edgeTriple]int{}
	folderEdgeCounts := map[edgeTriple]int{}
	for src, edges := range g.out {
		fromEnt, okFrom := docEntity[src]
		if !okFrom {
			continue
		}
		fromFolder := docFolder[src]
		for _, edge := range edges {
			toEnt, okTo := docEntity[edge.target]
			if !okTo || edge.target == src {
				continue
			}
			rel := edge.kind.Value().relation
			if rel == "" {
				continue
			}
			out.RelationCounts[rel]++
			observedCounts[edgeTriple{fromEnt, toEnt, rel}]++
			folderEdgeCounts[edgeTriple{fromFolder, docFolder[edge.target], rel}]++
		}
	}
	sortObserved := func(counts map[edgeTriple]int) []SchemaObservedEdge {
		if len(counts) == 0 {
			return nil
		}
		list := make([]SchemaObservedEdge, 0, len(counts))
		for k, count := range counts {
			list = append(list, SchemaObservedEdge{From: k.from, To: k.to, Relation: k.rel, Count: count})
		}
		slices.SortFunc(list, func(a, b SchemaObservedEdge) int {
			if a.Count != b.Count {
				return cmp.Compare(b.Count, a.Count)
			}
			return cmp.Or(cmp.Compare(a.Relation, b.Relation), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
		})
		return list
	}
	out.ObservedEdges = sortObserved(observedCounts)
	out.FolderEdges = sortObserved(folderEdgeCounts)
	addFile := func(fp, scope string, raw []byte) {
		var sub Schema
		_ = yaml.Unmarshal(raw, &sub)
		out.Files = append(out.Files, SchemaFileInfo{fp, scope, len(sub.Entities), len(sub.Properties), len(sub.Keys), strings.TrimSpace(sub.Guidelines) != ""})
	}
	if len(rawRoot) > 0 {
		addFile(schemaFilename, "", rawRoot)
	}
	for _, l := range locals {
		addFile(path.Join(l.dir, schemaFilename), iff(l.dir == ".wuwei", "", l.dir), l.raw)
	}
	for i, e := range rules.Entities {
		src, props := e.source, make([]SchemaPropertyInfo, 0, len(e.Properties))
		for _, k := range slices.Sorted(maps.Keys(e.Properties)) {
			props = append(props, toSchemaPropInfo(k, e.Properties[k], src+" · "+e.Entity))
		}
		out.Entities = append(out.Entities, SchemaEntityInfo{
			Entity:           e.Entity,
			Description:      e.Description,
			ScopeDir:         e.ScopeDir,
			MatchPath:        e.Match.Path,
			SourceFile:       src,
			Conditions:       formatRuleConditions(e),
			RequiredKeys:     slices.Clone(e.RequiredKeys),
			RequiredHeadings: slices.Clone(e.RequiredHeadings),
			Properties:       props,
			ProtectedBlocks:  slices.Sorted(maps.Keys(e.ProtectedBlocks)),
			NoteCount:        hits[&rules.Entities[i]],
			PathRules:        e.pathSpecs(),
			Naming:           toSchemaNamingInfo(e.Naming),
			Layout:           toSchemaLayoutInfo(e.Layout),
			PathsSince:       e.PathsSince,
			Constraints:      toSchemaConstraints(e.Constraints, src+" · "+e.Entity),
		})
	}
	out.Constraints = append(out.Constraints, toSchemaConstraints(rules.Constraints, schemaFilename)...)
	for _, sc := range rules.scopedConstraints {
		out.Constraints = append(out.Constraints, toSchemaConstraints(sc.Constraints, sourceFileForDir(sc.Dir))...)
	}
	for _, k := range slices.Sorted(maps.Keys(rules.Properties)) {
		out.Properties = append(out.Properties, toSchemaPropInfo(k, rules.Properties[k], schemaFilename))
	}
	for _, sp := range rules.scopedProperties {
		for _, k := range slices.Sorted(maps.Keys(sp.Properties)) {
			out.Properties = append(out.Properties, toSchemaPropInfo(k, sp.Properties[k], sourceFileForDir(sp.Dir)))
		}
	}
	for _, r := range rules.Relations {
		out.Relations = append(out.Relations, SchemaRelationInfo{r.Name, r.Description, slices.Clone([]string(r.From)), slices.Clone([]string(r.To)),
			r.IsHierarchy, r.TreeScope, r.Acyclic, r.ExclusiveGroup, r.Name == rules.SupersessionRelation})
	}
	for _, h := range rules.Hierarchies {
		out.Hierarchies = append(out.Hierarchies, SchemaHierarchyInfo{h.Name, string(h.Source), slices.Clone(h.OnlyInEntities), h.Enabled == nil || *h.Enabled})
	}
	out.Views, out.ViewsError = rules.workspaceViews(dir)
	if gt := strings.TrimSpace(rules.Guidelines); gt != "" {
		out.Guidelines = append(out.Guidelines, SchemaGuidelineInfo{"", schemaFilename, gt})
	}
	for _, lg := range rules.localGuidelines {
		out.Guidelines = append(out.Guidelines, SchemaGuidelineInfo{lg.dir, sourceFileForDir(lg.dir), lg.text})
	}
	return out, nil
}
func (s *Store) ExplainNote(_ context.Context, root, notePath string) (NoteSchemaExplanation, error) {
	out := NoteSchemaExplanation{Path: notePath, Entity: "note", MatchedConditions: []string{}, EffectiveProperties: []SchemaPropertyInfo{}, Guidelines: []SchemaGuidelineInfo{}}
	if !validEntry(notePath) || !markdownPath(notePath) {
		return out, ErrInvalidEdit
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return out, err
	}
	defer dir.Close()
	if rules.IsIgnored(notePath) {
		return out, ErrInvalidEdit
	}
	raw, err := dir.ReadFile(notePath)
	if err != nil {
		return out, err
	}
	p := rules.parseNote(notePath, raw, false)
	out.Entity = p.note.Entity
	if p.entityRule == nil {
		out.Fallback, out.Description = true, "未命中任何自定义实体规则，默认归为通用笔记（note）。"
	} else {
		r := *p.entityRule
		out.SourceFile, out.Description, out.MatchedConditions = r.source, r.Description, formatRuleConditions(r)
		out.RequiredKeys, out.RequiredHeadings = slices.Clone(r.RequiredKeys), slices.Clone(r.RequiredHeadings)
		out.PathRules = r.pathSpecs()
		out.Naming, out.Layout, out.PathsSince = toSchemaNamingInfo(r.Naming), toSchemaLayoutInfo(r.Layout), r.PathsSince
		out.Constraints = toSchemaConstraints(r.Constraints, r.source+" · "+r.Entity)
		for i := range rules.Entities {
			if &rules.Entities[i] == p.entityRule {
				out.RuleIndex = i + 1
			}
		}
	}
	seen := map[string]bool{}
	addProps := func(m map[string]PropertyRule, src string) {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if !seen[k] {
				seen[k], out.EffectiveProperties = true, append(out.EffectiveProperties, toSchemaPropInfo(k, m[k], src))
			}
		}
	}
	if p.entityRule != nil {
		addProps(p.entityRule.Properties, p.entityRule.source+" · 实体 "+p.entityRule.Entity)
	}
	for _, sp := range rules.scopedProperties {
		if pathInDir(notePath, sp.Dir) {
			addProps(sp.Properties, sourceFileForDir(sp.Dir))
		}
	}
	addProps(rules.Properties, schemaFilename)
	for _, lg := range rules.localGuidelines {
		if pathInDir(notePath, lg.dir) {
			out.Guidelines = append(out.Guidelines, SchemaGuidelineInfo{lg.dir, sourceFileForDir(lg.dir), lg.text})
		}
	}
	if g := strings.TrimSpace(rules.Guidelines); g != "" {
		out.Guidelines = append(out.Guidelines, SchemaGuidelineInfo{"", schemaFilename, g})
	}
	return out, nil
}
func SchemaPrompt(root, targetEntity string, selectedRelations []string) (string, error) {
	dir, s, err := openVault(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if targetEntity = normalizeKey(targetEntity); targetEntity != "" && !slices.Contains(s.entityNames, targetEntity) {
		return "", fmt.Errorf("unknown entity %q", targetEntity)
	}
	selected := make(map[string]bool, len(selectedRelations))
	for _, name := range selectedRelations {
		if name = normalizeKey(name); s.relations[name].Name == "" {
			return "", fmt.Errorf("unknown relation %q", name)
		}
		selected[name] = true
	}
	var out strings.Builder
	g := strings.TrimSpace(s.Guidelines)
	putIf(&out, g != "", "## Guidelines\n%s\n\n", g)
	if len(s.localGuidelines) > 0 {
		out.WriteString("## Scoped Guidelines\n")
		for _, lg := range s.localGuidelines {
			fmt.Fprintf(&out, "### %s/\n%s\n\n", lg.dir, lg.text)
		}
	}
	out.WriteString("## Entities\n")
	putIf(&out, targetEntity == "" || targetEntity == "note", "- note | Fallback for Markdown notes that match no entity rule.\n")
	for _, e := range s.Entities {
		if targetEntity != "" && e.Entity != targetEntity {
			continue
		}
		fmt.Fprintf(&out, "- %s", e.Entity)
		putIf(&out, e.ScopeDir != "", " (in %s/)", e.ScopeDir)
		putIf(&out, e.source == ".wuwei/schema.yaml", " (from .wuwei/schema.yaml)")
		putIf(&out, e.Description != "", " | %s", e.Description)
		putIf(&out, len(e.RequiredKeys) > 0, " | required: [%s]", strings.Join(e.RequiredKeys, ", "))
		putIf(&out, len(e.RequiredHeadings) > 0, " | required headings: [%s]", strings.Join(e.RequiredHeadings, ", "))
		for _, spec := range e.pathSpecs() {
			fmt.Fprintf(&out, " | %s", spec)
		}
		putIf(&out, e.Match.Path != "", " | path matches %q", e.Match.Path)
		putIf(&out, e.Match.FilenameRegex != "", " | filename matches %q", e.Match.FilenameRegex)
		putIf(&out, e.Match.TagPrefix != "", " | tag starts with %q", e.Match.TagPrefix)
		if fm := e.Match.Frontmatter; fm != nil {
			fmt.Fprintf(&out, " | frontmatter %s equals %q", fm.Key, fm.Equals)
		}
		if len(e.Properties) > 0 {
			specs := make([]string, 0, len(e.Properties))
			for _, k := range slices.Sorted(maps.Keys(e.Properties)) {
				specs = append(specs, formatPropertySpec(k, e.Properties[k]))
			}
			fmt.Fprintf(&out, " | properties: [%s]", strings.Join(specs, "; "))
		}
		putIf(&out, len(e.ProtectedBlocks) > 0, " | protected blocks: [%s] (generate with wuwei new --entity %s)", strings.Join(slices.Sorted(maps.Keys(e.ProtectedBlocks)), ", "), e.Entity)
		if len(e.Constraints) > 0 {
			out.WriteString(" | constraints: [")
			for idx, c := range e.Constraints {
				if idx > 0 {
					out.WriteString("; ")
				}
				out.WriteString(formatConstraintSpec(c))
			}
			out.WriteByte(']')
		}
		out.WriteByte('\n')
	}
	out.WriteString("The first entity rule whose conditions all match determines the entity. Fill required keys in YAML frontmatter.\n")
	keys := slices.DeleteFunc(slices.Sorted(maps.Keys(s.allowedKeys)), func(k string) bool { _, ok := s.relations[k]; return ok })
	fmt.Fprintf(&out, "\n## Properties\n%s\n", strings.Join(keys, ", "))
	if len(s.Properties) > 0 {
		out.WriteString("Typed frontmatter keys support query where filters (scalar equality, eq, ne, and gt/gte/lt/lte for numbers and dates). Defaults apply only to scaffolded notes.\n")
		for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
			fmt.Fprintf(&out, "- %s\n", formatPropertySpec(k, s.Properties[k]))
		}
	}
	writeConstraints := func(title string, constraints []ConditionalConstraint) {
		if len(constraints) == 0 {
			return
		}
		fmt.Fprintf(&out, "\n## %s\n", title)
		for _, c := range constraints {
			fmt.Fprintf(&out, "- %s", formatConstraintSpec(c))
			putIf(&out, c.Message != "", " (%s)", c.Message)
			out.WriteByte('\n')
		}
	}
	writeConstraints("Constraints", s.Constraints)
	for _, scope := range s.scopedConstraints {
		writeConstraints("Constraints under "+scope.Dir+"/", scope.Constraints)
	}
	out.WriteString("\n## Relations\n" + iff(len(s.Relations) == 0, "No relations declared. Ordinary wikilinks use links_to.\n",
		"Use the relation name as a frontmatter key with a quoted wikilink value such as \"[[/path/to/Target.md]]\" or a list of quoted wikilinks. Inline properties use key:: [[/path/to/Target.md]].\nThe arrow runs from the declaring note to the linked note. * allows any entity. Hierarchy edges must not form cycles within a tree scope. Explicit acyclic relations must not form cycles across the vault. An exclusive group allows at most one outgoing property link per note.\n"))
	for _, r := range s.Relations {
		if len(selected) == 0 || selected[r.Name] {
			out.WriteString("- ")
			s.writeRelationLine(&out, r)
		}
	}
	if len(s.folders)+len(s.outlines) > 0 {
		out.WriteString("\n## Hierarchies\n")
		for _, h := range s.folders {
			fmt.Fprintf(&out, "- %s uses filesystem paths for folder scopes.\n", h)
		}
		for _, h := range s.outlines {
			fmt.Fprintf(&out, "- %s derives child-to-parent links from nested Markdown lists%s.\n", h.Name, iff(len(h.OnlyInEntities) > 0, " in ["+strings.Join(h.OnlyInEntities, ", ")+"]", ""))
		}
	}
	if targetEntity == "" && len(selected) == 0 {
		views, issue := s.workspaceViews(dir)
		putIf(&out, issue != "", "\nShared views unavailable: %s\n", issue)
		if len(views) > 0 {
			out.WriteString("\n## Saved Views\nUse query_vault with the exact view name. Filters below are already applied. Omit mode, q, where and entity filters. Read matches from items. The sidebar time window does not apply.\n")
			putIf(&out, len(s.folders) > 0, "For a known project directory use {\"view\":\"<name>\",\"scope\":{\"folder\":\"<project directory>/\"}}.\n")
			putIf(&out, slices.Contains(s.entityNames, "project"), "To find a project by name use {\"mode\":\"keyword\",\"q\":\"<project name>\",\"include_entities\":[\"project\"]}. Then use {\"view\":\"<name>\",\"scope\":{\"anchors\":[\"<returned project note path>\"]}} to search its descendants.\n")
		}
		for _, v := range views {
			fmt.Fprintf(&out, "- %s", v.Name)
			putIf(&out, v.Description != "", " | %s", v.Description)
			putIf(&out, v.Entity != "", " | entity=%s", v.Entity)
			if len(v.Where) > 0 {
				filters, _ := json.Marshal(v.Where)
				fmt.Fprintf(&out, " | where=%s", filters)
			}
			putIf(&out, v.TreeScope != "" && v.Ancestors && v.Query == "", " | parent_groups by direct parent in %s, counted before limit", v.TreeScope)
			putIf(&out, v.Anchor != "" && v.Folder == "" && len(s.folders) > 0, " | anchor=%s (narrow by scope.folder)", v.Anchor)
			out.WriteByte('\n')
		}
	}
	s.writeSchemaExamples(&out, targetEntity, selected)
	if targetEntity == "" && len(selected) == 0 {
		writeVaultStructure(&out, dir, s, true)
	}
	out.WriteString("\nRun `wuwei lint` after editing. Use `include_entities` to filter query results and `scope.max_depth` to bound traversal.\n")
	return out.String(), nil
}
func SchemaSummary(root string) (string, error) {
	dir, s, err := openVault(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	var out strings.Builder
	g := strings.Join(strings.Fields(s.Guidelines), " ")
	putIf(&out, g != "", "Vault guidelines: %s\n", truncateRunes(g, 500))
	fmt.Fprintf(&out, "Entities: %s\n", strings.Join(s.entityNames, ", "))
	for _, r := range s.Relations {
		s.writeRelationLine(&out, r)
	}
	writeVaultStructure(&out, dir, s, false)
	return truncateRunes(strings.TrimSpace(out.String()), 1800), nil
}
func topCounts(counts map[string]int, limit int) []string {
	keys := slices.Collect(maps.Keys(counts))
	slices.SortFunc(keys, func(a, b string) int { return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b)) })
	return keys[:min(len(keys), limit)]
}
func writeVaultStructure(out *strings.Builder, dir *os.Root, s *Schema, detailed bool) {
	type fp struct {
		count   int
		samples []string
		keys    map[string]int
	}
	notes, _ := readVaultNotes(context.Background(), dir, s)
	folders, rels, tags := map[string]*fp{}, map[string]int{}, map[string]int{}
	for _, name := range slices.Sorted(maps.Keys(notes)) {
		n := notes[name]
		folder := iff(path.Dir(name) != ".", path.Dir(name)+"/", "(root)")
		f := folders[folder]
		if f == nil {
			f = &fp{keys: map[string]int{}}
			folders[folder] = f
		}
		f.count++
		if len(f.samples) < 3 {
			f.samples = append(f.samples, cmp.Or(n.note.Title, stem(path.Base(name))))
		}
		seenK, seenR := map[string]bool{}, map[string]bool{}
		for _, fld := range n.fields {
			if fld.value != nil && !seenK[fld.key] {
				f.keys[fld.key], seenK[fld.key] = f.keys[fld.key]+1, true
			}
		}
		for _, l := range n.note.Links {
			if l.Relation != "" && l.Relation != relationLinksTo && !seenR[l.Relation] {
				rels[l.Relation], seenR[l.Relation] = rels[l.Relation]+1, true
			}
		}
		for _, t := range n.note.Tags {
			tags[t]++
		}
	}
	if len(folders)+len(rels)+len(tags) == 0 {
		return
	}
	names := slices.SortedFunc(maps.Keys(folders), func(a, b string) int {
		return cmp.Or(cmp.Compare(folders[b].count, folders[a].count), cmp.Compare(a, b))
	})
	fmtCounts := func(ks []string, m map[string]int) string {
		ps := make([]string, len(ks))
		for i, k := range ks {
			ps[i] = fmt.Sprintf("%s (%d)", k, m[k])
		}
		return strings.Join(ps, ", ")
	}
	if !detailed {
		if len(names) > 0 {
			ps := make([]string, min(len(names), 12))
			for i, nm := range names[:len(ps)] {
				ps[i] = fmt.Sprintf("%s (%d)", nm, folders[nm].count)
			}
			fmt.Fprintf(out, "Folders: %s\n", strings.Join(ps, ", "))
		}
		rs := topCounts(rels, 10)
		putIf(out, len(rs) > 0, "Observed relations: %s\n", strings.Join(rs, ", "))
		return
	}
	out.WriteString("\n## Vault Structure\n")
	if len(names) > 0 {
		out.WriteString("Semantic folders observed on disk (place new notes in the folder matching their topic/role):\n")
		for _, nm := range names[:min(len(names), 20)] {
			f, ks := folders[nm], topCounts(folders[nm].keys, 5)
			fmt.Fprintf(out, "- %s (%d notes", nm, f.count)
			putIf(out, len(f.samples) > 0, "; e.g. %s", strings.Join(f.samples, ", "))
			putIf(out, len(ks) > 0, "; keys: %s", strings.Join(ks, ", "))
			out.WriteString(")\n")
		}
	}
	rs, ts := topCounts(rels, 15), topCounts(tags, 15)
	putIf(out, len(rs) > 0, "Observed relations: %s\n", fmtCounts(rs, rels))
	putIf(out, len(ts) > 0, "Observed tags: %s\n", strings.Join(ts, ", "))
}
func (s *Schema) writeRelationLine(out *strings.Builder, r RelationRule) {
	flags := slices.DeleteFunc([]string{
		iff(r.IsHierarchy, "hierarchy", ""), iff(r.Acyclic, "acyclic", ""),
		iff(r.TreeScope != "", "tree_scope:"+r.TreeScope, ""), iff(r.ExclusiveGroup != "", "exclusive:"+r.ExclusiveGroup, ""),
		iff(r.Name == s.SupersessionRelation, "supersession", ""),
	}, func(x string) bool { return x == "" })
	fmt.Fprintf(out, "%s (%s -> %s)", r.Name, cmp.Or(strings.Join(r.From, "|"), "*"), cmp.Or(strings.Join(r.To, "|"), "*"))
	putIf(out, len(flags) > 0, " [%s]", strings.Join(flags, ", "))
	desc := strings.Join(strings.Fields(r.Description), " ")
	putIf(out, desc != "", " | %s", desc)
	out.WriteByte('\n')
}
func truncateRunes(text string, limit int) string {
	r := []rune(text)
	return iff(len(r) > limit, string(r[:min(len(r), limit-1)])+"…", text)
}
func (s *Schema) writeSchemaExamples(out *strings.Builder, targetEntity string, selected map[string]bool) {
	type exNote struct {
		path, entity string
		rule         *EntityRule
	}
	var notes []exNote
	addPaths := func(ent string, r *EntityRule) {
		seen := map[string]bool{}
		for _, f := range []string{"Example-" + ent + ".md", "Second-" + ent + ".md", "README.md"} {
			cands := []string{f, "examples/" + f}
			if r != nil && r.Match.Path != "" {
				cands = append(cands, strings.NewReplacer("**/", "", "**", f, "*", strings.TrimSuffix(f, ".md"), "?", "a").Replace(r.Match.Path), path.Join(path.Dir(r.Match.Path), f))
			}
			for _, c := range cands {
				if !seen[c] && validateNotePath(c) == nil && !s.IsIgnored(c) && (r == nil || r.matchesPath(c, path.Base(c))) {
					seen[c], notes = true, append(notes, exNote{c, ent, r})
					if len(seen) == 2 {
						return
					}
				}
			}
		}
	}
	for i := range s.Entities {
		addPaths(s.Entities[i].Entity, &s.Entities[i])
	}
	addPaths("note", nil)
	render := func(ex exNote, links map[string]string, target exNote) parsed {
		props := map[string]string{"title": "Example " + ex.entity}
		var blocks map[string]string
		var heads []string
		if r := ex.rule; r != nil {
			for _, k := range r.RequiredKeys {
				rule, _ := s.propertyRule(r, ex.path, k)
				props[k] = rule.example()
				if rel, ok := s.relations[k]; ok && target.path != "" && rel.allows(ex.entity, target.entity) {
					props[k] = "[[/" + target.path + "]]"
				}
			}
			r.fillMatch(props)
			blocks, heads = r.ProtectedBlocks, r.RequiredHeadings
		}
		for rel, dst := range links {
			props[rel] = "[[/" + dst + "]]"
		}
		c, err := s.renderScaffold("Example "+ex.entity, ex.path, ex.rule, props, blocks)
		if err != nil {
			return parsed{}
		}
		for _, h := range heads {
			c += "\n## " + h + "\n"
		}
		return s.parseNote(ex.path, []byte(c), false)
	}
	valid := func(ds ...parsed) bool {
		m := make(map[string]parsed, len(ds))
		for _, d := range ds {
			m[d.note.Path] = d
		}
		iss, err := s.lintNotes(context.Background(), m)
		return err == nil && len(iss) == 0
	}
	emit := func(idx int, rel string, ds ...parsed) {
		putIf(out, idx == 0, "\n## Valid examples\nEach example describes its own sample notes. In the live vault, use an existing target path or create the target first. Use the entity match rules and fill required properties with real values.\n")
		putIf(out, rel != "", "\n### %s\n", rel)
		for _, d := range ds {
			c, fence := strings.TrimSpace(d.note.Content), "```"
			for strings.Contains(c, fence) {
				fence += "`"
			}
			fmt.Fprintf(out, "\n%s (%s)\n%smarkdown\n%s\n%s\n", d.note.Path, d.note.Entity, fence, c, fence)
		}
	}
	count, dem := 0, map[string]bool{}
	for _, rel := range s.Relations {
		if dem[rel.Name] || (len(selected) != 0 && !selected[rel.Name]) {
			continue
		}
		var found []parsed
		for _, from := range notes {
			if (targetEntity != "" && targetEntity != from.entity) || !allowsEntity(rel.From, from.entity) || len(found) > 0 {
				continue
			}
			for _, to := range notes {
				if from.path == to.path || !allowsEntity(rel.To, to.entity) {
					continue
				}
				tDraft := render(to, nil, from)
				if tDraft.note.Entity != to.entity {
					continue
				}
				links, drafts := map[string]string{rel.Name: to.path}, []parsed{tDraft}
				if from.rule != nil {
					for _, k := range from.rule.RequiredKeys {
						if r, ok := s.relations[k]; ok && !r.allows(from.entity, to.entity) {
							for _, o := range notes {
								if o.path != from.path && o.path != to.path && r.allows(from.entity, o.entity) {
									if ex := render(o, nil, exNote{}); ex.note.Entity == o.entity && valid(ex) {
										links[k], drafts = o.path, append(drafts, ex)
										break
									}
								}
							}
						}
					}
				}
				if src := render(from, links, to); src.note.Entity == from.entity && slices.ContainsFunc(src.note.Links, func(l Link) bool { return l.Kind == "property" && l.Relation == rel.Name && l.Raw == "/"+to.path }) {
					if all := append(drafts, src); valid(all...) {
						found = all
						break
					}
				}
			}
		}
		if len(found) > 0 {
			emit(count, rel.Name, found...)
			for _, l := range found[len(found)-1].note.Links {
				if l.Kind == "property" {
					dem[l.Relation] = true
				}
			}
			if count++; count == 2 {
				return
			}
		}
	}
	if count != 0 {
		return
	}
	for _, n := range notes {
		if targetEntity == "" || n.entity == targetEntity {
			if d := render(n, nil, exNote{}); d.note.Entity == n.entity && valid(d) {
				emit(0, "", d)
				return
			}
		}
	}
	out.WriteString("\nA frontmatter example could not be generated for the selected match rules and required fields. Use the entity rules above to choose a path and values, then preview the draft with lint_vault.\n")
}

type ScaffoldRequest struct {
	Path       string            `json:"path" jsonschema:"New vault-relative Markdown path"`
	Entity     string            `json:"entity,omitempty" jsonschema:"Entity from schema.yaml (default note)"`
	Title      string            `json:"title,omitempty" jsonschema:"Note heading (defaults to the filename stem)"`
	Parent     string            `json:"parent,omitempty" jsonschema:"Existing parent wikilink or target when the entity has one outgoing hierarchy relation"`
	Properties map[string]string `json:"properties,omitempty" jsonschema:"Front matter keys and their string values"`
}

func (s *Store) Scaffold(ctx context.Context, root string, req ScaffoldRequest) (EditResult, error) {
	return s.scaffoldWithBody(ctx, root, req, "")
}
func (s *Store) scaffoldWithBody(ctx context.Context, root string, req ScaffoldRequest, body string) (EditResult, error) {
	if err := validateNotePath(req.Path); err != nil {
		return EditResult{}, err
	}
	req.Entity = cmp.Or(normalizeKey(req.Entity), "note")
	dir, rules, err := openVault(root)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Close()
	content, err := rules.scaffoldContent(req)
	if err != nil {
		return EditResult{}, err
	}
	content = appendBody(content, body)
	if !rules.Lint.Enforce {
		if err := cmp.Or(requireUnused(dir, req.Path), s.checkDrafts(ctx, dir, rules, map[string]string{req.Path: content})); err != nil {
			return EditResult{}, err
		}
	}
	return s.CreateNote(ctx, root, CreateRequest{Path: req.Path, Content: &content})
}
func (rules *Schema) scaffoldContent(req ScaffoldRequest) (string, error) {
	if !slices.Contains(rules.entityNames, req.Entity) {
		return "", fmt.Errorf("unknown entity %q. Use one of %s", req.Entity, strings.Join(rules.entityNames, ", "))
	}
	props := make(map[string]string, len(req.Properties))
	for k, v := range req.Properties {
		k = iff(rules.hasTypedProperty(normalizeKey(k)), normalizeKey(k), k)
		if _, dup := props[k]; dup {
			return "", fmt.Errorf("duplicate property %q", k)
		}
		props[k] = v
	}
	if req.Parent != "" {
		p := strings.TrimSpace(req.Parent)
		keys := rules.relationNames(req.Entity, func(r RelationRule) bool { return r.IsHierarchy })
		if len(keys) != 1 {
			return "", fmt.Errorf("entity %q needs exactly one outgoing hierarchy relation to use parent. Set the relation property explicitly", req.Entity)
		}
		if _, set := props[keys[0]]; set {
			return "", fmt.Errorf("parent and front matter property %q cannot be supplied together", keys[0])
		}
		props[keys[0]] = iff(strings.HasPrefix(p, "[["), p, "[["+p+"]]")
	}
	base := path.Base(req.Path)
	title := cmp.Or(strings.Join(strings.Fields(req.Title), " "), stem(base))
	for _, rule := range rules.Entities {
		if rule.Entity != req.Entity || !rule.matchesPath(req.Path, base) {
			continue
		}
		cp := maps.Clone(props)
		if fm := rule.Match.Frontmatter; fm != nil {
			if v, ok := cp[fm.Key]; ok && v != fm.Equals {
				continue
			}
		}
		rule.fillMatch(cp)
		proposed, err := rules.renderScaffold(title, req.Path, &rule, cp, nil)
		if err != nil {
			return "", err
		}
		if p, _ := rules.metadata(req.Path, proposed); p.entityRule != nil && p.note.Entity == req.Entity {
			for _, h := range p.entityRule.RequiredHeadings {
				proposed += "\n## " + h + "\n"
			}
			return addBlocks(proposed, p.entityRule.ProtectedBlocks), nil
		}
	}
	if req.Entity != "note" {
		return "", fmt.Errorf("path or properties do not match entity %q in schema.yaml", req.Entity)
	}
	content, err := rules.renderScaffold(title, req.Path, nil, props, nil)
	if err != nil {
		return "", err
	}
	if p, _ := rules.metadata(req.Path, content); p.note.Entity != req.Entity {
		return "", fmt.Errorf("schema classifies %q as %q. Choose a matching path or properties for %q", req.Path, p.note.Entity, req.Entity)
	}
	return content, nil
}
func (r *EntityRule) fillMatch(props map[string]string) {
	if fm := r.Match.Frontmatter; fm != nil {
		props[fm.Key] = fm.Equals
	}
	if pfx := strings.TrimPrefix(r.Match.TagPrefix, "#"); pfx != "" && props["tags"] == "" {
		props["tags"] = pfx
	}
}
func (rules *Schema) renderFrontmatter(notePath string, entityRule *EntityRule, props map[string]string, withDefaults bool) (string, error) {
	fields := make(map[string]any, len(props))
	if withDefaults {
		apply := func(m map[string]PropertyRule) {
			for k, r := range m {
				if r.Default != nil {
					fields[k] = r.Default
				}
			}
		}
		apply(rules.Properties)
		for i := len(rules.scopedProperties) - 1; i >= 0; i-- {
			if sp := rules.scopedProperties[i]; pathInDir(notePath, sp.Dir) {
				apply(sp.Properties)
			}
		}
		if entityRule != nil {
			apply(entityRule.Properties)
		}
	}
	for k, v := range props {
		if !withDefaults {
			if v = strings.TrimSpace(v); k == "" || v == "" {
				continue
			}
		}
		if rule, ok := rules.propertyRule(entityRule, notePath, normalizeKey(k)); ok {
			fields[k] = rule.scaffoldValue(v)
		} else {
			fields[k] = v
		}
	}
	if len(fields) == 0 {
		return "", nil
	}
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		val, vn := fields[k], &yaml.Node{}
		if err := vn.Encode(val); err != nil {
			return "", err
		}
		if s, ok := val.(string); ok && !withDefaults && strings.HasPrefix(s, "[[") {
			vn.Style = yaml.DoubleQuotedStyle
		}
		mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, vn)
	}
	raw, err := yaml.Marshal(mapping)
	return "---\n" + string(raw) + "---\n\n", err
}
func (rules *Schema) renderScaffold(title, notePath string, entityRule *EntityRule, props, blocks map[string]string) (string, error) {
	fm, err := rules.renderFrontmatter(notePath, entityRule, props, true)
	return addBlocks(fm+"# "+title+"\n", blocks), err
}
func addBlocks(content string, blocks map[string]string) string {
	for _, name := range slices.Sorted(maps.Keys(blocks)) {
		content += "\n" + protectedBlock(name, blocks[name]) + "\n"
	}
	return content
}
