// Package kanban synchronizes indexed tasks and Obsidian Kanban boards.
package kanban

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"go.abhg.dev/goldmark/wikilink"
	"gopkg.in/yaml.v3"

	"theforest/cli/ent"
	"theforest/cli/ent/note"
	"theforest/cli/ent/predicate"
	"theforest/cli/ent/relationedge"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
	"theforest/cli/internal/vaultlock"
)

type SyncReport struct {
	KanbanPath   string         `json:"kanban_path"`
	TotalTasks   int            `json:"total_tasks"`
	CountsByLane map[string]int `json:"counts_by_lane"`
	Changed      bool           `json:"changed"`
}

func namedLane(cfg model.KanbanConfig, name string) (model.KanbanLaneConfig, bool) {
	name = strings.TrimSpace(name)
	for _, lane := range cfg.Lanes {
		if strings.EqualFold(strings.TrimSpace(lane.Name), name) {
			return lane, true
		}
	}
	return model.KanbanLaneConfig{}, false
}

func laneFor(cfg model.KanbanConfig, status string) (model.KanbanLaneConfig, string) {
	status = strings.TrimSpace(status)
	matches := func(value string) bool {
		return status != "" && strings.EqualFold(strings.TrimSpace(value), status)
	}
	for _, lane := range cfg.Lanes {
		if matches(lane.Status) {
			return lane, ""
		}
	}
	for _, lane := range cfg.Lanes {
		if lane.MatchesStatus(status) {
			return lane, ""
		}
	}
	lane, _ := namedLane(cfg, cfg.DefaultLane)
	return lane, status
}

var linkEscapes = strings.NewReplacer("%", "%25", "#", "%23", "?", "%3F",
	"<", "%3C", ">", "%3E", "&", "&amp;", "\r", "%0D", "\n", "%0A", "\t", "%09")

// RelativeMarkdownLink returns a Markdown link destination relative to the
// source file's directory. Vault paths use the same separators on every OS.
func RelativeMarkdownLink(fromFileRel string, toFileRel string) string {
	from := strings.Split(parser.NormalizeRelPath(fromFileRel), "/")
	dirs := from[:len(from)-1]
	to := strings.Split(parser.NormalizeRelPath(toFileRel), "/")
	for len(dirs) > 0 && len(to) > 1 && dirs[0] == to[0] {
		dirs, to = dirs[1:], to[1:]
	}
	dest := linkEscapes.Replace(strings.Repeat("../", len(dirs)) + strings.Join(to, "/"))
	if strings.ContainsAny(dest, "()") || strings.IndexFunc(dest, unicode.IsSpace) >= 0 {
		return "<" + dest + ">"
	}
	return dest
}

type datedLink struct {
	note *ent.Note
	date time.Time
}

func (latest *datedLink) consider(n *ent.Note) {
	date := model.WorkflowDate(n.Kind, n.CreatedAt, n.UpdatedAt, n.Headings, n.Summary)
	if latest.note == nil || date.After(latest.date) || date.Equal(latest.date) && n.RelPath > latest.note.RelPath {
		*latest = datedLink{n, date}
	}
}

type attachments struct {
	sprint        *ent.Note
	evidenceCount int
	firstEvidence string
	handoff       datedLink
	approval      datedLink
}

func belongsTo(parent ...predicate.Note) predicate.Note {
	return note.HasOutgoingEdgesWith(relationedge.RelationEQ(model.RelationBelongsTo), relationedge.HasToNoteWith(parent...))
}

// Include indirect membership through each successive level of the hierarchy.
func throughParents(member predicate.Note, kinds ...model.NodeKind) predicate.Note {
	for _, kind := range kinds {
		member = note.Or(member, belongsTo(note.KindEQ(kind), member))
	}
	return member
}

func matchesRef(ref string) predicate.Note {
	return note.Or(note.NoteIDEQ(ref), note.RelPathEQ(ref), note.RecordKeyEQ(ref))
}

