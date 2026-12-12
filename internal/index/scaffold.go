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

func SchemaPrompt(root, targetEntity string, selectedRelations []string) (string, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	s, _, err := loadSchema(dir)
	if err != nil {
		return "", err
	}
	targetEntity = normalizeKey(targetEntity)
	if targetEntity != "" && !slices.Contains(s.entityNames(), targetEntity) {
		return "", fmt.Errorf("unknown entity %q", targetEntity)
	}
	selected := make(map[string]bool, len(selectedRelations))
	for _, name := range selectedRelations {
		name = normalizeKey(name)
		if _, ok := s.relations[name]; !ok {
			return "", fmt.Errorf("unknown relation %q", name)
		}
		selected[name] = true
	}

	var out strings.Builder
	if guidelines := strings.TrimSpace(s.Guidelines); guidelines != "" {
		fmt.Fprintf(&out, "## Guidelines\n%s\n\n", guidelines)
	}
	out.WriteString("## Entities\n")
	if targetEntity == "" || targetEntity == "note" {
		out.WriteString("- note | Fallback for Markdown notes that match no entity rule.\n")
	}
	for _, e := range s.Entities {
		if targetEntity != "" && e.Entity != targetEntity {
			continue
		}
		fmt.Fprintf(&out, "- %s", e.Entity)
		if e.Description != "" {
			fmt.Fprintf(&out, " | %s", e.Description)
		}
		if len(e.RequiredKeys) > 0 {
			fmt.Fprintf(&out, " | required: [%s]", strings.Join(e.RequiredKeys, ", "))
		}
		if e.Match.Path != "" {
			fmt.Fprintf(&out, " | path matches %q", e.Match.Path)
		}
		if e.Match.FilenameRegex != "" {
			fmt.Fprintf(&out, " | filename matches %q", e.Match.FilenameRegex)
		}
		if e.Match.TagPrefix != "" {
			fmt.Fprintf(&out, " | tag starts with %q", e.Match.TagPrefix)
		}
		if fm := e.Match.Frontmatter; fm != nil {
			fmt.Fprintf(&out, " | frontmatter %s equals %q", fm.Key, fm.Equals)
		}
		if len(e.ProtectedBlocks) > 0 {
			fmt.Fprintf(&out, " | protected blocks: [%s] (generate with leaf new --entity %s)",
				strings.Join(slices.Sorted(maps.Keys(e.ProtectedBlocks)), ", "), e.Entity)
		}
		out.WriteByte('\n')
	}
	out.WriteString("The first entity rule whose conditions all match determines the entity. Fill required keys in YAML frontmatter.\n")
	var keys []string
	for _, key := range slices.Sorted(maps.Keys(s.allowedKeys)) {
		if _, isRelation := s.relations[key]; !isRelation {
			keys = append(keys, key)
		}
	}
	fmt.Fprintf(&out, "\n## Properties\n%s\n", strings.Join(keys, ", "))

	s.writeProperties(&out)
	out.WriteString("\n## Relations\n")
	if len(s.Relations) == 0 {
		out.WriteString("No relations declared. Ordinary wikilinks use links_to.\n")
	} else {
		out.WriteString("Use the relation name as a frontmatter key with a quoted wikilink value such as \"[[/path/to/Target.md]]\" or a list of quoted wikilinks. Inline properties use key:: [[/path/to/Target.md]].\n")
		out.WriteString("The arrow runs from the declaring note to the linked note. * allows any entity. Hierarchy edges must not form cycles within a tree scope. Explicit acyclic relations must not form cycles across the vault. An exclusive group allows at most one outgoing property link per note.\n")
	}
	for _, r := range s.Relations {
		if len(selected) > 0 && !selected[r.Name] {
			continue
		}
		out.WriteString("- ")
		s.writeRelationLine(&out, r)
	}

	if len(s.folders)+len(s.outlines) > 0 {
		out.WriteString("\n## Hierarchies\n")
		for _, h := range s.folders {
			fmt.Fprintf(&out, "- %s uses filesystem paths for folder scopes.\n", h)
		}
		for _, h := range s.outlines {
			fmt.Fprintf(&out, "- %s derives child-to-parent links from nested Markdown lists", h.Name)
			if len(h.OnlyInEntities) > 0 {
				fmt.Fprintf(&out, " in [%s]", strings.Join(h.OnlyInEntities, ", "))
			}
			out.WriteString(".\n")
		}
	}
	s.writeSchemaExamples(&out, targetEntity, selected)
	out.WriteString("\nRun `leaf lint` after editing. Use `include_entities` to filter query results and `scope.max_depth` to bound traversal.\n")
	return out.String(), nil
}

