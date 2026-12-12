package index

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"go.abhg.dev/goldmark/wikilink"
	"gopkg.in/yaml.v3"
)

type Node struct {
	Path   string `json:"path"`
	Title  string `json:"title"`
	Entity string `json:"entity,omitempty"`
	Status string `json:"status,omitempty"`
}
type Edge struct {
	IsHierarchy bool   `json:"is_hierarchy"`
	Source      string `json:"source"`
	Target      string `json:"target"`
	Relation    string `json:"relation"`
	Hierarchy   string `json:"hierarchy,omitempty"`
	TreeScope   string `json:"tree_scope,omitempty"`
}
type Graph struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}
type Heading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line"`
}
type Link struct {
	Origin         string `json:"origin"`
	Source         string `json:"source,omitempty"`
	RawSource      string `json:"raw_source,omitempty"`
	IsHierarchy    bool   `json:"is_hierarchy"`
	Snippet        string `json:"snippet,omitempty"`
	Kind           string `json:"kind"`
	Relation       string `json:"relation"`
	Hierarchy      string `json:"hierarchy,omitempty"`
	TreeScope      string `json:"tree_scope,omitempty"`
	Label          string `json:"label"`
	Raw            string `json:"raw"`
	Fragment       string `json:"fragment"`
	Target         string `json:"target,omitempty"`
	Status         string `json:"status"`
	FragmentStatus string `json:"fragmentStatus,omitempty"`
	TargetLine     int    `json:"targetLine,omitempty"`
	line           int
}
type Note struct {
	Aliases     []string       `json:"aliases,omitempty"`
	Properties  map[string]any `json:"properties,omitempty"`
	Tags        []string       `json:"tags"`
	Path        string         `json:"path"`
	Title       string         `json:"title"`
	Entity      string         `json:"entity"`
	Content     string         `json:"content"`
	ContentHash string         `json:"content_hash"`
	Headings    []Heading      `json:"headings"`
	Links       []Link         `json:"links"`
}
type Hit struct {
	Score   float64 `json:"score"`
	Line    int     `json:"line,omitempty"`
	Path    string  `json:"path"`
	Title   string  `json:"title"`
	Snippet string  `json:"snippet"`
}
type chunk struct{ heading, content string }
type parsed struct {
	note             Note
	chunks           []chunk
	fields           []noteField
	propertyIssues   []LintIssue
	frontmatterIssue *LintIssue
	entityRule       *EntityRule
	protectedMarkers map[string]int
}

type noteField struct {
	key   string
	line  int
	value *yaml.Node // nil for an inline field
}

var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM, &wikilink.Extender{}))
var externalURL = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9+.-]*:")

func digest(src []byte) string {
	h := sha256.Sum256(src)
	return hex.EncodeToString(h[:])
}

// An optional delimited header does not participate in Markdown prose. Its
// syntax and fields impose no constraints on indexing or the note's identity.
var metadataKey = regexp.MustCompile("^[^][{}#:/]+:(?:\\s|$)")
var yamlErrorLine = regexp.MustCompile(`line (\d+)`)

func frontmatter(raw string) (header string, body int) {
	start := len(raw) - len(strings.TrimPrefix(raw, "\uFEFF"))
	lines := raw[start:]
	first, rest, found := strings.Cut(lines, "\n")
	if !found || strings.TrimRight(first, " \t\r") != "---" {
		return "", start
	}
	headerStart := start + len(first) + 1
	offset := headerStart
	metadata, prose := false, false
	for len(rest) > 0 {
		lineStart := offset
		line, next, hasNL := strings.Cut(rest, "\n")
		offset += len(line)
		if hasNL {
			offset++
		}
		if delimiter := strings.TrimRight(line, " \t\r"); delimiter == "---" || delimiter == "..." {
			if metadata && !prose {
				return raw[headerStart:lineStart], offset
			}
			candidate := raw[headerStart:lineStart]
			if strings.HasPrefix(strings.TrimSpace(candidate), "{") {
				return candidate, offset
			}
			return "", start
		}
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && line[0] != ' ' && line[0] != '\t' && !strings.HasPrefix(trimmed, "#") {
			if metadataKey.MatchString(trimmed) {
				metadata = true
			} else if !strings.HasPrefix(trimmed, "- ") {
				prose = true
			}
		}
		rest = next
	}
	return "", start
}