// Read tasks and their resolved workflow edges in one snapshot. Page the
// edges so Ent's eager loading stays within SQLite's bind-parameter limit.
func boardNotes(ctx context.Context, st *store.Store, project, boardID, boardPath, sprint string) ([]*ent.Note, map[int]attachments, error) {
	tx, err := st.Ent().Tx(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	scope := []predicate.Note{note.KindEQ(model.NodeKindTask)}
	if project != "" {
		inProject := note.Or(note.ProjectEQ(project), belongsTo(note.KindEQ(model.NodeKindProject), matchesRef(project)))
		scope = append(scope, throughParents(inProject, model.NodeKindKanban, model.NodeKindSprint))
	}
	// Boards without an explicit ID may still own sprints by path. With no
	// membership references, a generated board remains a project or vault view.
	inBoard := belongsTo(note.KindEQ(model.NodeKindKanban), note.RelPathEQ(boardPath))
	scoped := boardID != ""
	if scoped {
		inBoard = note.Or(inBoard, note.KanbanEQ(boardID))
	} else {
		inBoard = note.Or(inBoard, note.KanbanIn(boardPath, strings.TrimSuffix(boardPath, path.Ext(boardPath))))
		scoped, err = tx.Note.Query().Where(note.KindIn(model.NodeKindTask, model.NodeKindSprint), inBoard).Exist(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	if scoped {
		scope = append(scope, throughParents(inBoard, model.NodeKindSprint))
	}
	if sprint != "" {
		scope = append(scope, note.Or(note.SprintEQ(sprint), belongsTo(note.KindEQ(model.NodeKindSprint), matchesRef(sprint))))
	}
	tasks, err := tx.Note.Query().Where(scope...).
		Order(note.ByProject(), note.BySprint(), note.ByNoteID(), note.ByRelPath()).
		Select(note.FieldRelPath, note.FieldNoteID, note.FieldTitle, note.FieldStatus, note.FieldAssignee, note.FieldSprint).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	linked := make(map[int]attachments)
	const pageSize = 400
	for after := 0; ; {
		edges, err := tx.RelationEdge.Query().Where(relationedge.HasFromNoteWith(scope...),
			relationedge.Or(
				relationedge.RelationIn(model.RelationEvidencedBy, model.RelationHandedOffBy, model.RelationReviewedBy),
				relationedge.And(relationedge.RelationEQ(model.RelationBelongsTo), relationedge.HasToNoteWith(note.KindEQ(model.NodeKindSprint))),
			), relationedge.IDGT(after)).
			WithFromNote(func(q *ent.NoteQuery) { q.Select(note.FieldID) }).
			WithToNote(func(q *ent.NoteQuery) {
				q.Select(note.FieldRelPath, note.FieldNoteID, note.FieldKind, note.FieldDecision,
					note.FieldCreatedAt, note.FieldUpdatedAt, note.FieldHeadings, note.FieldSummary)
			}).
			Order(relationedge.ByID()).Limit(pageSize).All(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, edge := range edges {
			id, n := edge.Edges.FromNote.ID, edge.Edges.ToNote
			a := linked[id]
			switch edge.Relation {
			case model.RelationBelongsTo:
				a.sprint = n
			case model.RelationEvidencedBy:
				if a.evidenceCount == 0 || n.RelPath < a.firstEvidence {
					a.firstEvidence = n.RelPath
				}
				a.evidenceCount++
			case model.RelationHandedOffBy:
				a.handoff.consider(n)
			case model.RelationReviewedBy:
				a.approval.consider(n)
			}
			linked[id] = a
		}
		if len(edges) < pageSize {
			break
		}
		after = edges[len(edges)-1].ID
	}
	return tasks, linked, tx.Commit()
}

var lineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")
var textEscapes = strings.NewReplacer("\\", "\\\\", "&", "&amp;", "<", "&lt;", "[", `\[`, "]", `\]`, "`", "\\`")
var headingEscapes = strings.NewReplacer("*", `\*`, "_", `\_`, "~", `\~`, "#", `\#`)

func markdownText(value string) string {
	return textEscapes.Replace(lineBreaks.Replace(strings.TrimSpace(value)))
}

func optionalText(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func card(board string, task *ent.Note, a attachments, lane model.KanbanLaneConfig, badge string) string {
	check := " "
	if lane.Done {
		check = "x"
	}
	link := func(path string) string { return RelativeMarkdownLink(board, path) }
	var b strings.Builder
	fmt.Fprintf(&b, "- [%s] %s %s · [任务](%s)", check, markdownText(task.NoteID), markdownText(task.Title), link(task.RelPath))
	if a.sprint != nil {
		fmt.Fprintf(&b, " · [%s](%s)", markdownText(a.sprint.NoteID), link(a.sprint.RelPath))
	} else if sprint := optionalText(task.Sprint); sprint != "" {
		fmt.Fprintf(&b, " · %s", markdownText(sprint))
	}
	if badge != "" {
		fmt.Fprintf(&b, " · [%s]", markdownText(badge))
	}
	if assignee := optionalText(task.Assignee); assignee != "" {
		fmt.Fprintf(&b, " · @%s", markdownText(assignee))
	}
	if a.evidenceCount > 0 {
		fmt.Fprintf(&b, " · [证据(%d)](%s)", a.evidenceCount, link(a.firstEvidence))
	}
	if n := a.handoff.note; n != nil {
		fmt.Fprintf(&b, " · [交接](%s)", link(n.RelPath))
	}
	if n := a.approval.note; n != nil {
		decision := model.ApprovalPending
		if n.Decision != nil {
			decision = *n.Decision
		}
		fmt.Fprintf(&b, " · [审批(%s)](%s)", markdownText(string(decision)), link(n.RelPath))
	}
	return b.String()
}

// Separate the YAML envelope before handing Markdown to Goldmark. An opening
// thematic break without a closing fence is part of the body, as in parser.
func boardParts(raw []byte) (header, body []byte) {
	source := bytes.TrimPrefix(raw, []byte("\uFEFF"))
	line, rest, ok := bytes.Cut(source, []byte("\n"))
	if !ok || string(bytes.TrimRight(line, " \t\r")) != "---" {
		return nil, source
	}
	for pos := 0; pos < len(rest); {
		line, after, _ := bytes.Cut(rest[pos:], []byte("\n"))
		if string(bytes.TrimRight(line, " \t\r")) == "---" {
			return rest[:pos], after
		}
		pos += len(line) + 1
	}
	return nil, source
}

func boardTitle(cfg model.VaultConfig, project, sprint string) string {
	scope := cfg.Vault.Name
	switch {
	case project != "" && sprint != "":
		scope = project + " / " + sprint
	case project != "":
		scope = project
	case sprint != "":
		scope = sprint
	}
	return lineBreaks.Replace(strings.TrimSpace(scope)) + " 任务看板"
}

func render(cfg model.KanbanConfig, header []byte, title string, report *SyncReport, tasks []*ent.Note, linked map[int]attachments) []byte {
	cards := make(map[string][]string)
	for _, task := range tasks {
		lane, badge := laneFor(cfg, optionalText(task.Status))
		cards[lane.Name] = append(cards[lane.Name], card(report.KanbanPath, task, linked[task.ID], lane, badge))
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "---\n%s---\n\n# %s\n", header, markdownText(title))
	for _, lane := range cfg.Lanes {
		fmt.Fprintf(&b, "\n## %s\n", headingEscapes.Replace(markdownText(lane.Name)))
		report.CountsByLane[lane.Name] = len(cards[lane.Name])
		if len(cards[lane.Name]) > 0 {
			b.WriteByte('\n')
			for _, line := range cards[lane.Name] {
				b.WriteString(line)
				b.WriteByte('\n')
			}
		}
	}
	return b.Bytes()
}

// Stage beside the destination so a failed write cannot leave a partial note.
func writeMarkdown(root *os.Root, path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".kanban-"+rand.Text()+".tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, path)
}

// BoardPath resolves a board destination within the vault.
func BoardPath(cfg model.VaultConfig, raw string) (string, error) {
	if raw == "" {
		raw = cfg.Schema.DefaultKanbanPath
	}
	rel := filepath.Clean(filepath.FromSlash(strings.ReplaceAll(raw, "\\", "/")))
	if !filepath.IsLocal(rel) || !strings.EqualFold(filepath.Ext(rel), ".md") {
		return "", fmt.Errorf("expected a vault-relative Markdown board path, got %q", raw)
	}
	return filepath.ToSlash(rel), nil
}

// Sync renders the filtered tasks and updates the board's entry in the vault index.
func Sync(ctx context.Context, vaultRoot string, cfg model.VaultConfig, st *store.Store, projectFilter string, sprintFilter string, outputRelPath string) (SyncReport, error) {
	ctx, unlock, err := vaultlock.Acquire(ctx, vaultRoot)
	if err != nil {
		return SyncReport{}, err
	}
	defer unlock()
	rel, err := BoardPath(cfg, outputRelPath)
	if err != nil {
		return SyncReport{}, err
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return SyncReport{}, err
	}
	defer root.Close()
	report := SyncReport{KanbanPath: rel, CountsByLane: make(map[string]int, len(cfg.Kanban.Lanes))}
	existing, err := root.ReadFile(rel)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return report, err
	}
	header, _ := boardParts(existing)
	fields := map[string]any{}
	if err := yaml.Unmarshal(header, &fields); err != nil {
		return report, fmt.Errorf("read frontmatter of %s: %w", rel, err)
	}
	if fields == nil {
		return report, fmt.Errorf("expected YAML frontmatter mapping in %s", rel)
	}
	keys := cfg.Schema.Frontmatter
	boardID, _ := fields[keys.IDKey].(string)
	titleProject := projectFilter
	if titleProject == "" {
		titleProject, _ = fields[keys.ProjectKey].(string)
		if boardID == "" {
			projectFilter = titleProject
		}
	}
	title := boardTitle(cfg, titleProject, sprintFilter)
	// kanban-plugin is the Obsidian Kanban file-format marker.
	defaults := map[string]any{keys.KindKey: model.NodeKindKanban, keys.TitleKey: title, "kanban-plugin": "board"}
	if projectFilter != "" {
		defaults[keys.ProjectKey] = projectFilter
	}
	dirty := false
	for key, value := range defaults {
		if _, exists := fields[key]; !exists {
			fields[key] = value
			dirty = true
		}
	}
	if dirty {
		header, err = yaml.Marshal(fields)
		if err != nil {
			return report, err
		}
	}
	if existingTitle, ok := fields[keys.TitleKey].(string); ok {
		title = existingTitle
	}
	tasks, linked, err := boardNotes(ctx, st, projectFilter, boardID, rel, sprintFilter)
	if err != nil {
		return report, err
	}
	report.TotalTasks = len(tasks)
	board := render(cfg.Kanban, header, title, &report, tasks, linked)
	if !bytes.Equal(existing, board) {
		if err := writeMarkdown(root, rel, board, 0o644); err != nil {
			return report, err
		}
		report.Changed = true
	} else {
		// Retry indexing if a previous sync wrote the board but failed to index it.
		current, err := st.BoardIsCurrent(ctx, rel, parser.SHA256Hex(board))
		if err != nil || current {
			return report, err
		}
	}
	_, err = st.SyncBoard(ctx, vaultRoot, cfg, rel, board)
	return report, err
}

type AppliedTaskChange struct {
	TaskID    string `json:"task_id"`
	RelPath   string `json:"rel_path"`
	OldStatus string `json:"old_status"`
	NewStatus string `json:"new_status"`
	Lane      string `json:"lane"`
}

type ApplyReport struct {
	KanbanPath string              `json:"kanban_path"`
	Updated    []AppliedTaskChange `json:"updated"`
	Unchanged  int                 `json:"unchanged"`
	Sync       model.SyncReport    `json:"sync"`
}

// A nil value records ambiguity, so duplicate filenames or IDs cannot silently
// select one of several notes. Non-task notes participate in disambiguation.
type cardLookup map[string]*ent.Note

func (m cardLookup) add(key string, n *ent.Note) {
	if _, exists := m[key]; exists {
		m[key] = nil
	} else {
		m[key] = n
	}
}

type cardNotes struct {
	paths, extensionless, ids, foldedIDs, stems, titles cardLookup
}

func taskReferences(ctx context.Context, st *store.Store) (cardNotes, error) {
	rows, err := st.Ent().Note.Query().Select(note.FieldRelPath, note.FieldKind, note.FieldNoteID, note.FieldTitle, note.FieldStatus).All(ctx)
	if err != nil {
		return cardNotes{}, err
	}
	refs := cardNotes{
		paths: cardLookup{}, extensionless: cardLookup{}, stems: cardLookup{},
		ids: cardLookup{}, foldedIDs: cardLookup{}, titles: cardLookup{},
	}
	for _, n := range rows {
		base := strings.TrimSuffix(n.RelPath, path.Ext(n.RelPath))
		refs.paths.add(n.RelPath, n)
		refs.extensionless.add(base, n)
		refs.stems.add(strings.ToLower(path.Base(base)), n)
		refs.ids.add(n.NoteID, n)
		refs.foldedIDs.add(strings.ToLower(n.NoteID), n)
		refs.titles.add(strings.ToLower(n.Title), n)
	}
	return refs, nil
}

func (refs cardNotes) byID(id string) (*ent.Note, bool) {
	if n, ok := refs.ids[id]; ok {
		return n, true
	}
	n, ok := refs.foldedIDs[strings.ToLower(id)]
	return n, ok
}

var linkScheme = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*:|//)`)
var laneCount = regexp.MustCompile(`\s+\([0-9]+\)$`)
var cardMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM, &wikilink.Extender{}))

func decodeCardText(value []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(value))))
}