func SchemaSummary(root string) (string, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	s, _, err := loadSchema(dir)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	if guidelines := strings.Join(strings.Fields(s.Guidelines), " "); guidelines != "" {
		fmt.Fprintf(&out, "Vault guidelines: %s\n", truncateRunes(guidelines, 500))
	}
	fmt.Fprintf(&out, "Entities: %s\n", strings.Join(s.entityNames(), ", "))
	for _, r := range s.Relations {
		s.writeRelationLine(&out, r)
	}
	return truncateRunes(strings.TrimSpace(out.String()), 1800), nil
}

func (s *Schema) writeRelationLine(out *strings.Builder, r RelationRule) {
	var flags []string
	if r.IsHierarchy {
		flags = append(flags, "hierarchy")
	}
	if r.Acyclic {
		flags = append(flags, "acyclic")
	}
	if r.TreeScope != "" {
		flags = append(flags, "tree_scope:"+r.TreeScope)
	}
	if r.ExclusiveGroup != "" {
		flags = append(flags, "exclusive:"+r.ExclusiveGroup)
	}
	if r.Name == s.SupersessionRelation {
		flags = append(flags, "supersession")
	}
	fmt.Fprintf(out, "%s (%s -> %s)", r.Name, entityList(r.From), entityList(r.To))
	if len(flags) > 0 {
		fmt.Fprintf(out, " [%s]", strings.Join(flags, ", "))
	}
	if description := strings.Join(strings.Fields(r.Description), " "); description != "" {
		fmt.Fprintf(out, " | %s", description)
	}
	out.WriteByte('\n')
}

func truncateRunes(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}

func entityList(entities StringOrSlice) string {
	if len(entities) == 0 {
		return "*"
	}
	return strings.Join(entities, "|")
}

type ScaffoldRequest struct {
	Path       string            `json:"path" jsonschema:"New vault-relative Markdown path"`
	Entity     string            `json:"entity,omitempty" jsonschema:"Entity from schema.yaml (default note)"`
	Title      string            `json:"title,omitempty" jsonschema:"Note heading (defaults to the filename stem)"`
	Parent     string            `json:"parent,omitempty" jsonschema:"Existing parent wikilink or target when the entity has one outgoing hierarchy relation"`
	Properties map[string]string `json:"properties,omitempty" jsonschema:"Front matter keys and their string values"`
}

