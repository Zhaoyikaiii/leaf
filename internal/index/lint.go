package index

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
	"wuwei.local/app/internal/dbsql"
)

type LintSuggestion struct {
	Action      string `json:"action"`
	Field       string `json:"field,omitempty"`
	Value       any    `json:"value,omitempty"`
	Description string `json:"description,omitempty"`
}

type LintIssue struct {
	Path        string           `json:"path"`
	Line        int              `json:"line"`
	Column      int              `json:"column,omitempty"`
	Code        string           `json:"code"`
	Severity    string           `json:"severity"`
	Message     string           `json:"message"`
	Warning     bool             `json:"warning"`
	Field       string           `json:"field,omitempty"`
	Actual      any              `json:"actual,omitempty"`
	Expected    any              `json:"expected,omitempty"`
	Suggestions []LintSuggestion `json:"suggestions,omitempty"`
	RuleSource  string           `json:"rule_source,omitempty"`
}

type lintIssueKey struct {
	path          string
	line          int
	code          string
	field, source string
	message       string
	warning       bool
}

func (i LintIssue) key(withLine bool) lintIssueKey {
	ln := 0
	if withLine {
		ln = i.Line
	}
	return lintIssueKey{path: i.Path, line: ln, code: i.Code, field: i.Field, source: i.RuleSource, message: i.Message, warning: i.Warning}
}

func finalizeLintIssues(issues []LintIssue) []LintIssue {
	for i := range issues {
		if issues[i].Warning {
			issues[i].Severity = "warning"
		} else {
			issues[i].Severity = "error"
		}
	}
	slices.SortFunc(issues, func(a, b LintIssue) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line), strings.Compare(a.Message, b.Message),
			strings.Compare(a.Code, b.Code), strings.Compare(a.Field, b.Field),
			strings.Compare(a.RuleSource, b.RuleSource), strings.Compare(a.Severity, b.Severity))
	})
	return slices.CompactFunc(issues, func(a, b LintIssue) bool {
		return a.key(true) == b.key(true)
	})
}

func (i LintIssue) String() string {
	lvl := "ERROR"
	if i.Warning {
		lvl = "WARNING"
	}
	return fmt.Sprintf("%s %s:%d: %s", lvl, i.Path, i.Line, i.Message)
}

type LintError struct{ Issues []LintIssue }

func (e *LintError) Error() string {
	lines := make([]string, len(e.Issues))
	for i, iss := range e.Issues {
		lines[i] = iss.String()
	}
	return strings.Join(lines, "\n")
}

type LintRequest struct {
	Path        string            `json:"path,omitempty" jsonschema:"Vault-relative Markdown path. Without content, return findings attributed to this path only."`
	Content     *string           `json:"content,omitempty" jsonschema:"Proposed full Markdown for path. Check the whole vault with this proposed content in memory."`
	Drafts      map[string]string `json:"drafts,omitempty" jsonschema:"Proposed full Markdown for multiple vault-relative paths checked together in memory."`
	Incremental bool              `json:"incremental,omitempty" jsonschema:"When checking proposed content or drafts, return only findings in modified paths plus new cross-file regressions introduced by the change."`
}

func Lint(ctx context.Context, root string) ([]LintIssue, error) {
	return LintVault(ctx, root, LintRequest{})
}
func LintVault(ctx context.Context, root string, req LintRequest) ([]LintIssue, error) {
	return lintVault(ctx, root, req, nil)
}

