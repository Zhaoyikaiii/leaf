package index

import (
	"context"
	"fmt"
	"path"
	"regexp/syntax"
	"slices"
	"strings"
)

type exampleNote struct {
	path, entity string
	rule         *EntityRule
}

func (s *Schema) writeSchemaExamples(out *strings.Builder, targetEntity string, selected map[string]bool) {
	var notes []exampleNote
	for i := range s.Entities {
		notes = append(notes, s.examplePaths(s.Entities[i].Entity, &s.Entities[i])...)
	}
	notes = append(notes, s.examplePaths("note", nil)...)

	count := 0
	demonstrated := make(map[string]bool)
	for _, relation := range s.Relations {
		if demonstrated[relation.Name] || len(selected) != 0 && !selected[relation.Name] {
			continue
		}
		drafts := s.relationExample(notes, targetEntity, relation)
		if len(drafts) == 0 {
			continue
		}
		writeExample(out, count, relation.Name, drafts...)
		for _, link := range drafts[len(drafts)-1].note.Links {
			if link.Kind == "property" {
				demonstrated[link.Relation] = true
			}
		}
		count++
		if count == 2 {
			return
		}
	}
	if count != 0 {
		return
	}

	for _, note := range notes {
		if targetEntity != "" && note.entity != targetEntity {
			continue
		}
		draft := s.renderExample(note, nil, exampleNote{})
		if draft.note.Entity != note.entity || !s.validExamples(draft) {
			continue
		}
		writeExample(out, 0, "", draft)
		return
	}
	out.WriteString("\nA frontmatter example could not be generated for the selected match rules and required fields. Use the entity rules above to choose a path and values, then preview the draft with lint_vault.\n")
}

func (s *Schema) relationExample(notes []exampleNote, targetEntity string, relation RelationRule) []parsed {
	for _, from := range notes {
		if (targetEntity != "" && targetEntity != from.entity) || !allowsEntity(relation.From, from.entity) {
			continue
		}
		for _, to := range notes {
			if from.path == to.path || !allowsEntity(relation.To, to.entity) {
				continue
			}
			target := s.renderExample(to, nil, from)
			if target.note.Entity != to.entity {
				continue
			}
			links := map[string]string{relation.Name: to.path}
			drafts := []parsed{target}
			// Required relations may need different target entities. Add
			// standalone example notes without recursively expanding a graph.
			if from.rule != nil {
				for _, key := range from.rule.RequiredKeys {
					r, ok := s.relations[key]
					if !ok || r.allows(from.entity, to.entity) {
						continue
					}
					for _, other := range notes {
						if other.path == from.path || other.path == to.path || !r.allows(from.entity, other.entity) {
							continue
						}
						extra := s.renderExample(other, nil, exampleNote{})
						if extra.note.Entity != other.entity || !s.validExamples(extra) {
							continue
						}
						links[key] = other.path
						if !slices.ContainsFunc(drafts, func(d parsed) bool { return d.note.Path == other.path }) {
							drafts = append(drafts, extra)
						}
						break
					}
				}
			}
			source := s.renderExample(from, links, to)
			if source.note.Entity != from.entity {
				continue
			}
			hasLink := slices.ContainsFunc(source.note.Links, func(link Link) bool {
				return link.Kind == "property" && link.Relation == relation.Name && link.Raw == "/"+to.path
			})
			drafts = append(drafts, source)
			if hasLink && s.validExamples(drafts...) {
				return drafts
			}
		}
	}
	return nil
}

