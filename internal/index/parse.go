package index

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"go.abhg.dev/goldmark/wikilink"
	"gopkg.in/yaml.v3"
	"html"
	"math"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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
type fmPropItem struct {
	rawKey, normKey, val string
	line                 int
}
type parsed struct {
	note             Note
	chunks           []chunk
	fields           []noteField
	fmProps          []fmPropItem
	treeScope        string
	propertyIssues   []LintIssue
	frontmatterIssue *LintIssue
	entityRule       *EntityRule
	protectedMarkers map[string]int
}
type noteField struct {
	key       string
	line      int
	col       int
	value     *yaml.Node
	hasTarget bool // Set only for a wikilink inside this inline declaration.
}
type inlineSpan struct {
	field      int
	start, end int
}

var (
	markdown       = goldmark.New(goldmark.WithExtensions(extension.GFM, &wikilink.Extender{}))
	externalURL    = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9+.-]*:")
	metadataKey    = regexp.MustCompile(`^(?:[^][{}#:/'"\s][^][{}#:/]*|'(?:''|[^'\r\n])+'|"(?:\\.|[^"\\\r\n])+")\s*:(?:\s|$)`)
	yamlErrorLine  = regexp.MustCompile(`line (\d+)`)
	bodyTag        = regexp.MustCompile(`(?:^|[\s(（])#([\pL\pN_/-]+)`)
	fieldName      = regexp.MustCompile(`^[\pL\pN_][\pL\pN_-]*$`)
	inlineProperty = regexp.MustCompile(`^(\[?)([\pL\pN_][\pL\pN_-]*)[ \t]*::(?:[ \t]|$)`)
)