func (refs cardNotes) link(board, raw string, kind model.LinkKind) *ent.Note {
	raw = strings.TrimSpace(raw)
	if kind == model.LinkKindMarkdown {
		raw, _, _ = strings.Cut(raw, "#")
		raw, _, _ = strings.Cut(raw, "?")
		var err error
		raw, err = url.PathUnescape(raw)
		if err != nil {
			return nil
		}
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	if raw == "" || linkScheme.MatchString(raw) {
		return nil
	}
	p := strings.TrimPrefix(raw, "/")
	if !strings.HasPrefix(raw, "/") && (kind == model.LinkKindMarkdown || strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "../")) {
		p = path.Join(path.Dir(board), p)
	}
	p = path.Clean(p)
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		return nil
	}
	if n, ok := refs.paths[p]; ok {
		return n
	}
	// The index resolves Markdown references after joining them to the board's
	// directory. Wikilink identifiers keep their original vault-wide spelling.
	if kind == model.LinkKindMarkdown {
		raw = p
	}
	if n, ok := refs.byID(raw); ok {
		return n
	}
	base := p
	if ext := path.Ext(base); strings.EqualFold(ext, ".md") {
		base = strings.TrimSuffix(base, ext)
	}
	if n, ok := refs.extensionless[base]; ok {
		return n
	}
	if n, ok := refs.stems[strings.ToLower(base)]; ok {
		return n
	}
	return refs.titles[strings.ToLower(raw)]
}

