// Package kanban renders the vault's indexed tasks as an Obsidian Kanban board.
package kanban

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"

	"theforest/cli/ent"
	"theforest/cli/ent/note"
	"theforest/cli/ent/predicate"
	"theforest/cli/ent/relationedge"
	"theforest/cli/internal/model"
	"theforest/cli/internal/parser"
	"theforest/cli/internal/store"
)

type SyncReport struct {
	KanbanPath   string         `json:"kanban_path"`
	TotalTasks   int            `json:"total_tasks"`
	CountsByLane map[string]int `json:"counts_by_lane"`
	Changed      bool           `json:"changed"`
}

var lanes = [...]string{"阻塞", "待处理", "进行中", "待审批", "已完成"}

func laneFor(status string) (lane, badge string) {
	status = strings.TrimSpace(status)
	switch strings.ToLower(status) {
	case "blocked", "阻塞":
		return "阻塞", ""
	case "", "todo", "backlog", "pending", "待处理":
		return "待处理", ""
	case "in_progress", "in-progress", "doing", "active", "进行中":
		return "进行中", ""
	case "pending_approval", "review", "in_review", "待审批":
		return "待审批", ""
	case "done", "completed", "closed", "已完成":
		return "已完成", ""
	default:
		return "待处理", status
	}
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

func (latest *datedLink) consider(n *ent.Note, field string) {
	var metadata map[string]json.RawMessage
	var value string
	if json.Unmarshal([]byte(n.FrontmatterJSON), &metadata) == nil {
		_ = json.Unmarshal(metadata[field], &value)
	}
	date, err := time.Parse(time.RFC3339, value)
	if err != nil {
		date, _ = time.Parse(time.DateOnly, value)
	}
	if latest.note == nil || date.After(latest.date) || date.Equal(latest.date) && n.RelPath > latest.note.RelPath {
		*latest = datedLink{n, date}
	}
}

type attachments struct {
	evidenceCount int
	firstEvidence string
	handoff       datedLink
	approval      datedLink
}

// Read tasks and their resolved workflow edges in one snapshot. Page the
// edges so Ent's eager loading stays within SQLite's bind-parameter limit.
func boardNotes(ctx context.Context, st *store.Store, project, sprint string) ([]*ent.Note, map[int]attachments, error) {
	tx, err := st.Ent().Tx(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	scope := []predicate.Note{note.KindEQ("task")}
	if project != "" {
		scope = append(scope, note.ProjectEQ(project))
	}
	if sprint != "" {
		scope = append(scope, note.SprintEQ(sprint))
	}
	tasks, err := tx.Note.Query().Where(scope...).
		Order(note.ByProject(), note.BySprint(), note.ByNoteID(), note.ByRelPath()).
		Select(note.FieldRelPath, note.FieldNoteID, note.FieldTitle, note.FieldStatus, note.FieldAssignee).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	linked := make(map[int]attachments)
	const pageSize = 400
	for after := 0; ; {
		edges, err := tx.RelationEdge.Query().Where(relationedge.HasFromNoteWith(scope...),
			relationedge.RelationIn("evidenced_by", "handed_off_by", "reviewed_by"), relationedge.IDGT(after)).
			WithFromNote(func(q *ent.NoteQuery) { q.Select(note.FieldID) }).
			WithToNote(func(q *ent.NoteQuery) { q.Select(note.FieldRelPath, note.FieldDecision, note.FieldFrontmatterJSON) }).
			Order(relationedge.ByID()).Limit(pageSize).All(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, edge := range edges {
			id, n := edge.Edges.FromNote.ID, edge.Edges.ToNote
			a := linked[id]
			switch edge.Relation {
			case "evidenced_by":
				if a.evidenceCount == 0 || n.RelPath < a.firstEvidence {
					a.firstEvidence = n.RelPath
				}
				a.evidenceCount++
			case "handed_off_by":
				a.handoff.consider(n, "created_at")
			case "reviewed_by":
				a.approval.consider(n, "updated_at")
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

func markdownText(value string) string {
	return textEscapes.Replace(lineBreaks.Replace(strings.TrimSpace(value)))
}

func optionalText(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func card(board string, task *ent.Note, a attachments, lane, badge string) string {
	check := " "
	if lane == "已完成" {
		check = "x"
	}
	link := func(path string) string { return RelativeMarkdownLink(board, path) }
	var b strings.Builder
	fmt.Fprintf(&b, "- [%s] %s %s · [任务](%s)", check, markdownText(task.NoteID), markdownText(task.Title), link(task.RelPath))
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
		decision := optionalText(n.Decision)
		if decision == "" {
			decision = "pending"
		}
		fmt.Fprintf(&b, " · [审批(%s)](%s)", markdownText(decision), link(n.RelPath))
	}
	return b.String()
}

func render(cfg model.VaultConfig, project, sprint string, report *SyncReport, tasks []*ent.Note, linked map[int]attachments) ([]byte, error) {
	scope := cfg.Vault.Name
	switch {
	case project != "" && sprint != "":
		scope = project + " / " + sprint
	case project != "":
		scope = project
	case sprint != "":
		scope = sprint
	}
	title := lineBreaks.Replace(strings.TrimSpace(scope)) + " 任务看板"
	fields := map[string]string{"title": title}
	switch key := cfg.Schema.Frontmatter.KindKey; key {
	case "", "kind", "title", "kanban-plugin":
	default:
		fields[key] = "kanban"
	}
	header, err := yaml.Marshal(fields)
	if err != nil {
		return nil, err
	}
	cards := make(map[string][]string)
	for _, task := range tasks {
		lane, badge := laneFor(optionalText(task.Status))
		cards[lane] = append(cards[lane], card(report.KanbanPath, task, linked[task.ID], lane, badge))
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "---\nkind: kanban\nkanban-plugin: board\n%s---\n\n# %s\n", header, markdownText(title))
	for _, lane := range lanes {
		fmt.Fprintf(&b, "\n## %s\n", lane)
		report.CountsByLane[lane] = len(cards[lane])
		if len(cards[lane]) > 0 {
			b.WriteByte('\n')
			for _, line := range cards[lane] {
				b.WriteString(line)
				b.WriteByte('\n')
			}
		}
	}
	return b.Bytes(), nil
}

// Stage beside the board so a failed write cannot leave a partial Markdown file.
func writeBoard(root *os.Root, path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".kanban-"+rand.Text()+".tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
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

// Sync renders the filtered tasks and updates the board's entry in the vault index.
func Sync(ctx context.Context, vaultRoot string, cfg model.VaultConfig, st *store.Store, projectFilter string, sprintFilter string, outputRelPath string) (SyncReport, error) {
	if outputRelPath == "" {
		outputRelPath = cfg.Schema.DefaultKanbanPath
	}
	rel := filepath.Clean(filepath.FromSlash(strings.ReplaceAll(outputRelPath, "\\", "/")))
	if !filepath.IsLocal(rel) || !strings.EqualFold(filepath.Ext(rel), ".md") {
		return SyncReport{}, fmt.Errorf("expected a vault-relative Markdown board path, got %q", outputRelPath)
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return SyncReport{}, err
	}
	defer root.Close()
	tasks, linked, err := boardNotes(ctx, st, projectFilter, sprintFilter)
	if err != nil {
		return SyncReport{}, err
	}
	report := SyncReport{KanbanPath: filepath.ToSlash(rel), TotalTasks: len(tasks), CountsByLane: make(map[string]int, len(lanes))}
	board, err := render(cfg, projectFilter, sprintFilter, &report, tasks, linked)
	if err != nil {
		return report, err
	}
	existing, err := root.ReadFile(rel)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return report, err
	}
	if !bytes.Equal(existing, board) {
		if err := writeBoard(root, rel, board); err != nil {
			return report, err
		}
		report.Changed = true
	} else {
		// Retry indexing if a previous sync wrote the board but failed to index it.
		current, err := st.Ent().Note.Query().Where(note.RelPathEQ(report.KanbanPath), note.ContentHashEQ(parser.SHA256Hex(board))).Exist(ctx)
		if err != nil || current {
			return report, err
		}
	}
	_, err = st.SyncVault(ctx, vaultRoot, cfg, false)
	return report, err
}
