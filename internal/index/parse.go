package index

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"leaf.local/app/ent/schema"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"go.abhg.dev/goldmark/wikilink"
)

type Node struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}
type Edge struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Relation string `json:"relation"`
}
type Graph struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}
type Heading = schema.Heading
type Link struct {
	Kind           string `json:"kind"`
	Label          string `json:"label"`
	Raw            string `json:"raw"`
	Fragment       string `json:"fragment"`
	Target         string `json:"target,omitempty"`
	Status         string `json:"status"`
	FragmentStatus string `json:"fragmentStatus,omitempty"`
	TargetLine     int    `json:"targetLine,omitempty"`
}
type Note struct {
	Path     string    `json:"path"`
	Title    string    `json:"title"`
	Content  string    `json:"content"`
	Headings []Heading `json:"headings"`
	Links    []Link    `json:"links"`
}
type Hit struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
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

func bodyOffset(raw []byte) int {
	start := len(raw) - len(bytes.TrimPrefix(raw, []byte("\uFEFF")))
	lines := raw[start:]
	first, rest, found := bytes.Cut(lines, []byte("\n"))
	if !found || string(bytes.TrimRight(first, " \t\r")) != "---" {
		return start
	}
	offset := start + len(first) + 1
	metadata, prose := false, false
	for len(rest) > 0 {
		line, next, hasNL := bytes.Cut(rest, []byte("\n"))
		offset += len(line)
		if hasNL {
			offset++
		}
		if string(bytes.TrimRight(line, " \t\r")) == "---" || string(bytes.TrimRight(line, " \t\r")) == "..." {
			if metadata && !prose {
				return offset
			}
			return start
		}
		trimmed := strings.TrimSpace(string(line))
		if trimmed != "" && line[0] != ' ' && line[0] != '\t' && !strings.HasPrefix(trimmed, "#") {
			if metadataKey.MatchString(trimmed) {
				metadata = true
			} else if !strings.HasPrefix(trimmed, "- ") {
				prose = true
			}
		}
		rest = next
	}
	return start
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
func parse(name string, raw []byte) parsed {
	base := bodyOffset(raw)
	src := raw[base:]
	doc := markdown.Parser().Parse(text.NewReader(src))
	result := parsed{note: Note{Path: name, Content: string(raw), Headings: []Heading{}, Links: []Link{}}}
	var starts = []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	lineBase := bytes.Count(raw[:base], []byte("\n"))
	section, heading := 0, ""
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
			link.Label = inlineText(n, src)
			_, link.Fragment, _ = strings.Cut(link.Raw, "#")
			if decoded, err := url.PathUnescape(link.Fragment); err == nil {
				link.Fragment = decoded
			}
			result.note.Links = append(result.note.Links, link)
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