// Property links are explicit wikilinks in a scalar or list of scalar values.
// Free text, nested mappings and malformed YAML remain valid note content.
func (s *Schema) metadata(name, content string) (parsed, int) {
	return s.metadataWithTags(name, content, []string{})
}

func (s *Schema) metadataWithTags(name, content string, tags []string) (parsed, int) {
	header, base := frontmatter(content)
	p := parsed{note: Note{Path: name, Content: content, Aliases: []string{}, Tags: tags, Headings: []Heading{}, Links: []Link{}}}
	n := &p.note
	props := map[string]string{}
	var doc yaml.Node
	if header != "" {
		err := yaml.Unmarshal([]byte(header), &doc)
		if err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
			p.frontmatterIssue = &LintIssue{Path: name, Line: 2, Code: "frontmatter", Message: "frontmatter must be a valid YAML mapping"}
			if err != nil {
				p.frontmatterIssue.Message += ": " + err.Error()
				if match := yamlErrorLine.FindStringSubmatch(err.Error()); match != nil {
					if line, err := strconv.Atoi(match[1]); err == nil {
						p.frontmatterIssue.Line = line + 1
					}
				}
			}
		} else {
			fields := doc.Content[0].Content
			for i := 0; i < len(fields); i += 2 {
				k, v := fields[i], fields[i+1]
				if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
					p.frontmatterIssue = &LintIssue{Path: name, Line: k.Line + 1, Code: "frontmatter", Message: "frontmatter keys must be strings"}
					continue
				}
				key := normalizeKey(k.Value)
				p.fields = append(p.fields, noteField{key: k.Value, line: k.Line + 1, value: v})
				if v.Kind == yaml.ScalarNode {
					props[key] = v.Value
				}
				if s.hasTypedProperty(key) {
					continue
				}
				values := []*yaml.Node{v}
				if v.Kind == yaml.SequenceNode {
					values = v.Content
				}
				for _, item := range values {
					if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
						continue
					}
					if key == "aliases" || key == "alias" {
						if a := strings.TrimSpace(item.Value); a != "" && !slices.Contains(n.Aliases, a) {
							n.Aliases = append(n.Aliases, a)
						}
						continue
					}
					if key == "tags" {
						for _, tag := range strings.FieldsFunc(item.Value, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
							tag = strings.TrimPrefix(tag, "#")
							if tag != "" && !slices.Contains(n.Tags, tag) {
								n.Tags = append(n.Tags, tag)
							}
						}
						continue
					}
					if key == "" || key == "tree_scope" {
						continue
					}
					rel, hier := s.ResolveRelation(key)
					appendProperty(n, k.Value, rel, hier, item.Value, item.Line+1)
				}
			}
			for i := range n.Links {
				n.Links[i].TreeScope = s.propertyScope(n.Links[i].Relation, props["tree_scope"])
			}
		}
	}
	p.entityRule = s.matchEntity(name, path.Base(name), props, n.Tags)
	n.Entity = "note"
	if p.entityRule != nil {
		n.Entity = p.entityRule.Entity
	}
	s.evalTypedProperties(&p)
	return p, base
}

func (s *Schema) evalTypedProperties(p *parsed) {
	p.propertyIssues = nil
	p.note.Properties = nil
	for _, field := range p.fields {
		if field.value == nil {
			continue
		}
		key := normalizeKey(field.key)
		rule, ok := s.propertyRule(p.entityRule, p.note.Path, key)
		if !ok {
			continue
		}
		value, err := rule.fromYAML(field.value)
		if err != nil {
			msg := fmt.Sprintf("property %q: %v", key, err)
			if p.entityRule != nil {
				if _, scoped := p.entityRule.Properties[key]; scoped {
					msg = fmt.Sprintf("property %q (entity %q): %v", key, p.entityRule.Entity, err)
				}
			}
			p.propertyIssues = append(p.propertyIssues, LintIssue{
				Path: p.note.Path, Line: field.line, Code: "property_value", Message: msg,
			})
		} else {
			if p.note.Properties == nil {
				p.note.Properties = make(map[string]any)
			}
			p.note.Properties[key] = value
		}
	}
}
func appendProperty(n *Note, key, relation string, hierarchy bool, value string, line int) {
	v := strings.TrimSpace(value)
	v, open := strings.CutPrefix(v, "[[")
	v, close := strings.CutSuffix(v, "]]")
	if !open || !close || strings.ContainsAny(v, "[]\r\n") {
		return
	}
	raw, label, hasLabel := strings.Cut(v, "|")
	raw = strings.TrimSpace(raw)
	if raw == "" || !internal(raw) {
		return
	}
	if !hasLabel {
		label = raw
	}
	n.Links = append(n.Links, Link{Origin: n.Path, Source: n.Path, Kind: "property", IsHierarchy: hierarchy, Snippet: shortSnippet(key + ": " + value), Relation: relation, Raw: raw, Label: strings.TrimSpace(label), Fragment: linkFragment(raw), line: line})
}