func (s *Schema) examplePaths(entity string, rule *EntityRule) []exampleNote {
	name := "Example-" + entity + ".md"
	files := []string{name, "Second-" + entity + ".md"}
	pattern := ""
	if rule != nil {
		pattern = rule.Match.Path
		if name := regexSample(rule.Match.FilenameRegex); name != "" {
			files = append(files, name)
			if !markdownPath(name) {
				files = append(files, name+".md")
			}
		}
	}
	var notes []exampleNote
	seen := make(map[string]bool)
	for _, file := range files {
		candidates := []string{file, "examples/" + file}
		if pattern != "" {
			// Try a concrete path from the glob, including common directory
			// patterns like projects/** and daily/**/*.md.
			base := strings.TrimSuffix(file, ".md")
			candidates = append(candidates, strings.NewReplacer("**/", "", "**", file, "*", base, "?", "a").Replace(pattern))
			candidates = append(candidates, path.Join(path.Dir(pattern), file))
		}
		for _, candidate := range candidates {
			if seen[candidate] || validateNotePath(candidate) != nil || s.IsIgnored(candidate) {
				continue
			}
			seen[candidate] = true
			// Skip impossible paths before generating and parsing pairs of notes.
			if entity == "note" || slices.ContainsFunc(s.Entities, func(r EntityRule) bool {
				return r.Entity == entity && r.matchesPath(candidate, path.Base(candidate))
			}) {
				notes = append(notes, exampleNote{path: candidate, entity: entity, rule: rule})
			}
		}
	}
	return notes
}

func regexSample(pattern string) string {
	if pattern == "" {
		return ""
	}
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return ""
	}
	var sample func(*syntax.Regexp) string
	sample = func(r *syntax.Regexp) string {
		switch r.Op {
		case syntax.OpLiteral:
			if len(r.Rune) <= 255 {
				return string(r.Rune)
			}
		case syntax.OpCharClass:
			return string(r.Rune[0])
		case syntax.OpAnyCharNotNL, syntax.OpAnyChar:
			return "a"
		case syntax.OpCapture, syntax.OpAlternate, syntax.OpPlus:
			return sample(r.Sub[0])
		case syntax.OpConcat:
			var out strings.Builder
			for _, sub := range r.Sub {
				out.WriteString(sample(sub))
				if out.Len() > 255 {
					return ""
				}
			}
			return out.String()
		case syntax.OpRepeat:
			part := sample(r.Sub[0])
			if len(part)*r.Min <= 255 {
				return strings.Repeat(part, r.Min)
			}
		}
		return ""
	}
	return sample(re)
}

func (s *Schema) renderExample(example exampleNote, links map[string]string, target exampleNote) parsed {
	properties := map[string]string{"title": "Example " + example.entity}
	var blocks map[string]string
	if r := example.rule; r != nil {
		for _, key := range r.RequiredKeys {
			rule, _ := s.propertyRule(r, example.path, key)
			properties[key] = rule.example()
			if rule, ok := s.relations[key]; ok && target.path != "" && rule.allows(example.entity, target.entity) {
				properties[key] = "[[/" + target.path + "]]"
			}
		}
		r.fillMatch(properties)
		blocks = r.ProtectedBlocks
	}
	for relation, dest := range links {
		properties[relation] = "[[/" + dest + "]]"
	}
	content, err := s.renderScaffold("Example "+example.entity, example.path, example.rule, properties, blocks)
	if err != nil {
		return parsed{}
	}
	return s.parseNote(example.path, []byte(content), false)
}

func (s *Schema) validExamples(drafts ...parsed) bool {
	notes := make(map[string]parsed, len(drafts))
	for _, draft := range drafts {
		notes[draft.note.Path] = draft
	}
	issues, err := s.lintNotes(context.Background(), notes)
	return err == nil && len(issues) == 0
}

func writeExample(out *strings.Builder, index int, relation string, drafts ...parsed) {
	if index == 0 {
		out.WriteString("\n## Valid examples\nEach example describes its own sample notes. In the live vault, use an existing target path or create the target first. Use the entity match rules and fill required properties with real values.\n")
	}
	if relation != "" {
		fmt.Fprintf(out, "\n### %s\n", relation)
	}
	for _, draft := range drafts {
		// Use a longer fence when a protected block contains fenced Markdown.
		content := strings.TrimSpace(draft.note.Content)
		fence := "```"
		for strings.Contains(content, fence) {
			fence += "`"
		}
		fmt.Fprintf(out, "\n%s (%s)\n%smarkdown\n%s\n%s\n", draft.note.Path, draft.note.Entity, fence, content, fence)
	}
}
