package index

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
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
	Path     string `json:"path"`
	Title    string `json:"title"`
	NodeType string `json:"node_type,omitempty"`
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
}
type Note struct {
	Tags        []string  `json:"tags"`
	Path        string    `json:"path"`
	Title       string    `json:"title"`
	NodeType    string    `json:"node_type"`
	Content     string    `json:"content"`
	ContentHash string    `json:"content_hash"`
	Headings    []Heading `json:"headings"`
	Links       []Link    `json:"links"`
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
	note   Note
	chunks []chunk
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
func (s *Schema) metadata(name, content string) (Note, int) {
	header, base := frontmatter(content)
	n := Note{Path: name, Content: content, Tags: []string{}, Headings: []Heading{}, Links: []Link{}}
	props := map[string]string{}
	var doc yaml.Node
	if header != "" && yaml.Unmarshal([]byte(header), &doc) == nil && len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		fields := doc.Content[0].Content
		for i := 0; i < len(fields); i += 2 {
			k, v := fields[i], fields[i+1]
			if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(k.Value))
			if v.Kind == yaml.ScalarNode {
				props[key] = v.Value
			}
			values := []*yaml.Node{v}
			if v.Kind == yaml.SequenceNode {
				values = v.Content
			}
			for _, item := range values {
				if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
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
				appendProperty(&n, k.Value, rel, hier, item.Value)
			}
		}
		for i := range n.Links {
			n.Links[i].TreeScope = props["tree_scope"]
		}
	}
	n.NodeType = s.Classify(name, path.Base(name), props, n.Tags)
	return n, base
}
func appendProperty(n *Note, key, relation string, hierarchy bool, value string) {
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
	n.Links = append(n.Links, Link{Origin: n.Path, Source: n.Path, Kind: "property", IsHierarchy: hierarchy, Snippet: shortSnippet(key + ": " + value), Relation: relation, Raw: raw, Label: strings.TrimSpace(label), Fragment: linkFragment(raw)})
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
	note, base := rules.metadata(name, string(raw))
	src := raw[base:]
	doc := markdown.Parser().Parse(text.NewReader(src))
	result := parsed{note: note}
	var starts = []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	lineBase := bytes.Count(raw[:base], []byte("\n"))
	section, heading := 0, ""
	outlineNames := rules.outlineNames(note.NodeType)
	itemRefs := make(map[*ast.ListItem]string)
	ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		var link Link
		switch x := n.(type) {
		case *ast.CodeBlock, *ast.CodeSpan, *ast.FencedCodeBlock, *ast.Image, *ast.AutoLink, *ast.HTMLBlock, *ast.RawHTML:
			return ast.WalkSkipChildren, nil
		case *ast.Heading:
			name := inlineText(x, src)
			pos := max(0, x.Pos())
			line := sort.SearchInts(starts, pos+1) - 1
			result.note.Headings = append(result.note.Headings, Heading{Level: x.Level, Text: name, Line: lineBase + line + 1})
			if x.Level == 1 && result.note.Title == "" {
				result.note.Title = name
			}
			result.chunks = appendChunks(result.chunks, heading, src[section:starts[line]])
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
			result.note.Links = append(result.note.Links, link)
			if len(outlineNames) > 0 && item != nil && itemRefs[item] == "" {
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
							TreeScope: "moc:" + name, IsHierarchy: true, Label: link.Label, Snippet: link.Snippet,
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
	result.chunks = appendChunks(result.chunks, heading, src[section:])
	if result.note.Title == "" {
		result.note.Title = stem(path.Base(name))
	}
	if len(result.chunks) == 0 && len(result.note.Headings) > 0 {
		result.chunks = []chunk{{"", result.note.Title}}
	}
	return result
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