func linkFragment(raw string) string {
	_, frag, _ := strings.Cut(raw, "#")
	if decoded, err := url.PathUnescape(frag); err == nil {
		return decoded
	}
	return frag
}
func inlineText(node ast.Node, src []byte) string {
	return strings.TrimSpace(html.UnescapeString(string(util.UnescapePunctuations(node.Text(src)))))
}
func markdownPath(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}
func stem(name string) string {
	if markdownPath(name) {
		return strings.TrimSuffix(name, path.Ext(name))
	}
	return name
}
func internal(raw string) bool {
	target, _, _ := strings.Cut(strings.TrimSpace(raw), "#")
	if strings.HasPrefix(target, "//") || strings.HasPrefix(target, `\\`) || externalURL.MatchString(target) {
		return false
	}
	return true
}
func appendChunks(dst []chunk, heading string, source []byte) []chunk {
	// Split long sections on a nearby whitespace boundary; a long unbroken
	// CJK paragraph still has a bounded size and is never sliced inside UTF-8.
	runes := []rune(strings.TrimSpace(string(source)))
	const maxRunes = 600
	for len(runes) > 0 {
		end := min(len(runes), maxRunes)
		if end < len(runes) {
			for i := end - 1; i >= maxRunes*2/3; i-- {
				if unicode.IsSpace(runes[i]) || strings.ContainsRune("。！？", runes[i]) {
					end = i + 1
					break
				}
			}
		}
		if content := strings.TrimSpace(string(runes[:end])); content != "" {
			dst = append(dst, chunk{heading, content})
		}
		runes = runes[end:]
	}
	return dst
}
func (rules *Schema) Parse(name string, raw []byte) parsed {
	return rules.parseNote(name, raw, true)
}

var bodyTag = regexp.MustCompile(`(?:^|[\s(（])#([\pL\pN_/-]+)`)

