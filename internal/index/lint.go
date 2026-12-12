package index

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

type LintIssue struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Warning bool   `json:"warning"`
}

func (issue LintIssue) String() string {
	level := "ERROR"
	if issue.Warning {
		level = "WARNING"
	}
	return fmt.Sprintf("%s %s:%d: %s", level, issue.Path, issue.Line, issue.Message)
}

type LintError struct {
	Issues []LintIssue
}

func (err *LintError) Error() string {
	lines := make([]string, 0, len(err.Issues))
	for _, issue := range err.Issues {
		lines = append(lines, issue.String())
	}
	return strings.Join(lines, "\n")
}

func Lint(ctx context.Context, root string) ([]LintIssue, error) {
	return LintVault(ctx, root, LintRequest{})
}

type LintRequest struct {
	Path    string  `json:"path,omitempty" jsonschema:"Vault-relative Markdown path. Without content, return findings attributed to this path only."`
	Content *string `json:"content,omitempty" jsonschema:"Proposed full Markdown for path. Check the whole vault with this proposed content in memory."`
}

// LintVault validates live Markdown, optionally substituting one draft in memory.
func LintVault(ctx context.Context, root string, req LintRequest) ([]LintIssue, error) {
	if req.Path != "" || req.Content != nil {
		if err := validateNotePath(req.Path); err != nil {
			return nil, err
		}
	}
	if req.Content != nil && !utf8.ValidString(*req.Content) {
		return nil, fmt.Errorf("%w: content must be UTF-8 Markdown", ErrInvalidEdit)
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if req.Path != "" {
		if err := checkDestination(rules, req.Path); err != nil {
			return nil, err
		}
	}
	return rules.lintVault(ctx, dir, req, req.Path != "" && req.Content == nil)
}

func (s *Schema) lintVault(ctx context.Context, dir *os.Root, req LintRequest, onlyPath bool) ([]LintIssue, error) {
	notes, err := readVaultNotes(ctx, dir, s)
	if err != nil {
		return nil, err
	}
	if req.Content != nil {
		notes[req.Path] = s.parseNote(req.Path, []byte(*req.Content), false)
	} else if _, found := notes[req.Path]; req.Path != "" && !found {
		return nil, &fs.PathError{Op: "lint", Path: req.Path, Err: fs.ErrNotExist}
	}
	issues, err := s.lintNotes(ctx, notes)
	if onlyPath {
		issues = slices.DeleteFunc(issues, func(issue LintIssue) bool { return issue.Path != req.Path })
	}
	return issues, err
}

// Strict writes validate the entire draft vault. With enforcement disabled,
// scaffolding still validates its own note.
func (s *Schema) checkDraft(ctx context.Context, dir *os.Root, path, content string) error {
	issues, err := s.lintVault(ctx, dir, LintRequest{Path: path, Content: &content}, !s.Lint.Enforce)
	if err != nil {
		return err
	}
	return lintErrors(issues)
}

func lintErrors(issues []LintIssue) error {
	blocked := slices.DeleteFunc(slices.Clone(issues), func(i LintIssue) bool { return i.Warning })
	if len(blocked) != 0 {
		return &LintError{Issues: blocked}
	}
	return nil
}

func walkMarkdown(ctx context.Context, dir *os.Root, ignore func(string) bool, visit func(string) error) error {
	return fs.WalkDir(dir.FS(), ".", func(name string, d fs.DirEntry, scanErr error) error {
		if name != "." && errors.Is(scanErr, fs.ErrNotExist) {
			return nil
		}
		if scanErr != nil {
			return scanErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if ignore(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && markdownPath(name) {
			return visit(name)
		}
		return nil
	})
}

func readVaultNotes(ctx context.Context, dir *os.Root, rules *Schema) (map[string]parsed, error) {
	notes := make(map[string]parsed)
	err := walkMarkdown(ctx, dir, rules.IsIgnored, func(name string) error {
		raw, err := readScanNote(dir, name)
		if raw != nil && err == nil {
			notes[name] = rules.parseNote(name, raw, false)
		}
		return err
	})
	return notes, err
}

func noteDestinations(notes map[string]parsed) lookup {
	idx := newLookup()
	for _, p := range notes {
		idx.addNote(p.note.Path, p.note.Title, p.note.Headings, p.note.Aliases)
	}
	return idx
}

func resolveDeclaration(idx lookup, link *Link) (source, target, status string) {
	source = link.Origin
	target, status = idx.resolve(source, link.Kind, link.Raw)
	if link.Kind == "outline" {
		source, _ = idx.resolve(link.Origin, "wikilink", link.RawSource)
	}
	return source, target, status
}

func (s *Schema) lintNotes(ctx context.Context, notes map[string]parsed) ([]LintIssue, error) {
	return s.lintResolved(ctx, notes, noteDestinations(notes))
}

// Simulate the move in memory, including path-based classification. Protect
// existing Markdown links and embeds as well as wikilinks. Unresolved assets
// outside the note graph are irrelevant to this check.
func (s *Schema) enforceArchive(ctx context.Context, dir *os.Root, req ArchiveRequest, raw []byte) error {
	notes, err := readVaultNotes(ctx, dir, s)
	if err != nil {
		return err
	}
	before := noteDestinations(notes)
	delete(notes, req.Path)
	notes[req.Destination] = s.parseNote(req.Destination, raw, false)
	after := noteDestinations(notes)
	issues, err := s.lintResolved(ctx, notes, after)
	if err != nil {
		return err
	}
	if err := lintErrors(issues); err != nil {
		return err
	}

	for _, name := range slices.Sorted(maps.Keys(notes)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		origin := name
		if name == req.Destination {
			origin = req.Path
		}
		for _, link := range notes[name].note.Links {
			if link.Kind == "outline" {
				continue
			} // Its original body links are checked separately.
			want, status := before.resolve(origin, link.Kind, link.Raw)
			if status != "resolved" {
				continue
			}
			if want == req.Path {
				want = req.Destination
			}
			got, status := after.resolve(name, link.Kind, link.Raw)
			if status != "resolved" || got != want {
				issues = append(issues, LintIssue{Path: origin, Line: link.line, Code: "link", Message: fmt.Sprintf("moving %q to %q would break or redirect link %q. Expected target %q.", req.Path, req.Destination, link.Raw, want)})
			}
		}
	}
	return lintErrors(issues)
}

var assetExtensions = map[string]bool{
	".pdf": true, ".epub": true, ".png": true, ".jpg": true, ".jpeg": true,
	".gif": true, ".webp": true, ".svg": true, ".m4a": true, ".mp3": true,
	".wav": true, ".mp4": true, ".mov": true, ".zip": true, ".csv": true,
	".xlsx": true, ".docx": true, ".pptx": true,
}

func isNonMarkdownAsset(raw string) bool {
	target, _, _ := strings.Cut(strings.TrimSpace(raw), "#")
	target, _, _ = strings.Cut(target, "?")
	ext := strings.ToLower(path.Ext(strings.TrimSpace(target)))
	return assetExtensions[ext]
}

func isLocalMarkdownLink(raw string) bool {
	target, _, _ := strings.Cut(strings.TrimSpace(raw), "#")
	target, _, _ = strings.Cut(target, "?")
	target = strings.TrimSpace(target)
	if target == "" || externalURL.MatchString(target) || strings.HasPrefix(target, "//") {
		return false
	}
	return markdownPath(target)
}

func (s *Schema) lintResolved(ctx context.Context, notes map[string]parsed, idx lookup) ([]LintIssue, error) {
	var issues []LintIssue
	checks := make(cycleChecks)
	superseded := map[string]bool{}
	if s.SupersessionRelation != "" {
		for _, p := range notes {
			for i := range p.note.Links {
				link := &p.note.Links[i]
				if link.Relation != s.SupersessionRelation || (link.Kind != "property" && link.Kind != "outline") {
					continue
				}
				source, target, status := resolveDeclaration(idx, link)
				if status == "resolved" && source != "" && target != "" && source != target {
					superseded[target] = true
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(notes)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := notes[name]
		issues = append(issues, s.lintFields(p)...)
		exclusiveLinks := make(map[string][]*Link)
		for i := range p.note.Links {
			link := &p.note.Links[i]
			// Embeds, binary assets, and non-Markdown URLs live outside the note graph.
			if link.Kind == "embed" {
				continue
			}
			if (link.Kind == "wikilink" || link.Kind == "property") && isNonMarkdownAsset(link.Raw) {
				continue
			}
			if link.Kind == "markdown" && !isLocalMarkdownLink(link.Raw) {
				continue
			}
			source, target, status := resolveDeclaration(idx, link)
			if status != "resolved" || source == "" {
				message := fmt.Sprintf("wikilink [[%s]] is %s. Use an existing vault-relative Markdown path.", link.Raw, status)
				if link.Kind == "markdown" {
					message = fmt.Sprintf("Markdown link %q is %s. Use an existing vault-relative Markdown path.", link.Raw, status)
				} else if source == "" {
					message = fmt.Sprintf("outline child [[%s]] could not be resolved. Use an existing vault-relative Markdown path.", link.RawSource)
				}
				issues = append(issues, LintIssue{Path: name, Line: link.line, Code: "link", Message: message})
				continue
			}
			if link.Fragment != "" {
				if fragStatus, _ := fragmentLocation(idx.headings[target], link.Fragment); fragStatus == "missing" || fragStatus == "ambiguous" {
					issues = append(issues, LintIssue{
						Path: name, Line: link.line, Code: "fragment",
						Message: fmt.Sprintf("heading fragment #%s in %q is %s.", link.Fragment, target, fragStatus),
					})
				}
			}
			if !superseded[source] && superseded[target] && link.Relation != s.SupersessionRelation {
				issues = append(issues, LintIssue{
					Path: name, Line: link.line, Code: "stale_link", Warning: true,
					Message: fmt.Sprintf("link to superseded note %q. Update it to point to the newer replacement.", target),
				})
			}
			if link.Kind != "property" && link.Kind != "outline" {
				continue
			}
			rule, defined := s.relations[link.Relation]
			if source == target && link.Relation == s.SupersessionRelation && !(link.IsHierarchy || (defined && rule.Acyclic)) {
				issues = append(issues, LintIssue{
					Path: name, Line: link.line, Code: "self_relation",
					Message: fmt.Sprintf("relation %q cannot reference the note itself (%q).", link.Relation, source),
				})
				continue
			}
			if link.IsHierarchy {
				checks.add(cycleKey{scope: link.TreeScope}, source, target, link)
			}
			if !defined {
				continue
			}
			from, to := notes[source].note.Entity, notes[target].note.Entity
			checkEndpoint := func(entity string, allowed StringOrSlice, action, label string) {
				if !allowsEntity(allowed, entity) {
					issues = append(issues, LintIssue{Path: name, Line: link.line, Code: "relation_endpoint",
						Message: fmt.Sprintf("relation %q cannot %s entity %q (allowed %s: %s). %s",
							rule.Name, action, entity, label, strings.Join(allowed, ", "), s.endpointAlternatives(from, to))})
				}
			}
			checkEndpoint(from, rule.From, "originate from", "sources")
			checkEndpoint(to, rule.To, "target", "targets")
			if rule.ExclusiveGroup != "" && link.Kind == "property" && source == name {
				exclusiveLinks[rule.ExclusiveGroup] = append(exclusiveLinks[rule.ExclusiveGroup], link)
			}
			if rule.Acyclic {
				checks.add(cycleKey{relation: link.Relation}, source, target, link)
			}
		}
		for group, links := range exclusiveLinks {
			if len(links) > 1 {
				names := make([]string, 0, len(links))
				for _, link := range links {
					names = append(names, link.Relation)
				}
				options := s.relationNames(p.note.Entity, func(r RelationRule) bool { return r.ExclusiveGroup == group })
				correction := "Remove the links in this group."
				if len(options) > 0 {
					correction = fmt.Sprintf("Keep at most one link using [%s].", strings.Join(options, ", "))
				}
				issues = append(issues, LintIssue{Path: name, Line: links[1].line, Code: "exclusive_group",
					Message: fmt.Sprintf("conflicting relations in exclusive_group %q: %s. %s", group, strings.Join(names, ", "), correction)})
			}
		}
	}
	err := checks.visit(ctx, func(key cycleKey, graph *diagnosticGraph, component []string) error {
		cycle, err := graph.cyclePath(ctx, component)
		if err != nil {
			return err
		}
		link := graph.locations[[2]string{cycle[0], cycle[1]}]
		message := fmt.Sprintf("%s cycle %s.", link.Relation, strings.Join(cycle, " -> "))
		if key.scope != "" {
			message += fmt.Sprintf(" Tree scope: %q.", key.scope)
		}
		issues = append(issues, LintIssue{Path: link.Origin, Line: link.line, Code: "cycle",
			Message: message + " Remove or redirect a declaration on the cycle."})
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(issues, func(a, b LintIssue) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line), strings.Compare(a.Message, b.Message))
	})
	return slices.Compact(issues), nil
}

func (s *Schema) endpointAlternatives(from, to string) string {
	names := s.relationNames(from, func(r RelationRule) bool { return allowsEntity(r.To, to) })
	if len(names) == 0 {
		return fmt.Sprintf("Choose a permitted endpoint entity. The schema declares no relations from %q to %q.", from, to)
	}
	return fmt.Sprintf("Allowed relations from %q to %q: %s.", from, to, strings.Join(names, ", "))
}

func (s *Schema) lintFields(p parsed) []LintIssue {
	name := p.note.Path
	issues := slices.Clone(p.propertyIssues)
	add := func(line int, code, message string) {
		issues = append(issues, LintIssue{Path: name, Line: line, Code: code, Message: message})
	}
	if p.frontmatterIssue != nil {
		issues = append(issues, *p.frontmatterIssue)
	}
	fields := make(map[string]noteField)
	inlineTargets := make(map[int]bool)
	for _, link := range p.note.Links {
		if link.Kind == "property" {
			inlineTargets[link.line] = true
		}
	}
	for _, field := range p.fields {
		key := normalizeKey(field.key)
		_, seen := fields[key]
		if seen && field.value != nil {
			add(field.line, "duplicate_key", fmt.Sprintf("duplicate frontmatter key %q. Combine its values into one field.", field.key))
		}
		if field.value != nil || !seen {
			fields[key] = field
		}
		if _, typed := s.propertyRule(p.entityRule, name, key); typed && field.value == nil {
			add(field.line, "property_value", fmt.Sprintf("property %q must be set in YAML frontmatter", field.key))
		}
		if s.Lint.Enforce && !s.allowedKeys[key] {
			add(field.line, "unknown_key", fmt.Sprintf("unknown property key %q. %s", field.key, s.suggestKey(key)))
		}
		if _, relation := s.relations[key]; relation {
			if field.value != nil && !validRelationValue(field.value) {
				add(field.line, "relation_value", fmt.Sprintf("relation %q needs a quoted wikilink or a list of quoted wikilinks, for example %q.", field.key, "[[Target]]"))
			} else if field.value == nil && !inlineTargets[field.line] {
				add(field.line, "relation_value", fmt.Sprintf("relation %q needs a wikilink, for example %s:: [[Target]].", field.key, field.key))
			}
		}
	}
	if field := fields["entity"]; field.value != nil {
		value := field.value.Value
		if normalizeKey(value) != p.note.Entity && (p.entityRule == nil || p.entityRule.Match.Frontmatter == nil ||
			p.entityRule.Match.Frontmatter.Key != "entity" || p.entityRule.Match.Frontmatter.Equals != value) {
			add(field.line, "entity", fmt.Sprintf("no matching entity for %q. Check the allowed entities and their match conditions: %s.", value, strings.Join(s.entityNames, ", ")))
		}
	}
	if r := p.entityRule; r != nil {
		for _, key := range r.RequiredKeys {
			if field := fields[key]; field.value == nil || field.value.ShortTag() == "!!null" ||
				field.value.Kind == yaml.ScalarNode && strings.TrimSpace(field.value.Value) == "" ||
				(field.value.Kind == yaml.SequenceNode || field.value.Kind == yaml.MappingNode) && len(field.value.Content) == 0 {
				add(1, "required_key", fmt.Sprintf("%s requires a nonempty frontmatter key %q.", r.Entity, key))
			}
		}
		for _, want := range r.RequiredHeadings {
			if !slices.ContainsFunc(p.note.Headings, func(h Heading) bool {
				return strings.EqualFold(strings.TrimSpace(h.Text), want)
			}) {
				add(1, "required_heading", fmt.Sprintf("%s requires a Markdown heading %q.", r.Entity, want))
			}
		}
		if len(r.ProtectedBlocks) == 0 {
			return issues
		}
		body := "\n" + strings.ReplaceAll(p.note.Content, "\r\n", "\n") + "\n"
		for name, content := range r.ProtectedBlocks {
			block := protectedBlock(name, content)
			begin, end := blockMarkers(name)
			if !strings.Contains(body, "\n"+block+"\n") || p.protectedMarkers[begin] != 1 || p.protectedMarkers[end] != 1 {
				add(1, "protected_block", fmt.Sprintf("missing or modified protected block %q. Restore it from schema.yaml.", name))
			}
		}
	}
	return issues
}

func validRelationValue(value *yaml.Node) bool {
	nodes := []*yaml.Node{value}
	if value.Kind == yaml.SequenceNode {
		nodes = value.Content
	}
	for _, node := range nodes {
		test := Note{}
		if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str" {
			appendProperty(&test, "", "", false, node.Value, 0)
		}
		if len(test.Links) == 0 {
			return false
		}
	}
	return true
}

func (s *Schema) suggestKey(key string) string {
	closest, distance := "", 4
	for _, allowed := range slices.Sorted(maps.Keys(s.allowedKeys)) {
		if d := editDistance(key, allowed); d < distance {
			closest, distance = allowed, d
		}
	}
	if closest != "" {
		return fmt.Sprintf("Did you mean %q?", closest)
	}
	return "See leaf schema prompt for allowed keys."
}

func editDistance(a, b string) int {
	left, right := []rune(a), []rune(b)
	row := make([]int, len(right)+1)
	for i := range row {
		row[i] = i
	}
	for i, x := range left {
		diagonal := row[0]
		row[0] = i + 1
		for j, y := range right {
			cost := 0
			if x != y {
				cost = 1
			}
			row[j+1], diagonal = min(row[j]+1, row[j+1]+1, diagonal+cost), row[j+1]
		}
	}
	return row[len(right)]
}

func blockMarkers(name string) (string, string) {
	return "<!-- leaf:" + name + " -->", "<!-- /leaf:" + name + " -->"
}

func protectedBlock(name, content string) string {
	begin, end := blockMarkers(name)
	return begin + "\n" + strings.TrimRight(content, "\n") + "\n" + end
}

// Match a plausible unclosed frontmatter header without treating an ordinary
// leading Markdown thematic break as an error.
func unclosedFrontmatter(raw []byte) bool {
	raw = bytes.TrimPrefix(raw, []byte("\uFEFF"))
	begin, rest, _ := bytes.Cut(raw, []byte("\n"))
	if string(bytes.TrimRight(begin, " \t\r")) != "---" {
		return false
	}
	for len(rest) > 0 {
		var line []byte
		line, rest, _ = bytes.Cut(rest, []byte("\n"))
		line = bytes.TrimSpace(line)
		if len(line) > 0 && line[0] != '#' {
			return metadataKey.Match(line)
		}
	}
	return false
}
