package index

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

func SchemaPrompt(root, targetEntity string, selectedRelations []string) (string, error) {
	dir, s, err := openVault(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	targetEntity = normalizeKey(targetEntity)
	if targetEntity != "" && !slices.Contains(s.entityNames, targetEntity) {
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
	if len(s.localGuidelines) > 0 {
		out.WriteString("## Scoped Guidelines\n")
		for _, g := range s.localGuidelines {
			fmt.Fprintf(&out, "### %s/\n%s\n\n", g.dir, g.text)
		}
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
		if e.ScopeDir != "" {
			fmt.Fprintf(&out, " (in %s/)", e.ScopeDir)
		}
		if e.Description != "" {
			fmt.Fprintf(&out, " | %s", e.Description)
		}
		if len(e.RequiredKeys) > 0 {
			fmt.Fprintf(&out, " | required: [%s]", strings.Join(e.RequiredKeys, ", "))
		}
		if len(e.RequiredHeadings) > 0 {
			fmt.Fprintf(&out, " | required headings: [%s]", strings.Join(e.RequiredHeadings, ", "))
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
		if len(e.Properties) > 0 {
			specs := make([]string, 0, len(e.Properties))
			for _, k := range slices.Sorted(maps.Keys(e.Properties)) {
				specs = append(specs, formatPropertySpec(k, e.Properties[k]))
			}
			fmt.Fprintf(&out, " | properties: [%s]", strings.Join(specs, "; "))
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
	if targetEntity == "" && len(selected) == 0 {
		views, issue := s.workspaceViews(dir)
		if issue != "" {
			fmt.Fprintf(&out, "\nShared views unavailable: %s\n", issue)
		}
		if len(views) > 0 {
			out.WriteString("\n## Saved Views\nUse query_vault with the exact view name. Filters below are already applied. Omit mode, q, where and entity filters. Read matches from items. The sidebar time window does not apply.\n")
			if len(s.folders) > 0 {
				out.WriteString(`For a known project directory use {"view":"<name>","scope":{"folder":"<project directory>/"}}.` + "\n")
			}
			if slices.Contains(s.entityNames, "project") {
				out.WriteString(`To find a project by name use {"mode":"keyword","q":"<project name>","include_entities":["project"]}. Then use {"view":"<name>","scope":{"anchors":["<returned project note path>"]}} to search its descendants.` + "\n")
			}
		}
		for _, v := range views {
			fmt.Fprintf(&out, "- %s", v.Name)
			if v.Description != "" {
				fmt.Fprintf(&out, " | %s", v.Description)
			}
			if v.Entity != "" {
				fmt.Fprintf(&out, " | entity=%s", v.Entity)
			}
			if len(v.Where) > 0 {
				filters, err := json.Marshal(v.Where)
				if err != nil {
					return "", fmt.Errorf("view %q: %w", v.Name, err)
				}
				fmt.Fprintf(&out, " | where=%s", filters)
			}
			if v.TreeScope != "" && v.Ancestors && v.Query == "" {
				fmt.Fprintf(&out, " | parent_groups by direct parent in %s, counted before limit", v.TreeScope)
			}
			if v.Anchor != "" && v.Folder == "" && len(s.folders) > 0 {
				fmt.Fprintf(&out, " | anchor=%s (narrow by scope.folder)", v.Anchor)
			}
			out.WriteByte('\n')
		}
	}
	s.writeSchemaExamples(&out, targetEntity, selected)
	if targetEntity == "" && len(selected) == 0 {
		writeVaultStructure(&out, dir, s)
	}
	out.WriteString("\nRun `leaf lint` after editing. Use `include_entities` to filter query results and `scope.max_depth` to bound traversal.\n")
	return out.String(), nil
}

func SchemaSummary(root string) (string, error) {
	dir, s, err := openVault(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	var out strings.Builder
	if guidelines := strings.Join(strings.Fields(s.Guidelines), " "); guidelines != "" {
		fmt.Fprintf(&out, "Vault guidelines: %s\n", truncateRunes(guidelines, 500))
	}
	fmt.Fprintf(&out, "Entities: %s\n", strings.Join(s.entityNames, ", "))
	for _, r := range s.Relations {
		s.writeRelationLine(&out, r)
	}
	if summary := summarizeVaultStructure(dir, s); summary != "" {
		out.WriteString(summary)
	}
	return truncateRunes(strings.TrimSpace(out.String()), 1800), nil
}

type folderProfile struct {
	count   int
	samples []string
	keys    map[string]int
}

type vaultProfile struct {
	folders   map[string]*folderProfile
	relations map[string]int
	tags      map[string]int
}

func inspectVaultStructure(dir *os.Root, s *Schema) vaultProfile {
	p := vaultProfile{
		folders:   map[string]*folderProfile{},
		relations: map[string]int{},
		tags:      map[string]int{},
	}
	_ = walkMarkdown(context.Background(), dir, s.IsIgnored, func(name string) error {
		raw, err := readScanNote(dir, name)
		if err != nil || raw == nil {
			return err
		}
		n := s.parseNote(name, raw, false)
		folder := "(root)"
		if dirName := path.Dir(name); dirName != "." {
			folder = dirName + "/"
		}
		fp := p.folders[folder]
		if fp == nil {
			fp = &folderProfile{keys: map[string]int{}}
			p.folders[folder] = fp
		}
		fp.count++
		if len(fp.samples) < 3 {
			fp.samples = append(fp.samples, cmp.Or(n.note.Title, stem(path.Base(name))))
		}
		seenKeys := map[string]bool{}
		for _, f := range n.fields {
			if f.value != nil && !seenKeys[f.key] {
				fp.keys[f.key]++
				seenKeys[f.key] = true
			}
		}
		seenRels := map[string]bool{}
		for _, l := range n.note.Links {
			if l.Relation != "" && l.Relation != relationLinksTo && !seenRels[l.Relation] {
				p.relations[l.Relation]++
				seenRels[l.Relation] = true
			}
		}
		for _, tag := range n.note.Tags {
			p.tags[tag]++
		}
		return nil
	})
	return p
}

func topCounts(counts map[string]int, limit int) []string {
	keys := slices.Collect(maps.Keys(counts))
	slices.SortFunc(keys, func(a, b string) int {
		if c := cmp.Compare(counts[b], counts[a]); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	if len(keys) > limit {
		keys = keys[:limit]
	}
	return keys
}

func writeVaultStructure(out *strings.Builder, dir *os.Root, s *Schema) {
	p := inspectVaultStructure(dir, s)
	if len(p.folders) == 0 && len(p.relations) == 0 && len(p.tags) == 0 {
		return
	}
	out.WriteString("\n## Vault Structure\n")
	if len(p.folders) > 0 {
		out.WriteString("Semantic folders observed on disk (place new notes in the folder matching their topic/role):\n")
		names := slices.Collect(maps.Keys(p.folders))
		slices.SortFunc(names, func(a, b string) int {
			if c := cmp.Compare(p.folders[b].count, p.folders[a].count); c != 0 {
				return c
			}
			return cmp.Compare(a, b)
		})
		if len(names) > 20 {
			names = names[:20]
		}
		for _, name := range names {
			fp := p.folders[name]
			fmt.Fprintf(out, "- %s (%d notes", name, fp.count)
			if len(fp.samples) > 0 {
				fmt.Fprintf(out, "; e.g. %s", strings.Join(fp.samples, ", "))
			}
			if keys := topCounts(fp.keys, 5); len(keys) > 0 {
				fmt.Fprintf(out, "; keys: %s", strings.Join(keys, ", "))
			}
			out.WriteString(")\n")
		}
	}
	if rels := topCounts(p.relations, 15); len(rels) > 0 {
		parts := make([]string, len(rels))
		for i, r := range rels {
			parts[i] = fmt.Sprintf("%s (%d)", r, p.relations[r])
		}
		fmt.Fprintf(out, "Observed relations: %s\n", strings.Join(parts, ", "))
	}
	if tags := topCounts(p.tags, 15); len(tags) > 0 {
		fmt.Fprintf(out, "Observed tags: %s\n", strings.Join(tags, ", "))
	}
}

func summarizeVaultStructure(dir *os.Root, s *Schema) string {
	p := inspectVaultStructure(dir, s)
	var out strings.Builder
	if len(p.folders) > 0 {
		names := slices.Collect(maps.Keys(p.folders))
		slices.SortFunc(names, func(a, b string) int {
			if c := cmp.Compare(p.folders[b].count, p.folders[a].count); c != 0 {
				return c
			}
			return cmp.Compare(a, b)
		})
		if len(names) > 12 {
			names = names[:12]
		}
		parts := make([]string, len(names))
		for i, name := range names {
			parts[i] = fmt.Sprintf("%s (%d)", name, p.folders[name].count)
		}
		fmt.Fprintf(&out, "Folders: %s\n", strings.Join(parts, ", "))
	}
	if rels := topCounts(p.relations, 10); len(rels) > 0 {
		fmt.Fprintf(&out, "Observed relations: %s\n", strings.Join(rels, ", "))
	}
	return out.String()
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
	// Strict creates perform this check under the writer lock.
	if !rules.Lint.Enforce {
		if err := requireUnused(dir, req.Path); err != nil {
			return EditResult{}, err
		}
		if err := rules.checkDraft(ctx, dir, req.Path, content); err != nil {
			return EditResult{}, err
		}
	}
	return s.CreateNote(ctx, root, CreateRequest{Path: req.Path, Content: &content})
}

func (rules *Schema) scaffoldContent(req ScaffoldRequest) (string, error) {
	var err error
	if !slices.Contains(rules.entityNames, req.Entity) {
		return "", fmt.Errorf("unknown entity %q. Use one of %s", req.Entity, strings.Join(rules.entityNames, ", "))
	}
	properties := make(map[string]string, len(req.Properties))
	for key, value := range req.Properties {
		if rules.hasTypedProperty(normalizeKey(key)) {
			key = normalizeKey(key)
		}
		if _, exists := properties[key]; exists {
			return "", fmt.Errorf("duplicate property %q", key)
		}
		properties[key] = value
	}
	if req.Parent != "" {
		parent := strings.TrimSpace(req.Parent)
		if !strings.HasPrefix(parent, "[[") {
			parent = "[[" + parent + "]]"
		}
		keys := rules.relationNames(req.Entity, func(r RelationRule) bool { return r.IsHierarchy })
		if len(keys) != 1 {
			return "", fmt.Errorf("entity %q needs exactly one outgoing hierarchy relation to use parent. Set the relation property explicitly", req.Entity)
		}
		key := keys[0]
		if _, set := properties[key]; set {
			return "", fmt.Errorf("parent and front matter property %q cannot be supplied together", key)
		}
		properties[key] = parent
	}
	base := path.Base(req.Path)
	title := cmp.Or(strings.Join(strings.Fields(req.Title), " "), stem(base))
	var content string
	for _, rule := range rules.Entities {
		if rule.Entity != req.Entity || !rule.matchesPath(req.Path, base) {
			continue
		}
		props := maps.Clone(properties)
		if fm := rule.Match.Frontmatter; fm != nil {
			if v, ok := props[fm.Key]; ok && v != fm.Equals {
				continue
			}
		}
		rule.fillMatch(props)
		proposed, err := rules.renderScaffold(title, req.Path, &rule, props, nil)
		if err != nil {
			return "", err
		}
		p, _ := rules.metadata(req.Path, proposed)
		if p.entityRule == nil || p.note.Entity != req.Entity {
			continue
		}
		// The first matching entity rule owns the template.
		content = addBlocks(addHeadings(proposed, p.entityRule.RequiredHeadings), p.entityRule.ProtectedBlocks)
		break
	}
	if content == "" {
		if req.Entity != "note" {
			return "", fmt.Errorf("path or properties do not match entity %q in schema.yaml", req.Entity)
		}
		content, err = rules.renderScaffold(title, req.Path, nil, properties, nil)
		if err != nil {
			return "", err
		}
		if p, _ := rules.metadata(req.Path, content); p.note.Entity != req.Entity {
			return "", fmt.Errorf("schema classifies %q as %q. Choose a matching path or properties for %q", req.Path, p.note.Entity, req.Entity)
		}
	}
	return content, nil
}

func (r *EntityRule) fillMatch(properties map[string]string) {
	if fm := r.Match.Frontmatter; fm != nil {
		properties[fm.Key] = fm.Equals
	}
	if prefix := strings.TrimPrefix(r.Match.TagPrefix, "#"); prefix != "" && properties["tags"] == "" {
		properties["tags"] = prefix
	}
}

func (rules *Schema) renderScaffold(title, notePath string, entityRule *EntityRule, properties, blocks map[string]string) (string, error) {
	var out strings.Builder
	fields := make(map[string]any, len(properties))
	for key, rule := range rules.Properties {
		if rule.Default != nil {
			fields[key] = rule.Default
		}
	}
	// Apply shallower-to-deeper scoped property defaults so deeper scopes win.
	for i := len(rules.scopedProperties) - 1; i >= 0; i-- {
		sp := rules.scopedProperties[i]
		if !pathInDir(notePath, sp.dir) {
			continue
		}
		for key, rule := range sp.properties {
			if rule.Default != nil {
				fields[key] = rule.Default
			}
		}
	}
	if entityRule != nil {
		for key, rule := range entityRule.Properties {
			if rule.Default != nil {
				fields[key] = rule.Default
			}
		}
	}
	for key, value := range properties {
		if rule, ok := rules.propertyRule(entityRule, notePath, normalizeKey(key)); ok {
			fields[key] = rule.scaffoldValue(value)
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
	return addBlocks(out.String(), blocks), nil
}

func addHeadings(content string, headings []string) string {
	if len(headings) == 0 {
		return content
	}
	var out strings.Builder
	out.WriteString(content)
	for _, heading := range headings {
		fmt.Fprintf(&out, "\n## %s\n", heading)
	}
	return out.String()
}

func addBlocks(content string, blocks map[string]string) string {
	if len(blocks) == 0 {
		return content
	}
	var out strings.Builder
	out.WriteString(content)
	for _, name := range slices.Sorted(maps.Keys(blocks)) {
		fmt.Fprintf(&out, "\n%s\n", protectedBlock(name, blocks[name]))
	}
	return out.String()
}