// Search all paragraphs of this card. Nested checklists can refer to other tasks.
func (refs cardNotes) identify(board string, item ast.Node, source []byte) *ent.Note {
	var task *ent.Note
	var prefix strings.Builder
	leading := true
	ast.Walk(item, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if node.Kind() == ast.KindParagraph || node.Kind() == ast.KindTextBlock {
				leading = false
			}
			return ast.WalkContinue, nil
		}
		var candidate *ent.Note
		switch n := node.(type) {
		case *ast.Link:
			candidate = refs.link(board, decodeCardText(n.Destination), model.LinkKindMarkdown)
		case *wikilink.Node:
			if !n.Embed {
				candidate = refs.link(board, string(n.Target), model.LinkKindWikilink)
			}
		case *ast.List, *ast.AutoLink, *ast.CodeSpan, *ast.CodeBlock, *ast.FencedCodeBlock, *ast.Image, *ast.RawHTML:
		case *ast.Text:
			if leading {
				prefix.WriteString(decodeCardText(n.Value(source)))
				if n.SoftLineBreak() || n.HardLineBreak() {
					prefix.WriteByte(' ')
				}
			}
			return ast.WalkContinue, nil
		case *ast.String:
			if leading {
				prefix.Write(n.Value)
			}
			return ast.WalkContinue, nil
		default:
			return ast.WalkContinue, nil
		}
		leading = false
		if candidate != nil && candidate.Kind == model.NodeKindTask {
			task = candidate
			return ast.WalkStop, nil
		}
		return ast.WalkSkipChildren, nil
	})
	if task != nil {
		return task
	}
	if words := strings.Fields(prefix.String()); len(words) != 0 {
		if n, found := refs.byID(words[0]); found && n != nil && n.Kind == model.NodeKindTask {
			return n
		}
	}
	return nil
}