// LintVault also checks transitions against the last accepted index.
func (store *Store) LintVault(ctx context.Context, root string, req LintRequest) ([]LintIssue, error) {
	return lintVault(ctx, root, req, store)
}
func lintVault(ctx context.Context, root string, req LintRequest, store *Store) ([]LintIssue, error) {
	if req.Path != "" || req.Content != nil {
		if err := validateNotePath(req.Path); err != nil {
			return nil, err
		}
	}
	if req.Content != nil && !utf8.ValidString(*req.Content) {
		return nil, fmt.Errorf("%w: content must be UTF-8 Markdown", ErrInvalidEdit)
	}
	if len(req.Drafts) > 0 {
		if req.Path != "" || req.Content != nil {
			return nil, fmt.Errorf("%w: drafts cannot be combined with path or content", ErrInvalidEdit)
		}
		for p, c := range req.Drafts {
			if err := validateNotePath(p); err != nil {
				return nil, err
			}
			if !utf8.ValidString(c) {
				return nil, fmt.Errorf("%w: draft content for %q must be UTF-8 Markdown", ErrInvalidEdit, p)
			}
		}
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
	for p := range req.Drafts {
		if err := checkDestination(rules, p); err != nil {
			return nil, err
		}
	}
	return rules.lintVault(ctx, dir, store, req, req.Path != "" && req.Content == nil && len(req.Drafts) == 0)
}
func diffLintIssues(before, after []LintIssue, modified map[string]bool) []LintIssue {
	counts := make(map[lintIssueKey]int)
	for _, iss := range before {
		if !modified[iss.Path] {
			counts[iss.key(false)]++
		}
	}
	out := make([]LintIssue, 0, len(after))
	for _, iss := range after {
		if modified[iss.Path] {
			out = append(out, iss)
			continue
		}
		k := iss.key(false)
		if counts[k] > 0 {
			counts[k]--
			continue
		}
		out = append(out, iss)
	}
	return finalizeLintIssues(out)
}
func (s *Schema) lintVault(ctx context.Context, dir *os.Root, store *Store, req LintRequest, onlyPath bool) ([]LintIssue, error) {
	notes, err := readVaultNotes(ctx, dir, s)
	if err != nil {
		return nil, err
	}
	base, err := store.transitionBase(ctx, s, notes)
	if err != nil {
		return nil, err
	}
	drafts := req.Drafts
	if req.Content != nil {
		drafts = map[string]string{req.Path: *req.Content}
	}
	if len(drafts) == 0 {
		if _, found := notes[req.Path]; req.Path != "" && !found {
			return nil, &fs.PathError{Op: "lint", Path: req.Path, Err: fs.ErrNotExist}
		}
		issues, err := s.lintNotes(ctx, notes)
		if len(base) > 0 {
			issues = finalizeLintIssues(append(issues, s.lintTransitions(base, notes)...))
		}
		if onlyPath {
			issues = slices.DeleteFunc(issues, func(i LintIssue) bool { return i.Path != req.Path })
		}
		return issues, err
	}
	var beforeIssues []LintIssue
	if req.Incremental {
		beforeIssues, err = s.lintNotes(ctx, notes)
		beforeIssues = append(beforeIssues, s.lintTransitions(base, notes)...)
		if err != nil {
			return nil, err
		}
	}
	modified := make(map[string]bool, len(drafts))
	previous := make(map[string]parsed, len(base)+len(drafts))
	maps.Copy(previous, base)
	for p, content := range drafts {
		modified[p] = true
		if _, accepted := previous[p]; !accepted {
			if prev, ok := notes[p]; ok {
				previous[p] = prev
			}
		}
		notes[p] = s.parseNote(p, []byte(content), false)
	}
	issues, err := s.lintNotes(ctx, notes)
	if err != nil {
		return nil, err
	}
	issues = append(issues, s.lintTransitions(previous, notes)...)
	if onlyPath {
		issues = slices.DeleteFunc(issues, func(i LintIssue) bool { return !modified[i.Path] })
		return finalizeLintIssues(issues), nil
	}
	if req.Incremental {
		delta := diffLintIssues(beforeIssues, issues, modified)
		if store != nil && s.Lint.Enforce && lintErrors(issues) != nil && lintErrors(delta) == nil {
			extra, err := store.checkSnapshotDraft(ctx, s, notes, modified)
			if err != nil {
				return nil, err
			}
			delta = finalizeLintIssues(append(delta, extra...))
		}
		return delta, nil
	}
	return finalizeLintIssues(issues), nil
}
func (store *Store) checkDrafts(ctx context.Context, dir *os.Root, s *Schema, drafts map[string]string) error {
	issues, err := s.lintVault(ctx, dir, store, LintRequest{Drafts: drafts, Incremental: s.Lint.Enforce}, !s.Lint.Enforce)
	if err != nil {
		return err
	}
	return lintErrors(issues)
}
func (s *Schema) lintTransitions(previous, current map[string]parsed) []LintIssue {
	if !s.hasTransitions {
		return nil
	}
	var issues []LintIssue
	for _, name := range slices.Sorted(maps.Keys(previous)) {
		prev := previous[name]
		cur, ok := current[name]
		if !ok {
			continue
		}
		fieldLocs := make(map[string]noteField, len(cur.fields))
		for _, f := range cur.fields {
			if f.value != nil {
				fieldLocs[normalizeKey(f.key)] = f
			}
		}
		for _, key := range slices.Sorted(maps.Keys(cur.note.Properties)) {
			rule, src, ok := s.propertyRuleWithSource(cur.entityRule, name, key)
			if !ok || len(rule.Transitions) == 0 {
				continue
			}
			prevVal, hasPrev := prev.note.Properties[key]
			if !hasPrev {
				continue
			}
			from, ok1 := prevVal.(string)
			to, ok2 := cur.note.Properties[key].(string)
			if !ok1 || !ok2 || from == to {
				continue
			}
			allowed, defined := rule.Transitions[from]
			if !defined || slices.Contains(allowed, to) {
				continue
			}
			f := fieldLocs[key]
			line := cmp.Or(f.line, 1)
			var suggestions []LintSuggestion
			for _, target := range allowed {
				suggestions = append(suggestions, LintSuggestion{Action: "replace", Field: key, Value: target, Description: fmt.Sprintf("transition %q from %q to %q", key, from, target)})
			}
			if len(suggestions) == 0 {
				suggestions = append(suggestions, LintSuggestion{Action: "replace", Field: key, Value: from, Description: fmt.Sprintf("keep terminal state %q", from)})
			}
			msg := fmt.Sprintf("property %q cannot transition from %q to %q (allowed next states: %s).", key, from, to, strings.Join(allowed, ", "))
			if len(allowed) == 0 {
				msg = fmt.Sprintf("property %q cannot transition from terminal state %q to %q.", key, from, to)
			}
			issues = append(issues, LintIssue{
				Path:        name,
				Line:        line,
				Column:      f.col,
				Code:        "invalid_transition",
				Severity:    "error",
				Message:     msg,
				Field:       key,
				Actual:      to,
				Expected:    slices.Clone(allowed),
				Suggestions: suggestions,
				RuleSource:  src,
			})
		}
	}
	return issues
}
func lintErrors(issues []LintIssue) error {
	blocked := slices.DeleteFunc(slices.Clone(issues), func(i LintIssue) bool { return i.Warning })
	if len(blocked) != 0 {
		return &LintError{Issues: finalizeLintIssues(blocked)}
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
func resolveDeclaration(idx lookup, l *Link) (src, dst, status string) {
	src = l.Origin
	dst, status = idx.resolve(src, l.Kind, l.Raw)
	if l.Kind == "outline" {
		src, _ = idx.resolve(l.Origin, "wikilink", l.RawSource)
	}
	return
}
func (s *Schema) lintNotes(ctx context.Context, notes map[string]parsed) ([]LintIssue, error) {
	return s.lintResolved(ctx, notes, noteDestinations(notes))
}
func (s *Schema) enforceArchive(ctx context.Context, dir *os.Root, req ArchiveRequest, raw []byte) error {
	notes, err := readVaultNotes(ctx, dir, s)
	if err != nil {
		return err
	}
	before := noteDestinations(notes)
	beforeIssues, err := s.lintResolved(ctx, notes, before)
	if err != nil {
		return err
	}
	delete(notes, req.Path)
	notes[req.Destination] = s.parseNote(req.Destination, raw, false)
	after := noteDestinations(notes)
	afterIssues, err := s.lintResolved(ctx, notes, after)
	if err != nil {
		return err
	}
	issues := diffLintIssues(beforeIssues, afterIssues, map[string]bool{req.Destination: true})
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
		for _, l := range notes[name].note.Links {
			if l.Kind == "outline" {
				continue
			}
			want, st := before.resolve(origin, l.Kind, l.Raw)
			if st != "resolved" {
				continue
			}
			if want == req.Path {
				want = req.Destination
			}
			if got, st := after.resolve(name, l.Kind, l.Raw); st != "resolved" || got != want {
				issues = append(issues, LintIssue{Path: origin, Line: l.line, Code: "link", Message: fmt.Sprintf("moving %q to %q would break or redirect link %q. Expected target %q.", req.Path, req.Destination, l.Raw, want)})
			}
		}
	}
	return lintErrors(issues)
}

var assetExtensions = map[string]bool{".pdf": true, ".epub": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".svg": true, ".m4a": true, ".mp3": true, ".wav": true, ".mp4": true,
	".mov": true, ".zip": true, ".csv": true, ".xlsx": true, ".docx": true, ".pptx": true,
}

func isNoteLink(kind, raw string) bool {
	t, _, _ := strings.Cut(strings.TrimSpace(raw), "#")
	t, _, _ = strings.Cut(t, "?")
	t = strings.TrimSpace(t)
	switch kind {
	case "embed", "wikilink", "property":
		return !assetExtensions[strings.ToLower(path.Ext(t))]
	case "markdown":
		return t != "" && !externalURL.MatchString(t) && !strings.HasPrefix(t, "//") && markdownPath(t)
	default:
		return true
	}
}
func (s *Schema) lintResolved(ctx context.Context, notes map[string]parsed, idx lookup) ([]LintIssue, error) {
	names := slices.Sorted(maps.Keys(notes))
	issues, err := s.lintPaths(notes, names)
	if err != nil {
		return nil, err
	}
	checks := make(cycleChecks)
	superseded := map[string]string{}
	if s.SupersessionRelation != "" {
		for _, p := range notes {
			for i := range p.note.Links {
				l := &p.note.Links[i]
				if l.Relation == s.SupersessionRelation && (l.Kind == "property" || l.Kind == "outline") {
					if src, dst, st := resolveDeclaration(idx, l); st == "resolved" && src != "" && dst != "" && src != dst {
						if prev, exists := superseded[dst]; !exists || src < prev {
							superseded[dst] = src
						}
					}
				}
			}
		}
	}
	type uniqueEntry struct {
		path, src string
		line, col int
		val       any
	}
	uniqueSeen := make(map[[2]string][]uniqueEntry)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := notes[name]
		issues = append(issues, s.lintFields(p)...)
		fieldLocs := make(map[string]noteField, len(p.fields))
		for _, f := range p.fields {
			if f.value != nil {
				fieldLocs[normalizeKey(f.key)] = f
			}
		}
		for _, key := range slices.Sorted(maps.Keys(p.note.Properties)) {
			rule, src, ok := s.propertyRuleWithSource(p.entityRule, name, key)
			if !ok || !rule.Unique {
				continue
			}
			val := p.note.Properties[key]
			f := fieldLocs[key]
			k := [2]string{key, fmt.Sprintf("%T:%v", val, val)}
			uniqueSeen[k] = append(uniqueSeen[k], uniqueEntry{path: name, src: src, line: cmp.Or(f.line, 1), col: f.col, val: val})
		}
		exLinks := make(map[string][]*Link)
		for i := range p.note.Links {
			l := &p.note.Links[i]
			if !isNoteLink(l.Kind, l.Raw) {
				continue
			}
			src, dst, st := resolveDeclaration(idx, l)
			if st != "resolved" || src == "" {
				msg := fmt.Sprintf("wikilink [[%s]] is %s. Use an existing vault-relative Markdown path.", l.Raw, st)
				actual := l.Raw
				if l.Kind == "markdown" {
					msg = fmt.Sprintf("Markdown link %q is %s. Use an existing vault-relative Markdown path.", l.Raw, st)
				} else if src == "" {
					msg = fmt.Sprintf("outline child [[%s]] could not be resolved. Use an existing vault-relative Markdown path.", l.RawSource)
					actual = l.RawSource
				}
				issues = append(issues, LintIssue{Path: name, Line: l.line, Code: "link", Message: msg, Actual: actual})
				continue
			}
			if l.Fragment != "" {
				if fs, _ := fragmentLocation(idx.headings[dst], l.Fragment); fs == "missing" || fs == "ambiguous" {
					expectedHeadings := make([]string, 0, len(idx.headings[dst]))
					var suggestions []LintSuggestion
					closest, dist := "", 4
					for _, h := range idx.headings[dst] {
						expectedHeadings = append(expectedHeadings, h.Text)
						if d := editDistance(strings.ToLower(l.Fragment), strings.ToLower(h.Text)); d < dist {
							closest, dist = h.Text, d
						}
					}
					if closest != "" {
						suggestions = append(suggestions, LintSuggestion{Action: "replace", Value: "#" + closest, Description: fmt.Sprintf("use heading #%s in %s", closest, dst)})
					}
					issues = append(issues, LintIssue{
						Path:        name,
						Line:        l.line,
						Code:        "fragment",
						Message:     fmt.Sprintf("heading fragment #%s in %q is %s.", l.Fragment, dst, fs),
						Actual:      l.Fragment,
						Expected:    expectedHeadings,
						Suggestions: suggestions,
					})
				}
			}
			if superseded[src] == "" && superseded[dst] != "" && l.Relation != s.SupersessionRelation {
				replacement := superseded[dst]
				issues = append(issues, LintIssue{
					Path:        name,
					Line:        l.line,
					Code:        "stale_link",
					Warning:     true,
					Message:     fmt.Sprintf("link to superseded note %q. Update it to point to the newer replacement.", dst),
					Actual:      dst,
					Expected:    replacement,
					Suggestions: []LintSuggestion{{Action: "update_link", Value: "[[" + replacement + "]]", Description: fmt.Sprintf("update link from %s to %s", dst, replacement)}},
					RuleSource:  schemaFilename,
				})
			}
			if l.Kind != "property" && l.Kind != "outline" {
				continue
			}
			rule, defined := s.relations[l.Relation]
			if src == dst && l.Relation == s.SupersessionRelation && !(l.IsHierarchy || (defined && rule.Acyclic)) {
				issues = append(issues, LintIssue{Path: name, Line: l.line, Code: "self_relation", Message: fmt.Sprintf("relation %q cannot reference the note itself (%q).", l.Relation, src), Field: l.Relation, Actual: src, RuleSource: schemaFilename})
				continue
			}
			if l.IsHierarchy {
				checks.add(cycleKey{scope: l.TreeScope}, src, dst, l)
			}
			if !defined {
				continue
			}
			from, to := notes[src].note.Entity, notes[dst].note.Entity
			checkEnd := func(ent string, allowed StringOrSlice, action, lbl string) {
				if !allowsEntity(allowed, ent) {
					names := s.relationNames(from, func(r RelationRule) bool { return allowsEntity(r.To, to) })
					alt := fmt.Sprintf("Choose a permitted endpoint entity. The schema declares no relations from %q to %q.", from, to)
					var suggestions []LintSuggestion
					if len(names) > 0 {
						alt = fmt.Sprintf("Allowed relations from %q to %q: %s.", from, to, strings.Join(names, ", "))
						for _, rn := range names {
							suggestions = append(suggestions, LintSuggestion{Action: "replace_relation", Field: l.Relation, Value: rn, Description: fmt.Sprintf("use relation %q (%s -> %s)", rn, from, to)})
						}
					}
					issues = append(issues, LintIssue{
						Path:        name,
						Line:        l.line,
						Code:        "relation_endpoint",
						Message:     fmt.Sprintf("relation %q cannot %s entity %q (allowed %s: %s). %s", rule.Name, action, ent, lbl, strings.Join(allowed, ", "), alt),
						Field:       rule.Name,
						Actual:      ent,
						Expected:    slices.Clone([]string(allowed)),
						Suggestions: suggestions,
						RuleSource:  schemaFilename,
					})
				}
			}
			checkEnd(from, rule.From, "originate from", "sources")
			checkEnd(to, rule.To, "target", "targets")
			if rule.ExclusiveGroup != "" && l.Kind == "property" && src == name {
				exLinks[rule.ExclusiveGroup] = append(exLinks[rule.ExclusiveGroup], l)
			}
			if rule.Acyclic {
				checks.add(cycleKey{relation: l.Relation}, src, dst, l)
			}
		}
		for grp, links := range exLinks {
			if len(links) > 1 {
				names := make([]string, len(links))
				for i, l := range links {
					names[i] = l.Relation
				}
				opts := s.relationNames(p.note.Entity, func(r RelationRule) bool { return r.ExclusiveGroup == grp })
				fix := "Remove the links in this group."
				if len(opts) > 0 {
					fix = fmt.Sprintf("Keep at most one link using [%s].", strings.Join(opts, ", "))
				}
				issues = append(issues, LintIssue{
					Path:       name,
					Line:       links[1].line,
					Code:       "exclusive_group",
					Message:    fmt.Sprintf("conflicting relations in exclusive_group %q: %s. %s", grp, strings.Join(names, ", "), fix),
					Field:      links[1].Relation,
					Actual:     names,
					Expected:   opts,
					RuleSource: schemaFilename,
				})
			}
		}
	}
	err = checks.visit(ctx, func(key cycleKey, g *diagnosticGraph, comp []string) error {
		cycle, err := g.cyclePath(ctx, comp)
		if err != nil {
			return err
		}
		l := g.locations[[2]string{cycle[0], cycle[1]}]
		msg := fmt.Sprintf("%s cycle %s.", l.Relation, strings.Join(cycle, " -> "))
		if key.scope != "" {
			msg += fmt.Sprintf(" Tree scope: %q.", key.scope)
		}
		issues = append(issues, LintIssue{
			Path:       l.Origin,
			Line:       l.line,
			Code:       "cycle",
			Message:    msg + " Remove or redirect a declaration on the cycle.",
			Field:      l.Relation,
			Actual:     cycle,
			RuleSource: schemaFilename,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for k, entries := range uniqueSeen {
		if len(entries) <= 1 {
			continue
		}
		propKey := k[0]
		for i, e := range entries {
			other := entries[0].path
			if i == 0 {
				other = entries[1].path
			}
			issues = append(issues, LintIssue{
				Path:       e.path,
				Line:       e.line,
				Column:     e.col,
				Code:       "unique_property",
				Severity:   "error",
				Message:    fmt.Sprintf("property %q value %v must be unique across the vault (conflicts with %q).", propKey, e.val, other),
				Field:      propKey,
				Actual:     e.val,
				RuleSource: e.src,
			})
		}
	}
	return finalizeLintIssues(issues), nil
}
func (s *Schema) allowsKey(name, key string) bool {
	if s.allowedKeys[key] {
		return true
	}
	for _, scope := range s.scopedConstraints {
		if scope.allowedKeys[key] && pathInDir(name, scope.Dir) {
			return true
		}
	}
	return false
}
func (s *Schema) lintFields(p parsed) []LintIssue {
	name := p.note.Path
	issues := slices.Clone(p.propertyIssues)
	if p.frontmatterIssue != nil {
		issues = append(issues, *p.frontmatterIssue)
	}
	fields := make(map[string]noteField)
	for _, f := range p.fields {
		key := normalizeKey(f.key)
		_, seen := fields[key]
		if seen && f.value != nil {
			issues = append(issues, LintIssue{Path: name, Line: f.line, Column: f.col, Code: "duplicate_key", Field: f.key, Message: fmt.Sprintf("duplicate frontmatter key %q. Combine its values into one field.", f.key)})
		}
		if f.value != nil || !seen {
			fields[key] = f
		}
		if _, src, typed := s.propertyRuleWithSource(p.entityRule, name, key); typed && f.value == nil {
			issues = append(issues, LintIssue{Path: name, Line: f.line, Code: "property_value", Field: key, RuleSource: src, Message: fmt.Sprintf("property %q must be set in YAML frontmatter", f.key)})
		}
		if s.Lint.Enforce && !s.allowsKey(name, key) {
			closest := s.closestKey(key)
			var suggestions []LintSuggestion
			hint := "See wuwei schema prompt for allowed keys."
			if closest != "" {
				hint = fmt.Sprintf("Did you mean %q?", closest)
				suggestions = append(suggestions, LintSuggestion{Action: "replace_key", Field: f.key, Value: closest, Description: fmt.Sprintf("rename key %q to %q", f.key, closest)})
			}
			issues = append(issues, LintIssue{
				Path:        name,
				Line:        f.line,
				Column:      f.col,
				Code:        "unknown_key",
				Field:       f.key,
				Actual:      f.key,
				Suggestions: suggestions,
				RuleSource:  schemaFilename,
				Message:     fmt.Sprintf("unknown property key %q. %s", f.key, hint),
			})
		}
		if _, rel := s.relations[key]; rel {
			if f.value != nil && !validRelationValue(f.value) {
				issues = append(issues, LintIssue{Path: name, Line: f.line, Column: f.col, Code: "relation_value", Field: key, RuleSource: schemaFilename, Message: fmt.Sprintf("relation %q needs a quoted wikilink or a list of quoted wikilinks, for example %q.", f.key, "[[Target]]")})
			} else if f.value == nil && !f.hasTarget {
				issues = append(issues, LintIssue{Path: name, Line: f.line, Code: "relation_value", Field: key, RuleSource: schemaFilename, Message: fmt.Sprintf("relation %q needs a wikilink, for example %s:: [[Target]].", f.key, f.key)})
			}
		}
	}
	if f := fields["entity"]; f.value != nil {
		v := f.value.Value
		if normalizeKey(v) != p.note.Entity && (p.entityRule == nil || p.entityRule.Match.Frontmatter == nil ||
			p.entityRule.Match.Frontmatter.Key != "entity" || p.entityRule.Match.Frontmatter.Equals != v) {
			issues = append(issues, LintIssue{
				Path:       name,
				Line:       f.line,
				Column:     f.col,
				Code:       "entity",
				Field:      "entity",
				Actual:     v,
				Expected:   slices.Clone(s.entityNames),
				RuleSource: schemaFilename,
				Message:    fmt.Sprintf("no matching entity for %q. Check the allowed entities and their match conditions: %s.", v, strings.Join(s.entityNames, ", ")),
			})
		}
	}
	if r := p.entityRule; r != nil {
		ruleSrc := r.source
		for _, k := range r.RequiredKeys {
			if !hasNonEmptyField(fields, k) {
				var sugVal any = ""
				if pr, ok := s.propertyRule(r, name, k); ok {
					sugVal = pr.scaffoldValue(pr.example())
				}
				issues = append(issues, LintIssue{
					Path:        name,
					Line:        1,
					Code:        "required_key",
					Field:       k,
					Expected:    "nonempty",
					Suggestions: []LintSuggestion{{Action: "add_field", Field: k, Value: sugVal, Description: fmt.Sprintf("add frontmatter field %q", k)}},
					RuleSource:  ruleSrc,
					Message:     fmt.Sprintf("%s requires a nonempty frontmatter key %q.", r.Entity, k),
				})
			}
		}
		for _, want := range r.RequiredHeadings {
			if !slices.ContainsFunc(p.note.Headings, func(h Heading) bool { return strings.EqualFold(strings.TrimSpace(h.Text), want) }) {
				issues = append(issues, LintIssue{
					Path:        name,
					Line:        1,
					Code:        "required_heading",
					Expected:    want,
					Suggestions: []LintSuggestion{{Action: "add_heading", Value: "## " + want, Description: fmt.Sprintf("add heading %q", want)}},
					RuleSource:  ruleSrc,
					Message:     fmt.Sprintf("%s requires a Markdown heading %q.", r.Entity, want),
				})
			}
		}
		if len(r.ProtectedBlocks) > 0 {
			body := "\n" + strings.ReplaceAll(p.note.Content, "\r\n", "\n") + "\n"
			for blk, content := range r.ProtectedBlocks {
				begin, end := blockMarkers(blk)
				blockText := protectedBlock(blk, content)
				if !strings.Contains(body, "\n"+blockText+"\n") || p.protectedMarkers[begin] != 1 || p.protectedMarkers[end] != 1 {
					issues = append(issues, LintIssue{
						Path:        name,
						Line:        1,
						Code:        "protected_block",
						Field:       blk,
						Suggestions: []LintSuggestion{{Action: "restore_block", Field: blk, Value: blockText, Description: fmt.Sprintf("restore protected block %q", blk)}},
						RuleSource:  ruleSrc,
						Message:     fmt.Sprintf("missing or modified protected block %q. Restore it from schema.yaml.", blk),
					})
				}
			}
		}
		issues = append(issues, s.lintConditionalConstraints(p, fields, r.Constraints, ruleSrc)...)
	}
	issues = append(issues, s.lintConditionalConstraints(p, fields, s.Constraints, schemaFilename)...)
	for _, scope := range s.scopedConstraints {
		if pathInDir(name, scope.Dir) {
			issues = append(issues, s.lintConditionalConstraints(p, fields, scope.Constraints, sourceFileForDir(scope.Dir))...)
		}
	}
	return issues
}
func (s *Schema) lintConditionalConstraints(p parsed, fields map[string]noteField, constraints []ConditionalConstraint, ruleSrc string) []LintIssue {
	if len(constraints) == 0 {
		return nil
	}
	name := p.note.Path
	var issues []LintIssue
	matchesWhen := func(when map[string]string) bool {
		for k, want := range when {
			if val, ok := p.note.Properties[k]; ok {
				if fmt.Sprint(val) != want {
					return false
				}
				continue
			}
			f, ok := fields[k]
			if !ok || f.value == nil || f.value.Kind != yaml.ScalarNode || f.value.Value != want {
				return false
			}
		}
		return true
	}
	for _, c := range constraints {
		if !matchesWhen(c.When) {
			continue
		}
		for _, reqKey := range c.Require {
			if !hasNonEmptyField(fields, reqKey) {
				var sugVal any = ""
				if pr, ok := s.propertyRule(p.entityRule, name, reqKey); ok {
					sugVal = pr.scaffoldValue(pr.example())
				}
				msg := c.Message
				if msg == "" {
					msg = fmt.Sprintf("conditional constraint (%s) requires a nonempty frontmatter key %q.", formatConstraintSpec(c), reqKey)
				}
				issues = append(issues, LintIssue{
					Path:        name,
					Line:        1,
					Code:        "conditional_required",
					Field:       reqKey,
					Expected:    "nonempty",
					Suggestions: []LintSuggestion{{Action: "add_field", Field: reqKey, Value: sugVal, Description: fmt.Sprintf("add required field %q", reqKey)}},
					RuleSource:  ruleSrc,
					Message:     msg,
				})
			}
		}
		for _, forbKey := range c.Forbid {
			if hasNonEmptyField(fields, forbKey) {
				f := fields[forbKey]
				msg := c.Message
				if msg == "" {
					msg = fmt.Sprintf("conditional constraint (%s) forbids frontmatter key %q.", formatConstraintSpec(c), forbKey)
				}
				issues = append(issues, LintIssue{
					Path:        name,
					Line:        cmp.Or(f.line, 1),
					Column:      f.col,
					Code:        "conditional_forbidden",
					Field:       forbKey,
					Actual:      yamlNodeActual(f.value),
					Suggestions: []LintSuggestion{{Action: "remove_field", Field: forbKey, Description: fmt.Sprintf("remove forbidden field %q", forbKey)}},
					RuleSource:  ruleSrc,
					Message:     msg,
				})
			}
		}
	}
	return issues
}
func hasNonEmptyField(fields map[string]noteField, k string) bool {
	f := fields[k]
	if f.value == nil || f.value.ShortTag() == "!!null" {
		return false
	}
	if f.value.Kind == yaml.ScalarNode && strings.TrimSpace(f.value.Value) == "" {
		return false
	}
	if (f.value.Kind == yaml.SequenceNode || f.value.Kind == yaml.MappingNode) && len(f.value.Content) == 0 {
		return false
	}
	return true
}
func validRelationValue(v *yaml.Node) bool {
	nodes := []*yaml.Node{v}
	if v.Kind == yaml.SequenceNode {
		nodes = v.Content
	}
	for _, n := range nodes {
		var test Note
		if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" {
			appendProperty(&test, "", "", false, "", n.Value, 0)
		}
		if len(test.Links) == 0 {
			return false
		}
	}
	return true
}
func (s *Schema) closestKey(key string) string {
	closest, dist := "", 4
	for _, allowed := range slices.Sorted(maps.Keys(s.allowedKeys)) {
		if d := editDistance(key, allowed); d < dist {
			closest, dist = allowed, d
		}
	}
	return closest
}
func editDistance(a, b string) int {
	l, r := []rune(a), []rune(b)
	row := make([]int, len(r)+1)
	for i := range row {
		row[i] = i
	}
	for i, x := range l {
		diag := row[0]
		row[0] = i + 1
		for j, y := range r {
			cost := 0
			if x != y {
				cost = 1
			}
			row[j+1], diag = min(row[j]+1, row[j+1]+1, diag+cost), row[j+1]
		}
	}
	return row[len(r)]
}
func blockMarkers(name string) (string, string) {
	return "<!-- wuwei:" + name + " -->", "<!-- /wuwei:" + name + " -->"
}
func protectedBlock(name, content string) string {
	b, e := blockMarkers(name)
	return b + "\n" + strings.TrimRight(content, "\n") + "\n" + e
}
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
func Doctor(ctx context.Context, root string) ([]LintIssue, error) {
	dir, rules, err := openVault(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	notes, err := readVaultNotes(ctx, dir, rules)
	if err != nil {
		return nil, err
	}
	idx := noteDestinations(notes)
	connected := make(map[string]bool)
	for _, p := range notes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for i := range p.note.Links {
			if src, dst, st := resolveDeclaration(idx, &p.note.Links[i]); st == "resolved" && src != "" && src != dst {
				connected[src], connected[dst] = true, true
			}
		}
	}
	var issues []LintIssue
	for _, name := range slices.Sorted(maps.Keys(notes)) {
		if !connected[name] {
			issues = append(issues, LintIssue{Path: name, Line: 1, Warning: true, Severity: "warning", Code: "isolated", Message: "isolated note. Review whether it needs a link or can be archived."})
		}
	}
	return issues, ctx.Err()
}
func NewFindings(ctx context.Context, root, revision string, current []LintIssue) ([]LintIssue, error) {
	files, err := revisionFiles(ctx, root, revision)
	if err != nil {
		return nil, err
	}
	raw := files[schemaFilename]
	filter, err := compileIgnoreFilter(raw)
	if err != nil {
		return nil, err
	}
	var locals []localSchemaFile
	for name, data := range files {
		if name == ".wuwei/schema.yaml" || (name != schemaFilename && path.Base(name) == schemaFilename && !filter.IsIgnored(name)) {
			locals = append(locals, localSchemaFile{dir: path.Dir(name), raw: data})
		}
	}
	sortSchemas(locals)
	rules, err := compileSchemas(raw, locals)
	if err != nil {
		return nil, fmt.Errorf("schema at %s: %w", revision, err)
	}
	rules.bindPathBaselines(root)
	notes := make(map[string]parsed)
	for name, data := range files {
		if markdownPath(name) && !rules.IsIgnored(name) && utf8.Valid(data) {
			notes[name] = rules.parseNote(name, data, false)
		}
	}
	before, err := rules.lintNotes(ctx, notes)
	if err != nil {
		return nil, err
	}
	counts := make(map[lintIssueKey]int)
	for _, iss := range before {
		counts[iss.key(false)]++
	}
	return slices.DeleteFunc(current, func(iss LintIssue) bool {
		k := iss.key(false)
		counts[k]--
		return counts[k] >= 0
	}), nil
}
func revisionFiles(ctx context.Context, root, revision string) (map[string][]byte, error) {
	git := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(stderr.String()))
		}
		return out, nil
	}
	commit, err := git("rev-parse", "--verify", "--end-of-options", revision+"^{commit}")
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(string(commit))
	names, err := git("ls-tree", "-rz", "--name-only", id)
	if err != nil {
		return nil, err
	}
	patterns := make(map[string]bool)
	for nm := range strings.SplitSeq(string(names), "\x00") {
		if markdownPath(nm) {
			patterns["*"+path.Ext(nm)] = true
		} else if path.Base(nm) == schemaFilename {
			patterns["*"+schemaFilename] = true
		}
	}
	files := make(map[string][]byte)
	if len(patterns) == 0 {
		return files, nil
	}
	data, err := git(append([]string{"archive", "--format=tar", id, "--"}, slices.Sorted(maps.Keys(patterns))...)...)
	if err != nil {
		return nil, err
	}
	r := tar.NewReader(bytes.NewReader(data))
	for {
		entry, err := r.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if entry.Typeflag != tar.TypeReg || !fs.ValidPath(entry.Name) {
			continue
		}
		if files[entry.Name], err = io.ReadAll(r); err != nil {
			return nil, err
		}
	}
}

type DiagnoseRequest struct {
	Limit int `json:"limit,omitempty" jsonschema:"Maximum findings in each category, 1 to 1000 (default 100)"`
}
type Findings[T any] struct {
	Total int `json:"total"`
	Items []T `json:"items"`
}

func (f *Findings[T]) add(item T, limit int) {
	f.Total++
	if len(f.Items) < limit {
		f.Items = append(f.Items, item)
	}
}

type Diagnosis struct {
	GraphRevision   int64                    `json:"graph_revision"`
	LinkIssues      Findings[LinkIssue]      `json:"link_issues"`
	HierarchyCycles Findings[HierarchyCycle] `json:"hierarchy_cycles"`
	RelationCycles  Findings[RelationCycle]  `json:"relation_cycles"`
	IsolatedNotes   Findings[Node]           `json:"isolated_notes"`
	StaleLinks      Findings[LinkIssue]      `json:"stale_links"`
}
type LinkIssue struct {
	Origin         string `json:"origin"`
	Ordinal        int64  `json:"ordinal"`
	Source         string `json:"source,omitempty"`
	RawSource      string `json:"raw_source,omitempty"`
	Raw            string `json:"raw"`
	Target         string `json:"target,omitempty"`
	Relation       string `json:"relation"`
	Status         string `json:"status"`
	Fragment       string `json:"fragment,omitempty"`
	FragmentStatus string `json:"fragment_status,omitempty"`
}
type HierarchyCycle struct {
	TreeScope string   `json:"tree_scope"`
	Paths     []string `json:"paths"`
}
type RelationCycle struct {
	Relation string   `json:"relation"`
	Paths    []string `json:"paths"`
}

func (s *Store) DiagnoseVault(ctx context.Context, root string, req DiagnoseRequest) (Diagnosis, error) {
	if req.Limit == 0 {
		req.Limit = 100
	}
	if req.Limit < 1 || req.Limit > 1000 {
		return Diagnosis{}, invalid("limit must be between 1 and 1000")
	}
	report := Diagnosis{LinkIssues: Findings[LinkIssue]{Items: []LinkIssue{}}, HierarchyCycles: Findings[HierarchyCycle]{Items: []HierarchyCycle{}},
		RelationCycles: Findings[RelationCycle]{Items: []RelationCycle{}}, IsolatedNotes: Findings[Node]{Items: []Node{}},
		StaleLinks: Findings[LinkIssue]{Items: []LinkIssue{}}}
	dir, rules, err := openVault(root)
	if err != nil {
		return Diagnosis{}, err
	}
	defer dir.Close()
	g, err := s.ensureFresh(ctx)
	if err != nil {
		return Diagnosis{}, err
	}
	report.GraphRevision = g.revision
	checks := make(cycleChecks)
	for i := range g.docs {
		if err := ctx.Err(); err != nil {
			return Diagnosis{}, err
		}
		d := &g.docs[i]
		p := d.Path
		connected := slices.ContainsFunc(g.in[p], func(e graphEdge) bool { return e.target != p })
		for _, e := range g.out[p] {
			connected = connected || e.target != p
			k := e.kind.Value()
			if k.isHierarchy {
				checks.add(cycleKey{scope: k.scope}, p, e.target, nil)
			}
			if (k.isProperty || k.hierarchy != "") && rules.relations[k.relation].Acyclic {
				checks.add(cycleKey{relation: k.relation}, p, e.target, nil)
			}
		}
		if !connected {
			report.IsolatedNotes.add(d.Node, req.Limit)
		}
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Diagnosis{}, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, dbsql.DiagnosticLinks, g.supersessionRelation)
	if err != nil {
		return Diagnosis{}, err
	}
	for rows.Next() {
		var iss LinkIssue
		var kind string
		var stale bool
		if err := rows.Scan(&iss.Origin, &iss.Ordinal, &iss.Source, &iss.RawSource, &iss.Raw, &iss.Target, &iss.Relation, &kind, &iss.Status, &iss.Fragment, &iss.FragmentStatus, &stale); err != nil {
			rows.Close()
			return Diagnosis{}, err
		}
		if iss.Status == "missing" && !isNoteLink(kind, iss.Raw) {
			continue
		}
		if stale {
			report.StaleLinks.add(iss, req.Limit)
		}
		if iss.Status != "resolved" || iss.FragmentStatus == "missing" || iss.FragmentStatus == "ambiguous" {
			report.LinkIssues.add(iss, req.Limit)
		}
	}
	rows.Close()
	if err := errors.Join(rows.Err(), tx.Commit()); err != nil {
		return Diagnosis{}, err
	}
	err = checks.visit(ctx, func(key cycleKey, dg *diagnosticGraph, comp []string) error {
		if key.relation == "" {
			if len(report.HierarchyCycles.Items) < req.Limit {
				comp = slices.Clone(comp)
				slices.Sort(comp)
			}
			report.HierarchyCycles.add(HierarchyCycle{TreeScope: key.scope, Paths: comp}, req.Limit)
			return nil
		}
		var paths []string
		if len(report.RelationCycles.Items) < req.Limit {
			var err error
			if paths, err = dg.cyclePath(ctx, comp); err != nil {
				return err
			}
		}
		report.RelationCycles.add(RelationCycle{Relation: key.relation, Paths: paths}, req.Limit)
		return nil
	})
	return report, errors.Join(err, ctx.Err())
}

type cycleKey struct{ relation, scope string }
type cycleChecks map[cycleKey]*diagnosticGraph
type diagnosticGraph struct {
	out, in   map[string][]string
	locations map[[2]string]*Link
}

func (c cycleChecks) add(key cycleKey, source, target string, link *Link) {
	g := c[key]
	if g == nil {
		g = &diagnosticGraph{out: make(map[string][]string), in: make(map[string][]string)}
		c[key] = g
	}
	if link != nil {
		if g.locations == nil {
			g.locations = make(map[[2]string]*Link)
		}
		edge := [2]string{source, target}
		if g.locations[edge] != nil {
			return
		}
		g.locations[edge] = link
	}
	g.out[source] = append(g.out[source], target)
	g.in[target] = append(g.in[target], source)
}
func (c cycleChecks) visit(ctx context.Context, visit func(cycleKey, *diagnosticGraph, []string) error) error {
	keys := slices.SortedFunc(maps.Keys(c), func(a, b cycleKey) int {
		return cmp.Or(cmp.Compare(a.relation, b.relation), cmp.Compare(a.scope, b.scope))
	})
	ident := func(p string) string { return p }
	for _, key := range keys {
		g := c[key]
		var order []string
		if _, err := depthFirst(ctx, slices.Sorted(maps.Keys(g.out)), g.out, ident, func(ps []string) error { order = append(order, ps...); return nil }); err != nil {
			return err
		}
		slices.Reverse(order)
		if _, err := depthFirst(ctx, order, g.in, ident, func(comp []string) error {
			if len(comp) > 1 || slices.Contains(g.out[comp[0]], comp[0]) {
				return visit(key, g, comp)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
func depthFirst[E any](ctx context.Context, roots []string, edges map[string][]E, target func(E) string, finish func([]string) error) ([]string, error) {
	pos := make(map[string]int, len(roots))
	var stack, tree []string
	var next []int
	for _, root := range roots {
		if _, seen := pos[root]; seen {
			continue
		}
		stack, next = append(stack, root), append(next, 0)
		pos[root] = 0
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			i := len(stack) - 1
			p := stack[i]
			out := edges[p]
			if next[i] == len(out) {
				if finish != nil {
					tree = append(tree, p)
				}
				pos[p] = -1
				stack, next = stack[:i], next[:i]
				continue
			}
			child := target(out[next[i]])
			next[i]++
			if child == "" {
				continue
			}
			if at, seen := pos[child]; !seen {
				pos[child] = len(stack)
				stack, next = append(stack, child), append(next, 0)
			} else if at >= 0 && finish == nil {
				return append(slices.Clone(stack[at:]), child), nil
			}
		}
		if finish != nil {
			if err := finish(tree); err != nil {
				return nil, err
			}
			tree = tree[:0]
		}
	}
	return []string{}, nil
}
func (g *diagnosticGraph) cyclePath(ctx context.Context, comp []string) ([]string, error) {
	start := slices.Min(comp)
	prev := make(map[string]string, len(comp))
	for _, p := range comp {
		prev[p] = ""
	}
	queue := []string{start}
	for i := 0; i < len(queue); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := queue[i]
		for _, nxt := range g.out[p] {
			if nxt == start {
				cycle := []string{start}
				for n := p; n != start; n = prev[n] {
					cycle = append(cycle, n)
				}
				cycle = append(cycle, start)
				slices.Reverse(cycle)
				return cycle, nil
			}
			if pr, member := prev[nxt]; member && pr == "" {
				prev[nxt] = p
				queue = append(queue, nxt)
			}
		}
	}
	return nil, fmt.Errorf("cyclic component has no path through %q", start)
}
