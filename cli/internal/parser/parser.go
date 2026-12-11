// Package parser extracts the metadata and Markdown structure of vault notes.
package parser

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	goldhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"go.abhg.dev/goldmark/wikilink"
	"gopkg.in/yaml.v3"

	"theforest/cli/internal/model"
)

const bom = "\uFEFF"

var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM, &wikilink.Extender{}))

// SHA256Hex returns the lowercase SHA-256 digest of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// RecordKey identifies a vault-relative path independently of its spelling.
func RecordKey(relPath string) string {
	return SHA256Hex([]byte(NormalizeRelPath(relPath)))[:24]
}

// NormalizeRelPath cleans a slash-separated or Windows path relative to the vault root.
func NormalizeRelPath(p string) string {
	return strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(p, "\\", "/")), "/")
}

// splitFrontmatter locates the body in the original input even if the YAML is damaged.
func splitFrontmatter(raw string) (string, int) {
	source := strings.TrimPrefix(raw, bom)
	base := len(raw) - len(source)
	first, _, ok := strings.Cut(source, "\n")
	if !ok || strings.TrimRight(first, " \t\r") != "---" {
		return "", base
	}
	start := base + len(first) + 1
	end := start
	for line := range strings.SplitAfterSeq(raw[start:], "\n") {
		if strings.TrimRight(line, " \t\r\n") == "---" {
			return raw[start:end], end + len(line)
		}
		end += len(line)
	}
	// A leading thematic break without a closing fence belongs to the Markdown.
	return "", base
}

// MarkdownBody returns the original Markdown following any YAML frontmatter.
func MarkdownBody(raw string) string {
	_, start := splitFrontmatter(raw)
	return raw[start:]
}

func readFrontmatter(raw string) (map[string]any, int, error) {
	header, base := splitFrontmatter(raw)
	fields := make(map[string]any)
	if header != "" {
		if err := yaml.Unmarshal([]byte(header), &fields); err != nil {
			return nil, base, fmt.Errorf("invalid YAML frontmatter: %w", err)
		}
		if fields == nil {
			return nil, base, fmt.Errorf("YAML frontmatter must be a mapping")
		}
	}
	return fields, base, nil
}

func fieldString(fields map[string]any, key string) string {
	value, _ := fields[key].(string)
	return strings.TrimSpace(value)
}

func optionalField(fields map[string]any, key string) *string {
	if value := fieldString(fields, key); value != "" {
		return &value
	}
	return nil
}

func optionalTime(fields map[string]any, key string) (*time.Time, error) {
	value, present := fields[key]
	if !present {
		return nil, nil
	}
	// YAML decodes an unquoted timestamp directly, while quoted values stay strings.
	switch v := value.(type) {
	case time.Time:
		utc := v.UTC()
		return &utc, nil
	case string:
		for _, layout := range []string{time.RFC3339Nano, time.DateOnly} {
			if t, err := time.Parse(layout, strings.TrimSpace(v)); err == nil {
				utc := t.UTC()
				return &utc, nil
			}
		}
	}
	return nil, fmt.Errorf("frontmatter field %q must be an RFC3339 timestamp or YYYY-MM-DD date, got %v", key, value)
}

// EvidenceResult reads the template's result field or the result list item in
// older evidence bodies. Quoted command output and code blocks are not results.
func EvidenceResult(raw, resultKey string) (string, error) {
	fields, base, err := readFrontmatter(raw)
	if err != nil {
		return "", err
	}
	if _, present := fields[resultKey]; present {
		return strings.ToLower(fieldString(fields, resultKey)), nil
	}
	source := []byte(raw[base:])
	doc := markdown.Parser().Parse(text.NewReader(source))
	var passed string
	for block := doc.FirstChild(); block != nil; block = block.NextSibling() {
		list, ok := block.(*ast.List)
		if !ok || list.IsOrdered() {
			continue
		}
		for item := list.FirstChild(); item != nil; item = item.NextSibling() {
			p := item.FirstChild()
			if p == nil || (p.Kind() != ast.KindTextBlock && p.Kind() != ast.KindParagraph) {
				continue
			}
			label := plainText(p, source)
			result, ok := strings.CutPrefix(label, "Result:")
			if !ok {
				result, ok = strings.CutPrefix(label, "结果：")
			}
			if ok {
				result = strings.ToLower(strings.TrimSpace(result))
				switch result {
				case "failed", "fail", "error":
					return result, nil
				case "passed":
					passed = result
				}
			}
		}
	}
	return passed, nil
}