func (rules *Schema) parseNote(name string, raw []byte, buildChunks bool) parsed {
	result, base := rules.metadata(name, string(raw))
	lineBase := bytes.Count(raw[:base], []byte{'\n'})
	if lineBase == 0 && bytes.IndexByte(raw, '\n') >= 0 && unclosedFrontmatter(raw) {
		result.frontmatterIssue = &LintIssue{Path: name, Line: 1, Code: "frontmatter", Message: "invalid or unclosed YAML frontmatter. Close the mapping with --- on its own line."}
	}
	src := raw[base:]
	doc := markdown.Parser().Parse(text.NewReader(src))
	// Tag-based entities affect both outline parsing and protected markers.
	// Classify before visiting declarations, skipping code and link labels.
	if bytes.Contains(src, []byte("#")) {
		ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
			if !enter {
				return ast.WalkContinue, nil
			}
			switch x := n.(type) {
			case *ast.CodeBlock, *ast.CodeSpan, *ast.FencedCodeBlock, *ast.Image, *ast.AutoLink, *ast.Link, *wikilink.Node, *ast.RawHTML, *ast.HTMLBlock:
				return ast.WalkSkipChildren, nil
			case *ast.Text:
				for _, match := range bodyTag.FindAllSubmatch(x.Segment.Value(src), -1) {
					tag := string(match[1])
					if strings.IndexFunc(tag, func(r rune) bool { return !unicode.IsNumber(r) }) >= 0 && !slices.Contains(result.note.Tags, tag) {
						result.note.Tags = append(result.note.Tags, tag)
					}
				}
			}
			return ast.WalkContinue, nil
		})
		if len(result.note.Tags) > 0 && len(rules.Entities) > 0 {
			props := map[string]string{}
			for _, f := range result.fields {
				if f.value != nil && f.value.Kind == yaml.ScalarNode {
					props[normalizeKey(f.key)] = f.value.Value
				}
			}
			prevRule := result.entityRule
			result.entityRule = rules.matchEntity(name, path.Base(name), props, result.note.Tags)
			if result.entityRule != nil {
				result.note.Entity = result.entityRule.Entity
			}
			if result.entityRule != prevRule {
				rules.evalTypedProperties(&result)
			}
		}
	}
	starts := lineStarts(src)
	inlineFields := make(map[int]string)
	treeScope := ""
	for _, field := range result.fields {
		if normalizeKey(field.key) == "tree_scope" && field.value.Kind == yaml.ScalarNode {
			treeScope = field.value.Value
		}
	}
	section, heading := 0, ""
	outlineNames := rules.outlineNames(result.note.Entity)
	itemRefs := make(map[*ast.ListItem]string)
	if result.entityRule != nil && len(result.entityRule.ProtectedBlocks) > 0 {
		result.protectedMarkers = make(map[string]int)
	}
	ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		var link Link
		switch x := n.(type) {
		case *ast.CodeBlock, *ast.CodeSpan, *ast.FencedCodeBlock, *ast.Image, *ast.AutoLink, *ast.RawHTML:
			return ast.WalkSkipChildren, nil
		case *ast.HTMLBlock:
			if result.protectedMarkers != nil && x.HTMLBlockType == ast.HTMLBlockType2 && x.Lines().Len() == 1 && x.Parent() == doc {
				segment := x.Lines().At(0)
				marker := strings.TrimRight(string(segment.Value(src)), "\r\n")
				if strings.HasPrefix(marker, "<!-- leaf:") || strings.HasPrefix(marker, "<!-- /leaf:") {
					result.protectedMarkers[marker]++
				}
			}
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			field, ok := inlineField(x, src, starts)
			if ok {
				inlineFields[field.line] = field.key
				field.line += lineBase
				result.fields = append(result.fields, field)
			}
			return ast.WalkContinue, nil
		case *ast.Heading:
			name := inlineText(x, src)
			pos := max(0, x.Pos())
			line := sort.SearchInts(starts, pos+1) - 1
			result.note.Headings = append(result.note.Headings, Heading{Level: x.Level, Text: name, Line: lineBase + line + 1})
			if x.Level == 1 && result.note.Title == "" {
				result.note.Title = name
			}
			if buildChunks {
				result.chunks = appendChunks(result.chunks, heading, src[section:starts[line]])
			}
			last := line
			if rows := x.Lines(); rows.Len() > 0 && rows.At(0).Start == pos {
				// A setext heading includes its underline after the last line of text.
				last = sort.SearchInts(starts, rows.At(rows.Len()-1).Start+1)
			}
			section = len(src)
			if last+1 < len(starts) {
				section = starts[last+1]
			}
			heading = name
			return ast.WalkContinue, nil
		case *ast.Link:
			link.Kind = "markdown"
			link.Raw = string(util.ResolveNumericReferences(util.ResolveEntityNames(util.UnescapePunctuations(x.Destination))))
		case *wikilink.Node:
			link.Kind = "wikilink"
			link.Raw = string(x.Target)
			if x.Fragment != nil {
				link.Raw += "#" + string(x.Fragment)
			}
			// GFM tables escape wikilink alias separators as \|, leaving a trailing \.
			link.Raw = strings.TrimSuffix(link.Raw, "\\")
			if x.Embed {
				link.Kind = "embed"
			}
		default:
			return ast.WalkContinue, nil
		}
		if internal(link.Raw) && link.Raw != "" {
			link.Origin, link.Source = name, name
			block, item := linkContext(n)
			link.Snippet = declarationSnippet(block, n, src)
			link.Label = inlineText(n, src)
			link.Relation = relationLinksTo
			link.Fragment = linkFragment(link.Raw)
			pos := n.Pos()
			if child := n.FirstChild(); pos < 0 && child != nil {
				pos = child.Pos()
			}
			if pos < 0 && block != nil && block.Lines().Len() > 0 {
				pos = block.Lines().At(0).Start
			}
			line := max(1, sort.SearchInts(starts, pos+1))
			link.line = line + lineBase
			if key := inlineFields[line]; key != "" && link.Kind == "wikilink" {
				if !rules.hasTypedProperty(normalizeKey(key)) {
					link.Kind = "property"
					link.Relation, link.IsHierarchy = rules.ResolveRelation(key)
					link.TreeScope = rules.propertyScope(link.Relation, treeScope)
				}
			}
			result.note.Links = append(result.note.Links, link)
			if len(outlineNames) > 0 && item != nil && itemRefs[item] == "" && link.Kind != "property" {
				ref := link.Raw
				if link.Kind == "markdown" {
					dest, frag, hasFrag := strings.Cut(ref, "#")
					dest, _, _ = strings.Cut(dest, "?")
					if decoded, err := url.PathUnescape(dest); err == nil {
						dest = decoded
					}
					if dest == "" {
						dest = "/" + name
					} else if !strings.HasPrefix(dest, "/") {
						dest = "/" + path.Join(path.Dir(name), dest)
					}
					ref = dest
					if hasFrag {
						ref += "#" + frag
					}
				}
				itemRefs[item] = ref
				for parent := item.Parent(); parent != nil; parent = parent.Parent() {
					if ancestor, ok := parent.(*ast.ListItem); ok && itemRefs[ancestor] != "" {
						target := itemRefs[ancestor]
						outline := Link{
							Origin: name, Kind: "outline", RawSource: ref, Raw: target, Fragment: linkFragment(target), Relation: relationParent,
							TreeScope: "moc:" + name, IsHierarchy: true, Label: link.Label, Snippet: link.Snippet, line: link.line,
						}
						for _, hierarchy := range outlineNames {
							outline.Hierarchy = hierarchy
							result.note.Links = append(result.note.Links, outline)
						}
						break
					}
				}
			}
		}
		return ast.WalkSkipChildren, nil
	})
	if buildChunks {
		result.chunks = appendChunks(result.chunks, heading, src[section:])
	}
	if result.note.Title == "" {
		result.note.Title = stem(path.Base(name))
	}
	if buildChunks && len(result.chunks) == 0 && len(result.note.Headings) > 0 {
		result.chunks = []chunk{{"", result.note.Title}}
	}
	return result
}