func (s *Store) Scaffold(ctx context.Context, root string, req ScaffoldRequest) (EditResult, error) {
	if err := validateNotePath(req.Path); err != nil {
		return EditResult{}, err
	}
	req.Entity = normalizeKey(req.Entity)
	if req.Entity == "" {
		req.Entity = "note"
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Close()
	rules, _, err := loadSchema(dir)
	if err != nil {
		return EditResult{}, err
	}
	if !slices.Contains(rules.entityNames(), req.Entity) {
		return EditResult{}, fmt.Errorf("unknown entity %q. Use one of %s", req.Entity, strings.Join(rules.entityNames(), ", "))
	}
	properties := make(map[string]string, len(req.Properties))
	for key, value := range req.Properties {
		if _, typed := rules.Properties[normalizeKey(key)]; typed {
			key = normalizeKey(key)
		}
		if _, exists := properties[key]; exists {
			return EditResult{}, fmt.Errorf("duplicate property %q", key)
		}
		properties[key] = value
	}
	if req.Parent != "" {
		parent := strings.TrimSpace(req.Parent)
		if !strings.HasPrefix(parent, "[[") {
			parent = "[[" + parent + "]]"
		}
		var keys []string
		for _, rule := range rules.Relations {
			if rule.IsHierarchy && allowsEntity(rule.From, req.Entity) {
				keys = append(keys, rule.Name)
			}
		}
		if len(keys) != 1 {
			return EditResult{}, fmt.Errorf("entity %q needs exactly one outgoing hierarchy relation to use parent. Set the relation property explicitly", req.Entity)
		}
		key := keys[0]
		if _, set := properties[key]; set {
			return EditResult{}, fmt.Errorf("parent and front matter property %q cannot be supplied together", key)
		}
		properties[key] = parent
	}
	title := strings.Join(strings.Fields(req.Title), " ")
	if title == "" {
		title = stem(path.Base(req.Path))
	}
	var content string
	for _, rule := range rules.Entities {
		if rule.Entity != req.Entity {
			continue
		}
		props := maps.Clone(properties)
		if fm := rule.Match.Frontmatter; fm != nil {
			if v, ok := props[fm.Key]; ok && v != fm.Equals {
				continue
			}
			props[fm.Key] = fm.Equals
		}
		if prefix := strings.TrimPrefix(rule.Match.TagPrefix, "#"); prefix != "" && props["tags"] == "" {
			props["tags"] = prefix
		}
		proposed, err := rules.renderScaffold(title, props, rule.ProtectedBlocks)
		if err != nil {
			return EditResult{}, err
		}
		p := rules.parseNote(req.Path, []byte(proposed), false)
		if p.entityRule == nil || p.note.Entity != req.Entity {
			continue
		}
		// The first matching entity rule owns the template.
		content, err = rules.renderScaffold(title, props, p.entityRule.ProtectedBlocks)
		if err != nil {
			return EditResult{}, err
		}
		break
	}
	if content == "" {
		if req.Entity != "note" {
			return EditResult{}, fmt.Errorf("path or properties do not match entity %q in schema.yaml", req.Entity)
		}
		content, err = rules.renderScaffold(title, properties, nil)
		if err != nil {
			return EditResult{}, err
		}
	}
	p := rules.parseNote(req.Path, []byte(content), false)
	if p.note.Entity != req.Entity {
		return EditResult{}, fmt.Errorf("schema classifies %q as %q. Choose a matching path or properties for %q", req.Path, p.note.Entity, req.Entity)
	}
	// Strict creates validate the whole draft vault under the writer lock.
	// With enforcement disabled, scaffolding still validates its own note.
	if !rules.Lint.Enforce {
		if _, err := dir.Lstat(req.Path); err == nil {
			return EditResult{}, ErrNoteExists
		}
		issues, err := rules.lintDraft(ctx, dir, req.Path, content)
		if err != nil {
			return EditResult{}, err
		}
		issues = slices.DeleteFunc(issues, func(issue LintIssue) bool { return issue.Path != req.Path })
		if err := lintErrors(issues); err != nil {
			return EditResult{}, err
		}
	}
	return s.CreateNote(ctx, root, CreateRequest{Path: req.Path, Content: &content})
}

func (rules *Schema) renderScaffold(title string, properties, blocks map[string]string) (string, error) {
	var out strings.Builder
	fields := make(map[string]any, len(properties))
	for key, rule := range rules.Properties {
		if rule.Default != nil {
			fields[key] = rule.Default
		}
	}
	for key, value := range properties {
		if r, ok := rules.Properties[key]; ok {
			fields[key] = r.scaffoldValue(value)
		} else {
			fields[key] = value
		}
	}
	if len(fields) > 0 {
		header, err := yaml.Marshal(fields)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&out, "---\n%s---\n\n", header)
	}
	fmt.Fprintf(&out, "# %s\n", title)
	for _, name := range slices.Sorted(maps.Keys(blocks)) {
		fmt.Fprintf(&out, "\n%s\n", protectedBlock(name, blocks[name]))
	}
	return out.String(), nil
}
