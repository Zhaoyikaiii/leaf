package index

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
	"leaf.local/app/internal/dbsql"
)

type CanvasNoteRequest struct {
	Path         string            `json:"path"`
	Entity       string            `json:"entity,omitempty"`
	Properties   map[string]string `json:"properties,omitempty"`
	Body         string            `json:"body,omitempty"`
	Source       string            `json:"source,omitempty"`
	ExpectedHash string            `json:"expected_hash,omitempty"`
	Relation     string            `json:"relation,omitempty"`
	Reverse      bool              `json:"reverse,omitempty"`
}

func (rules *Schema) renderFrontmatter(notePath string, props map[string]string) (string, error) {
	if len(props) == 0 {
		return "", nil
	}
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	for _, k := range slices.Sorted(maps.Keys(props)) {
		v := strings.TrimSpace(props[k])
		if k == "" || v == "" {
			continue
		}
		valNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
		if rule, ok := rules.propertyRule(nil, notePath, normalizeKey(k)); ok {
			if err := valNode.Encode(rule.scaffoldValue(v)); err != nil {
				return "", err
			}
		}
		if strings.HasPrefix(v, "[[") {
			valNode.Style = yaml.DoubleQuotedStyle
		}
		mapping.Content = append(mapping.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
			valNode,
		)
	}
	if len(mapping.Content) == 0 {
		return "", nil
	}
	raw, err := yaml.Marshal(mapping)
	if err != nil {
		return "", err
	}
	return "---\n" + string(raw) + "---\n\n", nil
}

func appendBody(content, body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return content
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if !strings.HasSuffix(content, "\n\n") {
		content += "\n"
	}
	return content + trimmed + "\n"
}

// An outgoing link changes two files. Check the proposed pair together, then
// guard the source replacement and roll it back if exclusive creation fails.
func (s *Store) CreateCanvasNote(ctx context.Context, root string, req CanvasNoteRequest) (EditResult, error) {
	if err := validateNotePath(req.Path); err != nil {
		return EditResult{}, err
	}
	template := ScaffoldRequest{Path: req.Path, Entity: normalizeKey(req.Entity), Properties: maps.Clone(req.Properties)}
	content := "# " + stem(path.Base(req.Path)) + "\n\n"
	if req.Source == "" && req.Relation == "" {
		if template.Entity != "" {
			return s.scaffoldWithBody(ctx, root, template, req.Body)
		}
		if len(template.Properties) != 0 {
			dir, rules, err := openVault(root)
			if err != nil {
				return EditResult{}, err
			}
			defer dir.Close()
			fm, err := rules.renderFrontmatter(req.Path, template.Properties)
			if err != nil {
				return EditResult{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
			}
			content = fm + content
		}
		content = appendBody(content, req.Body)
		return s.CreateNote(ctx, root, CreateRequest{Path: req.Path, Content: &content})
	}
	rel := normalizeKey(req.Relation)
	if validateNotePath(req.Source) != nil || !fieldName.MatchString(rel) || strings.ContainsAny(req.Source+req.Path, "[]|#\r\n") {
		return EditResult{}, ErrInvalidEdit
	}
	hash, err := validateNoteHash(req.ExpectedHash)
	if err != nil {
		return EditResult{}, err
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Close()
	if rules.IsIgnored(req.Source) || rules.IsIgnored(req.Path) {
		return EditResult{}, ErrInvalidEdit
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return EditResult{}, err
	}
	defer tx.Rollback()
	if _, err := dbsql.New(tx).RequirePath(ctx, req.Source); err != nil {
		return EditResult{}, err
	}
	if err := requireUnused(dir, req.Path); err != nil {
		return EditResult{}, err
	}
	raw, _, err := readEditableNote(dir, req.Source, hash, nil)
	if err != nil {
		return EditResult{}, err
	}

	from, to := req.Source, req.Path
	if req.Reverse {
		from, to = to, from
	}
	link := "[[/" + to + "]]"
	if req.Reverse && rel != relationLinksTo {
		if template.Properties == nil {
			template.Properties = map[string]string{}
		}
		if _, ok := template.Properties[rel]; ok {
			return EditResult{}, fmt.Errorf("%w: 重复的关联属性 %s", ErrInvalidEdit, rel)
		}
		template.Properties[rel] = link
	}
	if template.Entity != "" {
		content, err = rules.scaffoldContent(template)
		if err != nil {
			return EditResult{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
		}
	} else if len(template.Properties) > 0 {
		fm, err := rules.renderFrontmatter(req.Path, template.Properties)
		if err != nil {
			return EditResult{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
		}
		content = fm + content
	}
	content = appendBody(content, req.Body)
	source := string(raw)
	changes := map[string]string{}
	if !req.Reverse {
		// Inline properties leave existing YAML, including lists, comments
		// and unrelated fields, byte-for-byte intact.
		if rel != relationLinksTo {
			link = rel + ":: " + link
		}
		source = appendLink(source, link)
		changes[from] = source
	} else if rel == relationLinksTo {
		content = appendLink(content, link)
	}

	notes := map[string]parsed{}
	if rules.Lint.Enforce || template.Entity != "" {
		notes, err = readVaultNotes(ctx, dir, rules)
		if err != nil {
			return EditResult{}, err
		}
	}
	notes[req.Source] = rules.parseNote(req.Source, []byte(source), false)
	notes[req.Path] = rules.parseNote(req.Path, []byte(content), false)
	linkIndex := slices.IndexFunc(notes[from].note.Links, func(l Link) bool {
		return l.Relation == rel && l.Raw == "/"+to && l.Kind != "outline"
	})
	if linkIndex < 0 {
		return EditResult{}, fmt.Errorf("%w: 无法解析关联，请检查关系名、属性类型和 Markdown 分隔符", ErrInvalidEdit)
	}
	if r, ok := rules.relations[rel]; ok && (!allowsEntity(r.From, notes[from].note.Entity) || !allowsEntity(r.To, notes[to].note.Entity)) {
		return EditResult{}, fmt.Errorf("%w: %s 不支持此实体类型或方向", ErrInvalidEdit, rel)
	}
	if rules.Lint.Enforce || template.Entity != "" {
		issues, err := rules.lintNotes(ctx, notes)
		if err != nil {
			return EditResult{}, err
		}
		if !rules.Lint.Enforce {
			// Like Scaffold, validate the new template. Only the generated
			// custom relation may be undeclared, and it remains visible in lint.
			line := notes[from].note.Links[linkIndex].line
			issues = slices.DeleteFunc(issues, func(i LintIssue) bool {
				return i.Path != req.Path || (req.Reverse && i.Code == "unknown_key" && !rules.allowedKeys[rel] && i.Line == line)
			})
		}
		if err := lintErrors(issues); err != nil {
			return EditResult{}, err
		}
	}
	original := map[string]parsed{req.Source: {note: Note{Content: string(raw)}}}
	var result EditResult
	err = publishChanges(ctx, dir, original, changes, func() error {
		if req.Reverse {
			if _, _, err := readEditableNote(dir, req.Source, hash, nil); err != nil {
				return err
			}
		}
		var err error
		result, err = s.publishNote(ctx, dir, req.Path, content, true)
		return err
	})
	return result, err
}

func appendLink(content, link string) string {
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	if content != "" && !strings.HasSuffix(content, eol) {
		content += eol
	}
	if content != "" && !strings.HasSuffix(content, eol+eol) {
		content += eol
	}
	return content + link + eol
}