var fieldName = regexp.MustCompile(`^[\pL\pN_][\pL\pN_-]*$`)
var inlineProperty = regexp.MustCompile(`^(\[?)([\pL\pN_][\pL\pN_-]*)[ \t]*::(?:[ \t]|$)`)

func lineStarts(raw []byte) []int {
	starts := []int{0}
	for i, b := range raw {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func inlineField(node *ast.Text, src []byte, starts []int) (noteField, bool) {
	block := node.Parent()
	switch block.(type) {
	case *ast.Paragraph, *ast.TextBlock:
	default:
		return noteField{}, false
	}
	pos := node.Segment.Start
	rows := block.Lines()
	// Text inside a code span, label or emphasis has a different parent.
	i := sort.Search(rows.Len(), func(i int) bool { return rows.At(i).Start >= pos })
	if i >= rows.Len() || rows.At(i).Start != pos {
		return noteField{}, false
	}
	segment := rows.At(i)
	row := bytes.TrimRight(segment.Value(src), " \t\r\n")
	parts := inlineProperty.FindSubmatchIndex(row)
	if parts == nil || parts[2] != parts[3] && !bytes.HasSuffix(row, []byte("]")) {
		return noteField{}, false
	}
	return noteField{key: string(row[parts[4]:parts[5]]), line: sort.SearchInts(starts, pos+1)}, true
}

// Tight lists use TextBlock in Goldmark; loose lists use Paragraph.
func linkContext(n ast.Node) (block ast.Node, item *ast.ListItem) {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch x := p.(type) {
		case *ast.ListItem:
			if block == nil {
				block = p
			}
			return block, x
		case *ast.Paragraph, *ast.TextBlock, *ast.Blockquote, *ast.Heading:
			if block == nil {
				block = p
			}
		}
	}
	return block, nil
}
func shortSnippet(s string) string {
	if len(s) > 1024 {
		s = s[:1024]
	}
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) > 220 {
		s = string([]rune(s)[:220])
	}
	return strings.Join(strings.Fields(s), " ")
}

func declarationSnippet(block, link ast.Node, src []byte) string {
	if block == nil || block.Lines().Len() == 0 {
		return ""
	}
	lines := block.Lines()
	lo, hi := lines.At(0).Start, lines.At(lines.Len()-1).Stop
	pos := link.Pos()
	if child := link.FirstChild(); child != nil && pos < lo {
		pos = child.Pos()
	}
	if pos < lo || pos >= hi {
		pos = lo
	}
	// Keep the text around this occurrence even in a long paragraph with
	// several different links. Start on a rune boundary.
	start := pos
	for i := 0; i < 70 && start > lo; i++ {
		_, size := utf8.DecodeLastRune(src[lo:start])
		start -= size
	}
	return shortSnippet(string(src[start:min(hi, start+1024)]))
}