type laneCard struct {
	task *ent.Note
	lane model.KanbanLaneConfig
}

func boardCards(board string, raw []byte, cfg model.KanbanConfig, refs cardNotes) []laneCard {
	_, body := boardParts(raw)
	doc := cardMarkdown.Parser().Parse(text.NewReader(body))
	var cards []laneCard
	var lane model.KanbanLaneConfig
	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		switch n := node.(type) {
		case *ast.Heading:
			if n.Level == 1 {
				lane = model.KanbanLaneConfig{}
			}
			if n.Level == 2 {
				name := strings.TrimSpace(decodeCardText(n.Text(body)))
				var found bool
				lane, found = namedLane(cfg, name)
				if !found {
					lane, _ = namedLane(cfg, laneCount.ReplaceAllString(name, ""))
				}
			}
		case *ast.List:
			if lane.Name == "" {
				continue
			}
			for item := n.FirstChild(); item != nil; item = item.NextSibling() {
				task := refs.identify(board, item, body)
				if task == nil {
					continue
				}
				cards = append(cards, laneCard{task, lane})
			}
		}
	}
	return cards
}

func uniqueCards(cards []laneCard) ([]laneCard, error) {
	seen := make(map[string]string)
	unique := cards[:0]
	for _, card := range cards {
		rel := card.task.RelPath
		if previous, exists := seen[rel]; exists {
			if previous != card.lane.Name {
				return nil, fmt.Errorf("task %s (%s) appears in both %q and %q", card.task.NoteID, rel, previous, card.lane.Name)
			}
			continue
		}
		seen[rel] = card.lane.Name
		unique = append(unique, card)
	}
	return unique, nil
}