func digest(src []byte) string {
	h := sha256.Sum256(src)
	return hex.EncodeToString(h[:])
}
func frontmatter(raw string) (header string, body int) {
	start := len(raw) - len(strings.TrimPrefix(raw, "\uFEFF"))
	first, rest, found := strings.Cut(raw[start:], "\n")
	if !found || strings.TrimRight(first, " \t\r") != "---" {
		return "", start
	}
	headerStart := start + len(first) + 1
	offset := headerStart
	metadata, prose, commentOrHeading := false, false, false
	for len(rest) > 0 {
		lineStart := offset
		line, next, hasNL := strings.Cut(rest, "\n")
		offset += len(line)
		if hasNL {
			offset++
		}
		if delim := strings.TrimRight(line, " \t\r"); delim == "---" || delim == "..." {
			if metadata && !prose {
				return raw[headerStart:lineStart], offset
			}
			cand := strings.TrimSpace(raw[headerStart:lineStart])
			if cand == "" && !commentOrHeading && !prose {
				return "", offset
			}
			if strings.HasPrefix(cand, "{") {
				return raw[headerStart:lineStart], offset
			}
			return "", start
		}
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			if strings.HasPrefix(trimmed, "#") {
				commentOrHeading = true
			} else if line[0] != ' ' && line[0] != '\t' {
				if metadataKey.MatchString(trimmed) {
					metadata = true
				} else if !strings.HasPrefix(trimmed, "- ") {
					prose = true
				}
			}
		}
		rest = next
	}
	return "", start
}
func (s *Schema) metadata(name, content string) (parsed, int) {
	return s.metadataWithTags(name, content, []string{})
}
func (s *Schema) metadataWithTags(name, content string, tags []string) (parsed, int) {
	p, base := s.parseFrontmatter(name, content, tags)
	s.finalizeFrontmatter(&p)
	return p, base
}
func (s *Schema) parseFrontmatter(name, content string, tags []string) (parsed, int) {
	header, base := frontmatter(content)
	p := parsed{note: Note{Path: name, Content: content, Aliases: []string{}, Tags: tags, Headings: []Heading{}, Links: []Link{}}}
	n := &p.note
	props := map[string]string{}
	if header != "" {
		var doc yaml.Node
		err := yaml.Unmarshal([]byte(header), &doc)
		if err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
			p.frontmatterIssue = &LintIssue{Path: name, Line: 2, Code: "frontmatter", Message: "frontmatter must be a valid YAML mapping"}
			if err != nil {
				p.frontmatterIssue.Message += ": " + err.Error()
				if m := yamlErrorLine.FindStringSubmatch(err.Error()); m != nil {
					if ln, err := strconv.Atoi(m[1]); err == nil {
						p.frontmatterIssue.Line = ln + 1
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
				p.fields = append(p.fields, noteField{key: k.Value, line: k.Line + 1, col: v.Column, value: v})
				if v.Kind == yaml.ScalarNode {
					props[key] = v.Value
					if key == "tree_scope" {
						p.treeScope = v.Value
					}
				}
				values := []*yaml.Node{v}
				if v.Kind == yaml.SequenceNode {
					values = v.Content
				}
				for _, item := range values {
					if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
						continue
					}
					switch key {
					case "aliases", "alias":
						if _, hasProp := s.Properties[key]; !hasProp {
							if a := strings.TrimSpace(item.Value); a != "" && !slices.Contains(n.Aliases, a) {
								n.Aliases = append(n.Aliases, a)
							}
						}
					case "tags":
						for _, tag := range strings.FieldsFunc(item.Value, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
							if tag = strings.TrimPrefix(tag, "#"); tag != "" && !slices.Contains(n.Tags, tag) {
								n.Tags = append(n.Tags, tag)
							}
						}
					case "", "tree_scope":
					default:
						p.fmProps = append(p.fmProps, fmPropItem{rawKey: k.Value, normKey: key, val: item.Value, line: item.Line + 1})
					}
				}
			}
		}
	}
	p.entityRule = s.matchEntity(name, path.Base(name), props, n.Tags)
	n.Entity = "note"
	if p.entityRule != nil {
		n.Entity = p.entityRule.Entity
	}
	return p, base
}
func (s *Schema) finalizeFrontmatter(p *parsed) {
	n := &p.note
	for _, fp := range p.fmProps {
		if _, hasProp := s.propertyRule(p.entityRule, n.Path, fp.normKey); hasProp {
			continue
		}
		rel, hier := s.ResolveRelation(fp.normKey)
		appendProperty(n, fp.rawKey, rel, hier, s.propertyScope(rel, p.treeScope), fp.val, fp.line)
	}
	p.fmProps = nil
	s.evalTypedProperties(p)
}
func yamlNodeActual(node *yaml.Node) any {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.ScalarNode {
		var v any
		if err := node.Decode(&v); err == nil {
			// JSON has no representation for YAML's non-finite numbers.
			if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
				return node.Value
			}
			return v
		}
		return node.Value
	}
	return node.ShortTag()
}
func (s *Schema) evalTypedProperties(p *parsed) {
	p.propertyIssues = nil
	p.note.Properties = nil
	for _, field := range p.fields {
		if field.value == nil {
			continue
		}
		key := normalizeKey(field.key)
		rule, src, ok := s.propertyRuleWithSource(p.entityRule, p.note.Path, key)
		if !ok {
			continue
		}
		val, err := rule.fromYAML(field.value)
		if err != nil {
			msg := fmt.Sprintf("property %q: %v", key, err)
			if p.entityRule != nil {
				if _, scoped := p.entityRule.Properties[key]; scoped {
					msg = fmt.Sprintf("property %q (entity %q): %v", key, p.entityRule.Entity, err)
				}
			}
			actual := yamlNodeActual(field.value)
			p.propertyIssues = append(p.propertyIssues, LintIssue{
				Path:        p.note.Path,
				Line:        field.line,
				Column:      field.col,
				Code:        "property_value",
				Severity:    "error",
				Message:     msg,
				Field:       key,
				Actual:      actual,
				Expected:    rule.expectedSpec(),
				Suggestions: rule.suggestionsFor(key, actual),
				RuleSource:  src,
			})
		} else {
			if p.note.Properties == nil {
				p.note.Properties = make(map[string]any)
			}
			p.note.Properties[key] = val
		}
	}
}
func appendProperty(n *Note, key, relation string, hierarchy bool, treeScope, value string, line int) {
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
	n.Links = append(n.Links, Link{Origin: n.Path, Source: n.Path, Kind: "property", IsHierarchy: hierarchy, TreeScope: treeScope,
		Snippet: shortSnippet(key + ": " + value), Relation: relation, Raw: raw, Label: strings.TrimSpace(label),
		Fragment: linkFragment(raw), line: line})
}
func parseLinkTarget(raw string, md bool) (target string, ok bool) {
	target, _, _ = strings.Cut(strings.TrimSpace(raw), "#")
	if md {
		target, _, _ = strings.Cut(target, "?")
		decoded, err := url.PathUnescape(target)
		if err != nil {
			return "", false
		}
		target = decoded
	}
	return strings.TrimSpace(strings.ReplaceAll(target, "\\", "/")), true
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
	return !strings.HasPrefix(target, "//") && !strings.HasPrefix(target, `\\`) && !externalURL.MatchString(target)
}
func appendChunks(dst []chunk, heading string, source []byte) []chunk {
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
		if c := strings.TrimSpace(string(runes[:end])); c != "" {
			dst = append(dst, chunk{heading, c})
		}
		runes = runes[end:]
	}
	return dst
}
func (rules *Schema) Parse(name string, raw []byte) parsed {
	return rules.parseNote(name, raw, true)
}
func extractBodyTags(seg []byte, tags *[]string) {
	if bytes.IndexByte(seg, '#') < 0 {
		return
	}
	for _, m := range bodyTag.FindAllSubmatch(seg, -1) {
		tag := string(m[1])
		if strings.IndexFunc(tag, func(r rune) bool { return !unicode.IsNumber(r) }) >= 0 && !slices.Contains(*tags, tag) {
			*tags = append(*tags, tag)
		}
	}
}
func wikilinkOffset(x *wikilink.Node, src []byte) int {
	if at := sourceOffset(src, x.Target); at >= 0 {
		if start := bytes.LastIndex(src[:at], []byte("[[")); start >= 0 {
			return start
		}
		return at
	}
	if at := sourceOffset(src, x.Fragment); at >= 0 {
		if start := bytes.LastIndex(src[:at], []byte("[[")); start >= 0 {
			return start
		}
	}
	first := -1
	_ = ast.Walk(x, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if enter && first < 0 {
			if t, ok := n.(*ast.Text); ok {
				first = t.Segment.Start
				return ast.WalkStop, nil
			}
		}
		return ast.WalkContinue, nil
	})
	if first >= 0 {
		return bytes.LastIndex(src[:first], []byte("[["))
	}
	return -1
}
func (rules *Schema) parseNote(name string, raw []byte, buildChunks bool) parsed {
	result, base := rules.parseFrontmatter(name, string(raw), []string{})
	lineBase := bytes.Count(raw[:base], []byte{'\n'})
	if lineBase == 0 && bytes.IndexByte(raw, '\n') >= 0 && unclosedFrontmatter(raw) {
		result.frontmatterIssue = &LintIssue{Path: name, Line: 1, Code: "frontmatter", Message: "invalid or unclosed YAML frontmatter. Close the mapping with --- on its own line."}
	}
	src := raw[base:]
	doc := markdown.Parser().Parse(text.NewReader(src))
	hasHash := bytes.IndexByte(src, '#') >= 0
	if hasHash && rules.hasTagEntity {
		_ = ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
			if !enter {
				return ast.WalkContinue, nil
			}
			switch x := n.(type) {
			case *ast.CodeBlock, *ast.CodeSpan, *ast.FencedCodeBlock, *ast.Image, *ast.AutoLink, *ast.Link, *wikilink.Node, *ast.RawHTML, *ast.HTMLBlock:
				return ast.WalkSkipChildren, nil
			case *ast.Text:
				extractBodyTags(x.Segment.Value(src), &result.note.Tags)
			}
			return ast.WalkContinue, nil
		})
		if len(result.note.Tags) > 0 {
			props := map[string]string{}
			for _, f := range result.fields {
				if f.value != nil && f.value.Kind == yaml.ScalarNode {
					props[normalizeKey(f.key)] = f.value.Value
				}
			}
			result.entityRule = rules.matchEntity(name, path.Base(name), props, result.note.Tags)
			result.note.Entity = "note"
			if result.entityRule != nil {
				result.note.Entity = result.entityRule.Entity
			}
		}
	}
	rules.finalizeFrontmatter(&result)
	starts := lineStarts(src)
	inlineSpans := make(map[int][]inlineSpan)
	section, heading := 0, ""
	outlineNames := rules.outlineNames(result.note.Entity)
	itemRefs := make(map[*ast.ListItem]string)
	if result.entityRule != nil && len(result.entityRule.ProtectedBlocks) > 0 {
		result.protectedMarkers = make(map[string]int)
	}
	_ = ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		var link Link
		wpos := -1
		switch x := n.(type) {
		case *ast.CodeBlock, *ast.CodeSpan, *ast.FencedCodeBlock, *ast.Image, *ast.AutoLink, *ast.RawHTML:
			return ast.WalkSkipChildren, nil
		case *ast.HTMLBlock:
			if result.protectedMarkers != nil && x.HTMLBlockType == ast.HTMLBlockType2 && x.Lines().Len() == 1 && x.Parent() == doc {
				seg := x.Lines().At(0)
				marker := strings.TrimRight(string(seg.Value(src)), "\r\n")
				if strings.HasPrefix(marker, "<!-- wuwei:") || strings.HasPrefix(marker, "<!-- /wuwei:") {
					result.protectedMarkers[marker]++
				}
			}
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			if hasHash && !rules.hasTagEntity {
				extractBodyTags(x.Segment.Value(src), &result.note.Tags)
			}
			for _, f := range inlineFields(x, src, starts, inlineSpans, len(result.fields)) {
				f.line += lineBase
				result.fields = append(result.fields, f)
			}
			return ast.WalkContinue, nil
		case *ast.Heading:
			hName := inlineText(x, src)
			pos := max(0, x.Pos())
			line := sort.SearchInts(starts, pos+1) - 1
			result.note.Headings = append(result.note.Headings, Heading{Level: x.Level, Text: hName, Line: lineBase + line + 1})
			if x.Level == 1 && result.note.Title == "" {
				result.note.Title = hName
			}
			if buildChunks {
				result.chunks = appendChunks(result.chunks, heading, src[section:starts[line]])
			}
			last := line
			if rows := x.Lines(); rows.Len() > 0 && rows.At(0).Start == pos {
				last = sort.SearchInts(starts, rows.At(rows.Len()-1).Start+1)
			}
			section = len(src)
			if last+1 < len(starts) {
				section = starts[last+1]
			}
			heading = hName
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
			link.Raw = strings.TrimSuffix(link.Raw, "\\")
			if x.Embed {
				link.Kind = "embed"
			} else {
				wpos = wikilinkOffset(x, src)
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
			if pos < 0 && wpos >= 0 {
				pos = wpos
			}
			if child := n.FirstChild(); pos < 0 && child != nil {
				pos = child.Pos()
			}
			if pos < 0 && block != nil && block.Lines().Len() > 0 {
				pos = block.Lines().At(0).Start
			}
			line := max(1, sort.SearchInts(starts, pos+1))
			link.line = line + lineBase
			if link.Kind == "wikilink" && wpos >= 0 {
				for _, sp := range inlineSpans[line] {
					if wpos >= sp.start && wpos < sp.end {
						field := &result.fields[sp.field]
						if _, hasProp := rules.propertyRule(result.entityRule, name, normalizeKey(field.key)); !hasProp {
							field.hasTarget = true
							link.Kind = "property"
							link.Relation, link.IsHierarchy = rules.ResolveRelation(field.key)
							link.TreeScope = rules.propertyScope(link.Relation, result.treeScope)
						}
						break
					}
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
					if anc, ok := parent.(*ast.ListItem); ok && itemRefs[anc] != "" {
						target := itemRefs[anc]
						outline := Link{Origin: name, Kind: "outline", RawSource: ref, Raw: target, Fragment: linkFragment(target),
							Relation: relationParent, TreeScope: "moc:" + name, IsHierarchy: true,
							Label: link.Label, Snippet: link.Snippet, line: link.line,
						}
						for _, h := range outlineNames {
							outline.Hierarchy = h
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
func lineStarts(raw []byte) []int {
	starts := make([]int, 1, bytes.Count(raw, []byte{'\n'})+2)
	for i, b := range raw {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}
func bracketEnd(src []byte, openPos, lineEnd int) int {
	depth := 0
	for i := openPos; i < lineEnd; i++ {
		switch src[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
func unbracketedValueEnd(src []byte, valStart, lineEnd int) int {
	cur, end := valStart, valStart
	for cur < lineEnd {
		for cur < lineEnd {
			r, size := utf8.DecodeRune(src[cur:lineEnd])
			if r != ' ' && r != '\t' && r != ',' && r != '，' && r != '、' {
				break
			}
			cur += size
		}
		if cur+4 <= lineEnd && src[cur] == '[' && src[cur+1] == '[' {
			if closeIdx := bytes.Index(src[cur+2:lineEnd], []byte("]]")); closeIdx >= 0 {
				cur += 4 + closeIdx
				end = cur
				continue
			}
		}
		break
	}
	return end
}
func inlineFields(node *ast.Text, src []byte, starts []int, spans map[int][]inlineSpan, fieldBase int) []noteField {
	block := node.Parent()
	switch block.(type) {
	case *ast.Paragraph, *ast.TextBlock:
	default:
		return nil
	}
	pos := node.Segment.Start
	line := sort.SearchInts(starts, pos+1)
	lineEnd := len(src)
	if line < len(starts) {
		lineEnd = starts[line] - 1
	}
	for lineEnd > pos && (src[lineEnd-1] == '\r' || src[lineEnd-1] == ' ' || src[lineEnd-1] == '\t') {
		lineEnd--
	}
	var out []noteField
	add := func(key string, start, end int) {
		spans[line] = append(spans[line], inlineSpan{field: fieldBase + len(out), start: start, end: end})
		out = append(out, noteField{key: key, line: line})
	}
	rows := block.Lines()
	i := sort.Search(rows.Len(), func(i int) bool { return rows.At(i).Start >= pos })
	for p := pos; p < node.Segment.Stop; p++ {
		if p == pos && i < rows.Len() && rows.At(i).Start == pos {
			row := src[pos:lineEnd]
			if parts := inlineProperty.FindSubmatchIndex(row); parts != nil {
				key := string(row[parts[4]:parts[5]])
				if parts[2] != parts[3] {
					if closePos := bracketEnd(src, pos, lineEnd); closePos >= 0 {
						add(key, pos+parts[1], closePos)
						p = closePos
						continue
					}
				} else {
					valStart := pos + parts[1]
					add(key, valStart, unbracketedValueEnd(src, valStart, lineEnd))
					break
				}
			}
		}
		if src[p] == '[' && (p == 0 || src[p-1] != '[') && (p+1 >= lineEnd || src[p+1] != '[') {
			row := src[p:lineEnd]
			if parts := inlineProperty.FindSubmatchIndex(row); parts != nil && parts[2] != parts[3] {
				if closePos := bracketEnd(src, p, lineEnd); closePos >= 0 {
					key := string(row[parts[4]:parts[5]])
					add(key, p+parts[1], closePos)
					p = closePos
				}
			}
		}
	}
	return out
}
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
	start := pos
	for i := 0; i < 70 && start > lo; i++ {
		_, size := utf8.DecodeLastRune(src[lo:start])
		start -= size
	}
	return shortSnippet(string(src[start:min(hi, start+1024)]))
}
