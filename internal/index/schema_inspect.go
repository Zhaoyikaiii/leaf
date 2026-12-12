package index

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

type SchemaFileInfo struct {
	Path        string `json:"path"`
	ScopeDir    string `json:"scope_dir,omitempty"`
	EntityCount int    `json:"entity_count"`
	PropCount   int    `json:"prop_count"`
	KeyCount    int    `json:"key_count"`
	HasGuide    bool   `json:"has_guidelines"`
}

type SchemaPropertyInfo struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Values  []string `json:"values,omitempty"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Default string   `json:"default,omitempty"`
	Source  string   `json:"source,omitempty"`
}

type SchemaEntityInfo struct {
	Entity           string               `json:"entity"`
	Description      string               `json:"description,omitempty"`
	ScopeDir         string               `json:"scope_dir,omitempty"`
	SourceFile       string               `json:"source_file"`
	Conditions       []string             `json:"conditions"`
	RequiredKeys     []string             `json:"required_keys,omitempty"`
	RequiredHeadings []string             `json:"required_headings,omitempty"`
	Properties       []SchemaPropertyInfo `json:"properties,omitempty"`
	ProtectedBlocks  []string             `json:"protected_blocks,omitempty"`
	NoteCount        int                  `json:"note_count"`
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
	HasRootSchema        bool                  `json:"has_root_schema"`
	EnforceLint          bool                  `json:"enforce_lint"`
	SupersessionRelation string                `json:"supersession_relation,omitempty"`
	TotalNotes           int                   `json:"total_notes"`
	FallbackNoteCount    int                   `json:"fallback_note_count"`
	EntityCounts         map[string]int        `json:"entity_counts"`
	Files                []SchemaFileInfo      `json:"files"`
	Entities             []SchemaEntityInfo    `json:"entities"`
	Properties           []SchemaPropertyInfo  `json:"properties"`
	Relations            []SchemaRelationInfo  `json:"relations"`
	Hierarchies          []SchemaHierarchyInfo `json:"hierarchies"`
	Views                []ViewRule            `json:"views"`
	Guidelines           []SchemaGuidelineInfo `json:"guidelines"`
	IgnorePaths          []string              `json:"ignore_paths"`
	RawRootYAML          string                `json:"raw_root_yaml"`
}

type NoteSchemaExplanation struct {
	Path                string                `json:"path"`
	Entity              string                `json:"entity"`
	Fallback            bool                  `json:"fallback"`
	SourceFile          string                `json:"source_file,omitempty"`
	RuleIndex           int                   `json:"rule_index,omitempty"`
	Description         string                `json:"description,omitempty"`
	MatchedConditions   []string              `json:"matched_conditions"`
	RequiredKeys        []string              `json:"required_keys,omitempty"`
	RequiredHeadings    []string              `json:"required_headings,omitempty"`
	EffectiveProperties []SchemaPropertyInfo  `json:"effective_properties"`
	Guidelines          []SchemaGuidelineInfo `json:"guidelines"`
}

func formatRuleConditions(e EntityRule) []string {
	conds := []string{}
	if e.Match.Path != "" {
		conds = append(conds, fmt.Sprintf("路径匹配 %q", e.Match.Path))
	}
	if e.Match.FilenameRegex != "" {
		conds = append(conds, fmt.Sprintf("文件名匹配正则 %q", e.Match.FilenameRegex))
	}
	if e.Match.TagPrefix != "" {
		conds = append(conds, fmt.Sprintf("包含标签前缀 #%s", strings.TrimPrefix(e.Match.TagPrefix, "#")))
	}
	if fm := e.Match.Frontmatter; fm != nil {
		conds = append(conds, fmt.Sprintf("Frontmatter 字段 %s = %q", fm.Key, fm.Equals))
	}
	return conds
}

func toSchemaPropertyInfo(name string, rule PropertyRule, source string) SchemaPropertyInfo {
	info := SchemaPropertyInfo{
		Name:   name,
		Type:   rule.Type,
		Values: slices.Clone(rule.Values),
		Min:    rule.Min,
		Max:    rule.Max,
		Source: source,
	}
	if rule.Default != nil {
		info.Default = fmt.Sprint(rule.Default)
	}
	return info
}

func sourceFileForDir(scopeDir string) string {
	if scopeDir == "" {
		return schemaFilename
	}
	return path.Join(scopeDir, schemaFilename)
}

func (s *Store) InspectSchema(ctx context.Context, root string) (SchemaOverview, error) {
	out := SchemaOverview{
		EntityCounts: map[string]int{},
		Files:        []SchemaFileInfo{},
		Entities:     []SchemaEntityInfo{},
		Properties:   []SchemaPropertyInfo{},
		Relations:    []SchemaRelationInfo{},
		Hierarchies:  []SchemaHierarchyInfo{},
		Views:        []ViewRule{},
		Guidelines:   []SchemaGuidelineInfo{},
		IgnorePaths:  []string{},
	}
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

	out.HasRootSchema = len(rawRoot) > 0
	out.EnforceLint = rules.Lint.Enforce
	out.SupersessionRelation = rules.SupersessionRelation
	out.RawRootYAML = string(rawRoot)
	out.IgnorePaths = slices.Clone(rules.Ignore.Paths)
	if out.IgnorePaths == nil {
		out.IgnorePaths = []string{}
	}

	// Count notes per entity from indexed SQLite store.
	rows, err := s.readDB.QueryContext(ctx, "SELECT entity, COUNT(*) FROM notes GROUP BY entity")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var entity string
		var count int
		if err := rows.Scan(&entity, &count); err != nil {
			return out, err
		}
		if entity == "" {
			entity = "note"
		}
		out.EntityCounts[entity] = count
		out.TotalNotes += count
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.FallbackNoteCount = out.EntityCounts["note"]

	// Collect schema file metadata (root + local files).
	if len(rawRoot) > 0 {
		var rootDoc struct {
			Entities   []EntityRule            `yaml:"entities"`
			Properties map[string]PropertyRule `yaml:"properties"`
			Keys       []string                `yaml:"keys"`
			Guidelines string                  `yaml:"guidelines"`
		}
		_ = yaml.Unmarshal(rawRoot, &rootDoc)
		out.Files = append(out.Files, SchemaFileInfo{
			Path:        schemaFilename,
			EntityCount: len(rootDoc.Entities),
			PropCount:   len(rootDoc.Properties),
			KeyCount:    len(rootDoc.Keys),
			HasGuide:    strings.TrimSpace(rootDoc.Guidelines) != "",
		})
	}
	for _, local := range locals {
		var sub localSchemaYAML
		_ = yaml.Unmarshal(local.raw, &sub)
		out.Files = append(out.Files, SchemaFileInfo{
			Path:        path.Join(local.dir, schemaFilename),
			ScopeDir:    local.dir,
			EntityCount: len(sub.Entities),
			PropCount:   len(sub.Properties),
			KeyCount:    len(sub.Keys),
			HasGuide:    strings.TrimSpace(sub.Guidelines) != "",
		})
	}

	// Entities in effective evaluation order.
	for _, e := range rules.Entities {
		src := sourceFileForDir(e.ScopeDir)
		props := make([]SchemaPropertyInfo, 0, len(e.Properties))
		for _, k := range slices.Sorted(maps.Keys(e.Properties)) {
			props = append(props, toSchemaPropertyInfo(k, e.Properties[k], src+" · "+e.Entity))
		}
		out.Entities = append(out.Entities, SchemaEntityInfo{
			Entity:           e.Entity,
			Description:      e.Description,
			ScopeDir:         e.ScopeDir,
			SourceFile:       src,
			Conditions:       formatRuleConditions(e),
			RequiredKeys:     slices.Clone(e.RequiredKeys),
			RequiredHeadings: slices.Clone(e.RequiredHeadings),
			Properties:       props,
			ProtectedBlocks:  slices.Sorted(maps.Keys(e.ProtectedBlocks)),
			NoteCount:        out.EntityCounts[e.Entity],
		})
	}

	// Root & scoped properties.
	for _, k := range slices.Sorted(maps.Keys(rules.Properties)) {
		out.Properties = append(out.Properties, toSchemaPropertyInfo(k, rules.Properties[k], schemaFilename))
	}
	for _, sp := range rules.scopedProperties {
		src := sourceFileForDir(sp.dir)
		for _, k := range slices.Sorted(maps.Keys(sp.properties)) {
			out.Properties = append(out.Properties, toSchemaPropertyInfo(k, sp.properties[k], src))
		}
	}

	// Relations.
	for _, r := range rules.Relations {
		out.Relations = append(out.Relations, SchemaRelationInfo{
			Name:           r.Name,
			Description:    r.Description,
			From:           slices.Clone([]string(r.From)),
			To:             slices.Clone([]string(r.To)),
			IsHierarchy:    r.IsHierarchy,
			TreeScope:      r.TreeScope,
			Acyclic:        r.Acyclic,
			ExclusiveGroup: r.ExclusiveGroup,
			IsSupersession: r.Name == rules.SupersessionRelation,
		})
	}

	// Hierarchies.
	for _, h := range rules.Hierarchies {
		enabled := h.Enabled == nil || *h.Enabled
		out.Hierarchies = append(out.Hierarchies, SchemaHierarchyInfo{
			Name:           h.Name,
			Source:         string(h.Source),
			OnlyInEntities: slices.Clone(h.OnlyInEntities),
			Enabled:        enabled,
		})
	}

	// Views.
	out.Views = append(out.Views, rules.Views...)

	// Guidelines (root first, then local directories).
	if g := strings.TrimSpace(rules.Guidelines); g != "" {
		out.Guidelines = append(out.Guidelines, SchemaGuidelineInfo{
			SourceFile: schemaFilename,
			Text:       g,
		})
	}
	for _, lg := range rules.localGuidelines {
		out.Guidelines = append(out.Guidelines, SchemaGuidelineInfo{
			ScopeDir:   lg.dir,
			SourceFile: sourceFileForDir(lg.dir),
			Text:       lg.text,
		})
	}

	return out, nil
}

func (s *Store) ExplainNote(_ context.Context, root, notePath string) (NoteSchemaExplanation, error) {
	out := NoteSchemaExplanation{
		Path:                notePath,
		Entity:              "note",
		MatchedConditions:   []string{},
		EffectiveProperties: []SchemaPropertyInfo{},
		Guidelines:          []SchemaGuidelineInfo{},
	}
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
		out.Fallback = true
		out.Description = "未命中任何自定义实体规则，默认归为通用笔记（note）。"
	} else {
		rule := *p.entityRule
		out.SourceFile = sourceFileForDir(rule.ScopeDir)
		out.Description = rule.Description
		out.MatchedConditions = formatRuleConditions(rule)
		out.RequiredKeys = slices.Clone(rule.RequiredKeys)
		out.RequiredHeadings = slices.Clone(rule.RequiredHeadings)
		for i := range rules.Entities {
			if &rules.Entities[i] == p.entityRule {
				out.RuleIndex = i + 1
				break
			}
		}
	}

	// Effective property rules for this specific note (entity > deepest scoped dir > root).
	seenProp := map[string]bool{}
	if p.entityRule != nil {
		src := sourceFileForDir(p.entityRule.ScopeDir) + " · 实体 " + p.entityRule.Entity
		for _, k := range slices.Sorted(maps.Keys(p.entityRule.Properties)) {
			seenProp[k] = true
			out.EffectiveProperties = append(out.EffectiveProperties, toSchemaPropertyInfo(k, p.entityRule.Properties[k], src))
		}
	}
	for _, sp := range rules.scopedProperties {
		if !pathInDir(notePath, sp.dir) {
			continue
		}
		src := sourceFileForDir(sp.dir)
		for _, k := range slices.Sorted(maps.Keys(sp.properties)) {
			if seenProp[k] {
				continue
			}
			seenProp[k] = true
			out.EffectiveProperties = append(out.EffectiveProperties, toSchemaPropertyInfo(k, sp.properties[k], src))
		}
	}
	for _, k := range slices.Sorted(maps.Keys(rules.Properties)) {
		if seenProp[k] {
			continue
		}
		seenProp[k] = true
		out.EffectiveProperties = append(out.EffectiveProperties, toSchemaPropertyInfo(k, rules.Properties[k], schemaFilename))
	}

	// Applicable guidelines (matching local dirs deepest-first, then root).
	for _, lg := range rules.localGuidelines {
		if pathInDir(notePath, lg.dir) {
			out.Guidelines = append(out.Guidelines, SchemaGuidelineInfo{
				ScopeDir:   lg.dir,
				SourceFile: sourceFileForDir(lg.dir),
				Text:       lg.text,
			})
		}
	}
	if g := strings.TrimSpace(rules.Guidelines); g != "" {
		out.Guidelines = append(out.Guidelines, SchemaGuidelineInfo{
			SourceFile: schemaFilename,
			Text:       g,
		})
	}
	return out, nil
}