type taskEdit struct {
	change        AppliedTaskChange
	before, after []byte
	mode          fs.FileMode
}

func prepareTaskEdit(root *os.Root, cfg model.VaultConfig, card laneCard) (*taskEdit, error) {
	old := optionalText(card.task.Status)
	indexedLane, _ := laneFor(cfg.Kanban, old)
	if indexedLane.Name == card.lane.Name {
		return nil, nil
	}
	rel := filepath.FromSlash(card.task.RelPath)
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular task file", rel)
	}
	raw, err := root.ReadFile(rel)
	if err != nil {
		return nil, err
	}
	keys := cfg.Schema.Frontmatter
	current, err := parser.ParseMarkdown(card.task.RelPath, string(raw), keys)
	if err != nil {
		return nil, err
	}
	if current.NoteID != card.task.NoteID || current.Kind != model.NodeKindTask {
		return nil, fmt.Errorf("task identity changed in %s; sync the index and retry", rel)
	}
	change := AppliedTaskChange{TaskID: current.NoteID, RelPath: current.RelPath, OldStatus: old, NewStatus: card.lane.Status, Lane: card.lane.Name}
	status := optionalText(current.Status)
	if status == card.lane.Status {
		return &taskEdit{change, raw, raw, info.Mode().Perm()}, nil
	}
	if currentLane, _ := laneFor(cfg.Kanban, status); currentLane.Name != indexedLane.Name {
		return nil, fmt.Errorf("task status changed in %s; sync the index and retry", rel)
	}
	updated, err := parser.UpdateFrontmatterFields(string(raw), map[string]any{keys.StatusKey: card.lane.Status})
	if err != nil {
		return nil, err
	}
	return &taskEdit{change, raw, []byte(updated), info.Mode().Perm()}, nil
}