func optionalEnum[T ~string](raw string, parse func(string) (T, error)) (*T, error) {
	if raw == "" {
		return nil, nil
	}
	value, err := parse(raw)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func stringList(value any) []string {
	items, _ := StringList(value)
	return items
}

// StringList accepts scalar and list frontmatter references. The validity flag
// lets the ready queue reject a malformed dependency while older index readers
// can continue to use all of the readable entries.
func StringList(value any) ([]string, bool) {
	result := []string{}
	valid := true
	switch v := value.(type) {
	case nil:
	case string:
		if s := strings.TrimSpace(v); s != "" {
			result = append(result, s)
		}
	case []any:
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				valid = false
				continue
			}
			if s = strings.TrimSpace(s); s != "" {
				result = append(result, s)
			}
		}
	default:
		valid = false
	}
	return result, valid
}

// markdownText resolves the escapes and character references in ordinary inline text.
func markdownText(value []byte) string {
	if bytes.IndexAny(value, "\\&\x00") < 0 {
		return string(value)
	}
	var escaped strings.Builder
	writer := bufio.NewWriterSize(&escaped, 128)
	goldhtml.DefaultWriter.Write(writer, value)
	writer.Flush()
	return html.UnescapeString(escaped.String())
}

func plainText(root ast.Node, source []byte) string {
	var out strings.Builder
	ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch n := node.(type) {
			case *ast.Text:
				value := n.Value(source)
				if _, code := n.Parent().(*ast.CodeSpan); code {
					out.Write(bytes.TrimRight(value, "\r\n"))
					if bytes.HasSuffix(value, []byte("\n")) {
						out.WriteByte(' ')
					}
				} else {
					out.WriteString(markdownText(value))
				}
				if n.SoftLineBreak() || n.HardLineBreak() {
					out.WriteByte(' ')
				}
			case *ast.String:
				out.Write(n.Value)
			case *ast.AutoLink:
				out.Write(n.Label(source))
			}
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(out.String())
}

func collectHeadings(doc ast.Node, source []byte, base, line int) []model.Heading {
	headings := []model.Heading{}
	afterLine := func(pos int) int {
		if lf := bytes.IndexByte(source[pos:], '\n'); lf >= 0 {
			return pos + lf + 1
		}
		return len(source)
	}
	previous := 0
	ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || node.Type() == ast.TypeInline {
			return ast.WalkSkipChildren, nil
		}
		h, ok := node.(*ast.Heading)
		if !ok {
			return ast.WalkContinue, nil
		}
		pos := h.Pos()
		line += bytes.Count(source[previous:pos], []byte("\n"))
		previous = pos
		start := bytes.LastIndexByte(source[:pos], '\n') + 1
		body := afterLine(pos)
		if lines := h.Lines(); lines.Len() > 0 && lines.At(0).Start == pos {
			// A Setext heading starts at its first text segment and ends
			// with the underline following the last text segment.
			body = afterLine(afterLine(lines.At(lines.Len() - 1).Start))
		}
		headings = append(headings, model.Heading{
			Level: h.Level, Text: plainText(h, source), Line: line, ByteStart: base + start, BodyStart: base + body,
		})
		return ast.WalkSkipChildren, nil
	})

	// For each level, remember the next heading that closes a section at that level.
	var next [6]int
	for i := range next {
		next[i] = base + len(source)
	}
	for i := len(headings) - 1; i >= 0; i-- {
		h := &headings[i]
		h.ByteEnd = next[h.Level-1]
		for level := h.Level - 1; level < len(next); level++ {
			next[level] = h.ByteStart
		}
	}
	return headings
}

var externalTarget = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*:|//)`)

func internalTarget(relPath, target string, kind model.LinkKind) string {
	target, _, _ = strings.Cut(target, "#")
	target = strings.TrimSpace(strings.ReplaceAll(target, "\\", "/"))
	if target == "" || externalTarget.MatchString(target) {
		return ""
	}
	if kind == model.LinkKindWikilink {
		return target
	}
	// Split the fragment before unescaping: a literal %23 is part of a filename.
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	target = strings.ReplaceAll(target, "\\", "/")
	if !strings.HasPrefix(target, "/") {
		target = path.Join(path.Dir(relPath), target)
	}
	return NormalizeRelPath(target)
}

func isTagRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) ||
		r == '_' || r == '-' || r == '/'
}

// Locate hashes in prose, then read the tag spelling from the source. This
// preserves underscores even when Goldmark pairs two tags' underscores.
func appendTags(tags []string, source []byte, node *ast.Text) []string {
	segment := node.Segment
	start, end := 0, len(source)
	if em, ok := node.Parent().(*ast.Emphasis); ok && (em.Pos() == 0 || source[em.Pos()-1] != '#') {
		// In an emphasized phrase, its delimiters are outside its prose.
		if em.FirstChild() == node {
			start = segment.Start
		}
		if em.LastChild() == node {
			end = segment.Stop
		}
	}
	for offset, b := range source[segment.Start:segment.Stop] {
		if b != '#' {
			continue
		}
		i := segment.Start + offset
		prev, _ := utf8.DecodeLastRune(source[start:i])
		if isTagRune(prev) || prev == '\\' || prev == '&' {
			continue
		}
		stop := i + 1
		for stop < end {
			r, size := utf8.DecodeRune(source[stop:end])
			if !isTagRune(r) {
				break
			}
			stop += size
		}
		if stop > i+1 {
			tags = append(tags, string(source[i+1:stop]))
		}
	}
	return tags
}