func replaceTask(root *os.Root, rel string, before, after []byte, mode fs.FileMode) error {
	rel = filepath.FromSlash(rel)
	current, err := root.ReadFile(rel)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, before) {
		return fmt.Errorf("concurrent edit to %s", rel)
	}
	if bytes.Equal(before, after) {
		return nil
	}
	return writeMarkdown(root, rel, after, mode)
}

// ApplyBoard copies card moves into task frontmatter and indexes the resulting
// vault in one sync. An optional previous board limits automatic imports to
// cards added or moved by the editor. Explicit apply uses every current card.
func ApplyBoard(ctx context.Context, vaultRoot string, cfg model.VaultConfig, st *store.Store, boardRelPath string, previousBoard ...string) (ApplyReport, error) {
	ctx, unlock, err := vaultlock.Acquire(ctx, vaultRoot)
	if err != nil {
		return ApplyReport{}, err
	}
	defer unlock()
	rel, err := BoardPath(cfg, boardRelPath)
	if err != nil {
		return ApplyReport{}, err
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return ApplyReport{}, err
	}
	defer root.Close()
	raw, err := root.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		return ApplyReport{}, err
	}
	refs, err := taskReferences(ctx, st)
	if err != nil {
		return ApplyReport{}, err
	}
	cards, err := uniqueCards(boardCards(rel, raw, cfg.Kanban, refs))
	if err != nil {
		return ApplyReport{}, err
	}
	report := ApplyReport{KanbanPath: rel, Updated: []AppliedTaskChange{}}
	var oldLanes map[string]string
	if len(previousBoard) > 0 {
		oldLanes = make(map[string]string)
		for _, c := range boardCards(rel, []byte(previousBoard[0]), cfg.Kanban, refs) {
			lane := c.lane.Name
			if old, found := oldLanes[c.task.RelPath]; found && old != lane {
				lane = "" // A previously conflicting card has no single original lane.
			}
			oldLanes[c.task.RelPath] = lane
		}
	}
	var edits []*taskEdit
	for _, card := range cards {
		if oldLanes[card.task.RelPath] == card.lane.Name {
			report.Unchanged++
			continue
		}
		edit, err := prepareTaskEdit(root, cfg, card)
		if err != nil {
			return ApplyReport{}, err
		}
		if edit == nil {
			report.Unchanged++
			continue
		}
		edits = append(edits, edit)
	}
	applied := 0
	for _, edit := range edits {
		if err = replaceTask(root, edit.change.RelPath, edit.before, edit.after, edit.mode); err != nil {
			break
		}
		applied++
		report.Updated = append(report.Updated, edit.change)
	}
	if err == nil {
		report.Sync, err = st.SyncBoard(ctx, vaultRoot, cfg, rel, raw)
		if err == nil {
			return report, nil
		}
		if errors.Is(err, store.ErrIndexCommitted) {
			return report, fmt.Errorf("board changes applied: %w", err)
		}
	}
	for i := applied - 1; i >= 0; i-- {
		e := edits[i]
		if restoreErr := replaceTask(root, e.change.RelPath, e.after, e.before, e.mode); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore %s: %w", e.change.RelPath, restoreErr))
		}
	}
	return ApplyReport{}, err
}