func collectProse(note *model.ParsedNote, doc ast.Node, source []byte) {
	ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var kind model.LinkKind
		var dest string
		switch n := node.(type) {
		case *ast.Link:
			kind, dest = model.LinkKindMarkdown, markdownText(n.Destination)
		case *wikilink.Node:
			kind, dest = model.LinkKindWikilink, string(n.Target)
		case *ast.CodeSpan, *ast.CodeBlock, *ast.FencedCodeBlock, *ast.Image, *ast.AutoLink:
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			note.Tags = appendTags(note.Tags, source, n)
		case *ast.Paragraph, *ast.TextBlock:
			if note.Summary == "" {
				runes := []rune(plainText(n, source))
				note.Summary = string(runes[:min(240, len(runes))])
			}
		}
		if kind != "" {
			if target := internalTarget(note.RelPath, dest, kind); target != "" {
				note.Links = append(note.Links, model.LinkRef{
					Target: target, Display: plainText(node, source), Kind: kind,
				})
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	slices.Sort(note.Tags)
	note.Tags = slices.Compact(note.Tags)
}

// ParseMarkdown indexes a note using the vault's configured frontmatter keys.
func ParseMarkdown(relPath string, raw string, keys model.FrontmatterKeys) (model.ParsedNote, error) {
	relPath = NormalizeRelPath(relPath)
	fields, base, err := readFrontmatter(raw)
	if err != nil {
		return model.ParsedNote{}, fmt.Errorf("parse %s: %w", relPath, err)
	}
	// Distinguish missing or null enums from values that fieldString cannot read.
	for _, key := range []string{keys.KindKey, keys.DecisionKey, keys.ScopeKey} {
		if value := fields[key]; value != nil {
			if _, ok := value.(string); !ok {
				return model.ParsedNote{}, fmt.Errorf("parse %s: frontmatter field %q must be a string", relPath, key)
			}
		}
	}
	kind, err := model.ParseNodeKind(fieldString(fields, keys.KindKey))
	if err != nil {
		return model.ParsedNote{}, fmt.Errorf("parse %s: %w", relPath, err)
	}
	decision, err := optionalEnum(fieldString(fields, keys.DecisionKey), model.ParseApprovalDecision)
	if err != nil {
		return model.ParsedNote{}, fmt.Errorf("parse %s: %w", relPath, err)
	}
	scope, err := optionalEnum(fieldString(fields, keys.ScopeKey), model.ParseRuleScope)
	if err != nil {
		return model.ParsedNote{}, fmt.Errorf("parse %s: %w", relPath, err)
	}
	createdAt, err := optionalTime(fields, keys.CreatedAtKey)
	if err != nil {
		return model.ParsedNote{}, fmt.Errorf("parse %s: %w", relPath, err)
	}
	updatedAt, err := optionalTime(fields, keys.UpdatedAtKey)
	if err != nil {
		return model.ParsedNote{}, fmt.Errorf("parse %s: %w", relPath, err)
	}
	return parseBody(raw, base, model.ParsedNote{
		CreatedAt:    createdAt,
		UpdatedAt:    updatedAt,
		RelPath:      relPath,
		Frontmatter:  fields,
		NoteID:       fieldString(fields, keys.IDKey),
		Kind:         kind,
		Title:        fieldString(fields, keys.TitleKey),
		Status:       optionalField(fields, keys.StatusKey),
		Project:      optionalField(fields, keys.ProjectKey),
		Kanban:       optionalField(fields, keys.KanbanKey),
		Sprint:       optionalField(fields, keys.SprintKey),
		Task:         optionalField(fields, keys.TaskKey),
		RuleScope:    scope,
		Owner:        optionalField(fields, keys.OwnerKey),
		Assignee:     optionalField(fields, keys.AssigneeKey),
		Decision:     decision,
		FromAgent:    optionalField(fields, keys.FromAgentKey),
		ToAgent:      optionalField(fields, keys.ToAgentKey),
		Tags:         stringList(fields[keys.TagsKey]),
		RuleRefs:     stringList(fields[keys.RulesKey]),
		EvidenceRefs: stringList(fields[keys.EvidenceKey]),
		DependsOn:    stringList(fields[keys.DependsOnKey]),
		Related:      stringList(fields[keys.RelatedKey]),
		NextFiles:    stringList(fields[keys.NextFilesKey]),
	}), nil
}

// ParseMarkdownFallback indexes only the body and retains the original bytes for FTS and hashing.
func ParseMarkdownFallback(relPath, raw string) model.ParsedNote {
	_, base := splitFrontmatter(raw)
	return parseBody(raw, base, model.ParsedNote{
		RelPath: NormalizeRelPath(relPath), Kind: model.NodeKindNote, Frontmatter: map[string]any{},
	})
}

func parseBody(raw string, base int, note model.ParsedNote) model.ParsedNote {
	relPath := note.RelPath
	source := []byte(raw[base:])
	doc := markdown.Parser().Parse(text.NewReader(source))
	note.Content, note.ContentHash = raw, SHA256Hex([]byte(raw))
	note.Headings = collectHeadings(doc, source, base, 1+strings.Count(raw[:base], "\n"))
	note.Links = []model.LinkRef{}
	if note.NoteID == "" {
		note.NoteID = relPath
		if ext := path.Ext(relPath); strings.EqualFold(ext, ".md") {
			note.NoteID = strings.TrimSuffix(relPath, ext)
		}
	}
	if note.Title == "" {
		note.Title = strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
		for _, h := range note.Headings {
			if h.Level == 1 && h.Text != "" {
				note.Title = h.Text
				break
			}
		}
	}
	collectProse(&note, doc, source)
	return note
}

// ExtractSection returns the original heading and its contents, including subsections.
func ExtractSection(raw string, sectionQuery string) (string, bool, error) {
	_, base := splitFrontmatter(raw)
	source := []byte(raw[base:])
	doc := markdown.Parser().Parse(text.NewReader(source))
	headings := collectHeadings(doc, source, base, 1+strings.Count(raw[:base], "\n"))
	query := strings.TrimSpace(sectionQuery)
	for _, h := range headings {
		if strings.EqualFold(h.Text, query) {
			return raw[h.ByteStart:h.ByteEnd], true, nil
		}
	}
	query = strings.ToLower(query)
	for _, h := range headings {
		if query != "" && strings.Contains(strings.ToLower(h.Text), query) {
			return raw[h.ByteStart:h.ByteEnd], true, nil
		}
	}
	return "", false, nil
}

// DiscoveredFile identifies a Markdown file in and relative to its vault.
type DiscoveredFile struct {
	RelPath string
	AbsPath string
	diskRel string
	entry   fs.DirEntry
}

// ReadFile uses the original filesystem spelling. The normalized index key can
// differ on Unix, where a backslash is a valid character in a filename.
func (f DiscoveredFile) ReadFile(root *os.Root) ([]byte, error) {
	return root.ReadFile(f.diskRel)
}

type FileStat struct {
	ModTimeUnixNano int64
	Size            int64
}

func (f DiscoveredFile) Stat() (FileStat, error) {
	info, err := f.entry.Info()
	if err != nil {
		return FileStat{}, err
	}
	return FileStat{info.ModTime().UnixNano(), info.Size()}, nil
}

// DiscoverMarkdownFiles returns Markdown files in vault-relative path order.
func DiscoverMarkdownFiles(vaultRoot string, ignoreDirs []string) ([]DiscoveredFile, error) {
	files := []DiscoveredFile{}
	err := WalkMarkdownFiles(vaultRoot, ignoreDirs, func(file DiscoveredFile) error {
		files = append(files, file)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(files, func(a, b DiscoveredFile) int { return strings.Compare(a.RelPath, b.RelPath) })
	return files, nil
}

// WalkMarkdownFiles shares vault discovery and ignore rules with metadata-only readers.
func WalkMarkdownFiles(vaultRoot string, ignoreDirs []string, visit func(DiscoveredFile) error) error {
	root, err := filepath.Abs(vaultRoot)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name != root && slices.Contains(ignoreDirs, entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if name == root {
			return fmt.Errorf("vault root is not a directory: %s", root)
		}
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(name), ".md") {
			return nil
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		return visit(DiscoveredFile{RelPath: NormalizeRelPath(rel), AbsPath: name, diskRel: rel, entry: entry})
	})
}

// UpdateFrontmatterFields merges updates and copies the original body byte for byte.
func UpdateFrontmatterFields(raw string, updates map[string]any) (string, error) {
	fields, base, err := readFrontmatter(raw)
	if err != nil {
		return "", err
	}
	for key, value := range updates {
		fields[key] = value
	}
	data, err := yaml.Marshal(fields)
	if err != nil {
		return "", fmt.Errorf("marshal frontmatter: %w", err)
	}
	header := "---\n" + string(data) + "---\n"
	if first, _, ok := strings.Cut(raw, "\n"); ok && strings.HasSuffix(first, "\r") {
		header = strings.ReplaceAll(header, "\n", "\r\n")
	}
	if strings.HasPrefix(raw, bom) {
		header = bom + header
	}
	return header + raw[base:], nil
}
