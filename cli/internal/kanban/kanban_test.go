package kanban_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"theforest/cli/internal/config"
	"theforest/cli/internal/kanban"
	"theforest/cli/internal/model"
	"theforest/cli/internal/store"
	"theforest/cli/internal/testutil"
)

type vault struct {
	root string
	cfg  model.VaultConfig
	st   *store.Store
}

func newVault(t *testing.T) vault {
	t.Helper()
	st, err := store.OpenMemory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	return vault{t.TempDir(), config.Default(), st}
}

func newDemoVault(t *testing.T) vault {
	t.Helper()
	v := newVault(t)
	demo := filepath.Join("projects", "demo-app")
	if err := os.CopyFS(filepath.Join(v.root, demo), os.DirFS(filepath.Join("..", "..", "..", demo))); err != nil {
		t.Fatal(err)
	}
	return v
}

func (v vault) write(t *testing.T, rel, content string) {
	t.Helper()
	dest := filepath.Join(v.root, rel)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (v vault) index(t *testing.T) {
	t.Helper()
	if _, err := v.st.SyncVault(t.Context(), v.root, v.cfg, false); err != nil {
		t.Fatal(err)
	}
}

func (v vault) board(t *testing.T, project, sprint, output string) (kanban.SyncReport, string) {
	t.Helper()
	r, err := kanban.Sync(t.Context(), v.root, v.cfg, v.st, project, sprint, output)
	if err != nil {
		t.Fatal(err)
	}
	return r, readText(t, filepath.Join(v.root, r.KanbanPath))
}

func cards(t *testing.T, board, lane string) []string {
	t.Helper()
	_, body, ok := strings.Cut(board, "\n## "+lane+"\n")
	if !ok {
		t.Fatalf("missing lane %q in\n%s", lane, board)
	}
	body, _, _ = strings.Cut(body, "\n## ")
	var lines []string
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(line, "- [") {
			lines = append(lines, line)
		}
	}
	return lines
}

func dragCard(t *testing.T, board, id, from, to string) string {
	t.Helper()
	for _, card := range cards(t, board, from) {
		if strings.Contains(card, "] "+id+" ") {
			without := strings.Replace(board, card+"\n", "", 1)
			target := "\n## " + to + "\n"
			if !strings.Contains(without, target) {
				t.Fatalf("missing target lane %q", to)
			}
			return strings.Replace(without, target, target+"\n"+card+"\n", 1)
		}
	}
	t.Fatalf("missing task %s in lane %q", id, from)
	return ""
}

func (v vault) indexedNote(t *testing.T, identifier string) *model.NoteDetail {
	t.Helper()
	n, err := v.st.GetNote(t.Context(), identifier)
	if err != nil || n == nil {
		t.Fatalf("GetNote(%q) = %+v, %v", identifier, n, err)
	}
	return n
}

func TestRelativeMarkdownLink(t *testing.T) {
	for _, tc := range []struct{ from, to, want string }{
		{"kanban.md", "tasks/one.md", "tasks/one.md"},
		{"views/boards/k.md", "views/tasks/t.md", "../tasks/t.md"},
		{"views/boards/k.md", "views/t.md", "../t.md"},
		{"views/k.md", "views/same.md", "same.md"},
		{"views/k.md", "Task notes/任 务.md", "<../Task notes/任 务.md>"},
		{"k.md", "notes/(draft).md", "<notes/(draft).md>"},
		{"k.md", "a%#?<>&.md", "a%25%23%3F%3C%3E&amp;.md"},
		{"k.md", "a\r\nb.md", "a%0D%0Ab.md"},
		{`views\boards\k.md`, `views\tasks\t.md`, "../tasks/t.md"},
		{"./views/old/../k.md", "views/./tasks/t.md", "tasks/t.md"},
	} {
		t.Run(tc.from+" to "+tc.to, func(t *testing.T) {
			if got := kanban.RelativeMarkdownLink(tc.from, tc.to); got != tc.want {
				t.Errorf("RelativeMarkdownLink(%q, %q) = %q, want %q", tc.from, tc.to, got, tc.want)
			}
		})
	}
}

func TestDemoBoardMatchesTemplateAndIsIdempotent(t *testing.T) {
	v := newDemoVault(t)
	v.index(t)
	r, board := v.board(t, "", "", "")
	wantCounts := map[string]int{"Blocked": 0, "To Do": 1, "In Progress": 0, "Pending Approval": 1, "Done": 0}
	if r.KanbanPath != "kanban.md" || r.TotalTasks != 2 || !r.Changed || !reflect.DeepEqual(r.CountsByLane, wantCounts) {
		t.Fatalf("unexpected initial report: %+v", r)
	}
	var headings []string
	for line := range strings.SplitSeq(board, "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			headings = append(headings, heading)
		}
	}
	if want := []string{"Blocked", "To Do", "In Progress", "Pending Approval", "Done"}; !slices.Equal(headings, want) {
		t.Errorf("lane headings = %q, want %q", headings, want)
	}
	const base = "projects/demo-app/sprints/sprint-01/"
	const taskOne = base + "task-01/"
	const sprintLink = " · [SPRINT-01](" + base + "sprint.md)"
	wantReview := "- [ ] DEMO-01 Set up incremental indexing and task handoffs · [Task](" + taskOne + "spec.md)" + sprintLink + " · @codex · [Evidence(1)](" +
		taskOne + "evidence-01.md) · [Handoff](" + taskOne + "handoff-01.md) · [Approval(pending)](" + taskOne + "approval.md)"
	wantTodo := "- [ ] DEMO-02 Add automated tests for external vaults · [Task](" + base + "task-02/spec.md)" + sprintLink
	for lane, want := range map[string]string{"Pending Approval": wantReview, "To Do": wantTodo} {
		if got := cards(t, board, lane); !slices.Equal(got, []string{want}) {
			t.Errorf("cards in %s = %q, want %q", lane, got, want)
		}
	}
	indexed, err := v.st.GetNote(t.Context(), r.KanbanPath)
	if err != nil || indexed == nil || indexed.Kind != model.NodeKindKanban || indexed.Content != board {
		t.Fatalf("indexed board = %+v, err = %v", indexed, err)
	}
	if indexed.Frontmatter["kanban-plugin"] != "board" || indexed.Title != "Leaf Task Board" {
		t.Errorf("unexpected board metadata: %+v", indexed.Frontmatter)
	}
	path := filepath.Join(v.root, r.KanbanPath)
	stamp := time.Date(2020, 1, 2, 3, 4, 6, 0, time.UTC)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	again, content := v.board(t, "", "", "")
	r.Changed = false
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, r) || content != board || !info.ModTime().Equal(stamp) {
		t.Errorf("unchanged board was rewritten or report changed: %+v, mtime %s", again, info.ModTime())
	}

	const taskTwo = base + "task-02/spec.md"
	source := readText(t, filepath.Join(v.root, taskTwo))
	v.write(t, taskTwo, strings.Replace(source, "status: todo", "status: doing", 1))
	v.index(t)
	updated, content := v.board(t, "", "", "")
	if !updated.Changed || updated.TotalTasks != 2 || updated.CountsByLane["To Do"] != 0 || updated.CountsByLane["In Progress"] != 1 {
		t.Fatalf("expected an updated board after the task changed: %+v", updated)
	}
	if got := cards(t, content, "In Progress"); !slices.Equal(got, []string{wantTodo}) || len(cards(t, content, "To Do")) != 0 {
		t.Errorf("expected DEMO-02 to move from To Do to In Progress:\n%s", content)
	}
}

func TestApplyDemoBoard(t *testing.T) {
	const boardPath = "kanban.md"
	for _, tc := range []struct {
		name                 string
		duplicate, breakSync bool
	}{
		{name: "drag and reapply"},
		{name: "duplicate across lanes", duplicate: true},
		{name: "index failure restores both tasks", breakSync: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newDemoVault(t)
			v.write(t, boardPath, readText(t, filepath.Join("..", "..", "..", boardPath)))
			v.index(t)
			_, board := v.board(t, "", "", boardPath)
			n := v.indexedNote(t, boardPath)
			if n.NoteID != "KANBAN-DEMO" || n.Project == nil || *n.Project != "demo-app" {
				t.Fatalf("regeneration lost board identity or project: %+v", n.Frontmatter)
			}

			one, two := v.indexedNote(t, "DEMO-01"), v.indexedNote(t, "DEMO-02")
			edited := dragCard(t, board, "DEMO-02", "To Do", "In Progress")
			if tc.duplicate || tc.breakSync {
				edited = dragCard(t, edited, "DEMO-01", "Pending Approval", "Blocked")
			}
			if tc.duplicate {
				edited = strings.Replace(edited, "## Done\n", "## Done\n\n"+cards(t, board, "To Do")[0]+"\n", 1)
			}
			if tc.breakSync {
				v.write(t, "broken.md", "# Storage failure probe\n")
				testutil.RejectIndexPath(v.st.Ent(), "broken.md")
			}
			stamp := time.Date(2020, 1, 2, 3, 4, 6, 0, time.UTC)
			if tc.duplicate {
				for _, original := range []*model.NoteDetail{one, two} {
					if err := os.Chtimes(filepath.Join(v.root, original.RelPath), stamp, stamp); err != nil {
						t.Fatal(err)
					}
				}
			}
			v.write(t, boardPath, edited)
			applied, err := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, boardPath)
			if tc.duplicate || tc.breakSync {
				if err == nil {
					t.Fatalf("expected apply to fail, got %+v", applied)
				}
				if tc.breakSync && !strings.Contains(err.Error(), "broken.md") {
					t.Fatalf("expected indexing broken.md to fail, got %v", err)
				}
				for _, original := range []*model.NoteDetail{one, two} {
					path := filepath.Join(v.root, original.RelPath)
					if got := readText(t, path); got != original.Content {
						t.Errorf("failed apply left changes on disk for %s", original.NoteID)
					}
					if tc.duplicate {
						st, err := os.Stat(path)
						if err != nil || !st.ModTime().Equal(stamp) {
							t.Errorf("duplicate validation touched %s (stat %v, %v)", original.NoteID, st, err)
						}
					}
					if got := v.indexedNote(t, original.RelPath); got.Content != original.Content {
						t.Errorf("failed apply left index changes for %s", original.NoteID)
					}
				}
				if got := readText(t, filepath.Join(v.root, boardPath)); got != edited {
					t.Error("failed apply overwrote the user's edited board")
				}
				baseline, err := v.st.PreviousBoard(t.Context(), n)
				if err != nil || baseline != board {
					t.Fatalf("failed apply advanced the board baseline: %v", err)
				}
				return
			}
			if err != nil || len(applied.Updated) != 1 || applied.Unchanged != 1 {
				t.Fatalf("ApplyBoard = %+v, %v", applied, err)
			}
			change := applied.Updated[0]
			if change.TaskID != "DEMO-02" || change.RelPath != two.RelPath || change.OldStatus != "todo" ||
				change.NewStatus != "in_progress" || change.Lane != "In Progress" {
				t.Errorf("unexpected drag report: %+v", change)
			}
			updated := v.indexedNote(t, "DEMO-02")
			raw := readText(t, filepath.Join(v.root, two.RelPath))
			if updated.Status == nil || *updated.Status != "in_progress" || updated.Frontmatter["status"] != "in_progress" ||
				updated.Content != raw || !strings.Contains(raw, "status: in_progress") {
				t.Errorf("disk and index did not record canonical in_progress: %+v", updated)
			}
			again, err := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, boardPath)
			if err != nil || again.Updated == nil || len(again.Updated) != 0 || again.Unchanged != 2 ||
				readText(t, filepath.Join(v.root, two.RelPath)) != raw {
				t.Errorf("reapplying board = %+v, %v", again, err)
			}
		})
	}
}

func TestApplyBoardRetainsMoveAfterEmbeddingFailure(t *testing.T) {
	v := newVault(t)
	v.write(t, "task.md", "---\nkind: task\nid: T\nstatus: todo\n---\n# Task\n")
	fake := &testutil.StubEmbedder{ID: "test", Vector: func(string) []float32 { return []float32{1} }}
	if err := v.st.SetEmbedder(fake); err != nil {
		t.Fatal(err)
	}
	v.index(t)
	r, original := v.board(t, "", "", "")
	moved := dragCard(t, original, "T", "To Do", "In Progress")
	v.write(t, r.KanbanPath, moved)
	fake.Err = errors.New("inference failed")
	applied, err := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, r.KanbanPath)
	if !errors.Is(err, store.ErrIndexCommitted) || !errors.Is(err, fake.Err) || len(applied.Updated) != 1 {
		t.Fatalf("expected committed move and inference error: %+v, %v", applied, err)
	}
	task := v.indexedNote(t, "T")
	if task.Frontmatter["status"] != "in_progress" || readText(t, filepath.Join(v.root, task.RelPath)) != task.Content {
		t.Fatalf("task move differs on disk and in the index: %+v", task)
	}
	baseline, err := v.st.PreviousBoard(t.Context(), v.indexedNote(t, r.KanbanPath))
	if err != nil || baseline != moved {
		t.Fatalf("move was not acknowledged in board baseline: %v", err)
	}
	fake.Err = nil
	retry, err := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, r.KanbanPath)
	if err != nil || len(retry.Updated) != 0 || retry.Sync.ChunksEmbedded == 0 {
		t.Fatalf("expected backfill without another task edit: %+v, %v", retry, err)
	}
}

func TestApplyResolvesCardReferences(t *testing.T) {
	for _, tc := range []struct{ name, taskPath, card string }{
		{
			"escaped Markdown path after unrelated links", "items/A #100% & (draft).md",
			"- [ ] DECOY [web](https://example.org/decoy.md) [manual](../manual.md) [Open](<../items/A %23100%25 &amp; (draft).md>)",
		},
		{"wikilink with an alias", "items/wiki-target.md", "- [x] DECOY [[manual.md|Guide]] [[items/wiki-target.md|Open]]"},
		{"Markdown link to a note ID", "items/by-id.md", "- [ ] DECOY [Open](../TARGET)"},
		{"link in a second paragraph", "items/multiline.md", "- [ ] DECOY first paragraph\n\n  [[TARGET|Open task]]"},
		{"bare task ID", "items/plain.md", "- [ ] TARGET a task with no link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newVault(t)
			v.write(t, tc.taskPath, "---\nkind: task\nid: TARGET\nstatus: todo\n---\n")
			v.write(t, "decoy.md", "---\nkind: task\nid: DECOY\nstatus: todo\n---\n")
			v.write(t, "manual.md", "# Manual\n")
			const board = "views/edited.md"
			v.write(t, board, "---\nkind: kanban\n---\n\n## 进行中 (1)\n\n"+tc.card+"\n")
			v.index(t)
			r, err := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, board)
			if err != nil || len(r.Updated) != 1 || r.Updated[0].RelPath != tc.taskPath || r.Updated[0].NewStatus != "in_progress" {
				t.Fatalf("apply card %q = %+v, %v", tc.card, r, err)
			}
			if got := v.indexedNote(t, "DECOY").Frontmatter["status"]; got != "todo" {
				t.Errorf("task identified only by the leading token changed status to %v", got)
			}
		})
	}
	t.Run("ambiguous bare ID", func(t *testing.T) {
		v := newVault(t)
		const source = "---\nkind: task\nid: SAME\nstatus: todo\n---\n"
		v.write(t, "a.md", source)
		v.write(t, "b.md", source)
		v.write(t, "board.md", "## 进行中\n\n- [ ] SAME a task with no link\n")
		v.index(t)
		r, _ := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, "board.md")
		if len(r.Updated) != 0 {
			t.Fatalf("ambiguous ID was applied: %+v", r)
		}
		for _, path := range []string{"a.md", "b.md"} {
			if readText(t, filepath.Join(v.root, path)) != source || v.indexedNote(t, path).Content != source {
				t.Errorf("ambiguous card modified %s", path)
			}
		}
	})
}

func TestStatusAliasesAndCustomBadges(t *testing.T) {
	v := newVault(t)
	groups := []struct {
		lane     string
		statuses []string
	}{
		{"Blocked", []string{" BLOCKED ", "阻塞"}},
		{"To Do", []string{"", "todo", "backlog", "pending", "待处理", "OnHold"}},
		{"In Progress", []string{"in_progress", "in-progress", "Doing", "active", "进行中"}},
		{"Pending Approval", []string{"pending_approval", "review", "in_review", "待审批"}},
		{"Done", []string{"done", "Completed", "closed", "已完成"}},
	}
	for i, group := range groups {
		for j, status := range group.statuses {
			id := fmt.Sprintf("T%d-%d", i, j)
			metadata := "kind: task\nid: " + id + "\ntitle: Alias"
			if status != "" {
				metadata += fmt.Sprintf("\nstatus: %q", status)
			}
			v.write(t, id+".md", "---\n"+metadata+"\n---\n")
		}
	}
	v.index(t)
	r, board := v.board(t, "", "", "")
	for i, group := range groups {
		laneCards := cards(t, board, group.lane)
		if n := len(group.statuses); r.CountsByLane[group.lane] != n || len(laneCards) != n {
			t.Errorf("%s: count %d and %d cards, want %d", group.lane, r.CountsByLane[group.lane], len(laneCards), n)
		}
		for j, status := range group.statuses {
			t.Run(group.lane+"/"+status, func(t *testing.T) {
				check := " "
				if group.lane == "Done" {
					check = "x"
				}
				id := fmt.Sprintf("T%d-%d", i, j)
				want := fmt.Sprintf("- [%s] %s Alias · [Task](%s.md)", check, id, id)
				if status == "OnHold" {
					want += " · [OnHold]"
				}
				if !slices.Contains(laneCards, want) {
					t.Errorf("missing %q in %q", want, laneCards)
				}
			})
		}
	}
}

func TestConfiguredLanesAndFrontmatter(t *testing.T) {
	v := newVault(t)
	k := &v.cfg.Schema.Frontmatter
	k.KindKey, k.IDKey, k.TitleKey, k.StatusKey = "entity", "uid", "label", "state"
	k.ProjectKey, k.KanbanKey, k.SprintKey, k.AssigneeKey, k.RulesKey = "portfolio", "board_ref", "iteration", "worker", "policies"
	v.cfg.Schema.DefaultKanbanPath = "views/team.md"
	v.cfg.Kanban = model.KanbanConfig{
		DefaultLane: "Queue", ApprovalRequestState: "building", ApprovedTaskStatus: "released", RejectedTaskStatus: "queued",
		Lanes: []model.KanbanLaneConfig{
			{Name: "Working", Status: "building", Aliases: []string{"WIP"}},
			{Name: "Released", Status: "released", Done: true},
			{Name: "Queue", Status: "queued"},
		},
	}
	v.write(t, "views/team.md", "---\nentity: kanban\nuid: KANBAN-DEMO\nportfolio: demo-app\npolicies: [R1, R2]\n---\n")
	v.write(t, "somewhere/iteration.md", "---\nentity: sprint\nuid: S1\nboard_ref: KANBAN-DEMO\nportfolio: demo-app\n---\n")
	v.write(t, "somewhere/product.md", "---\nentity: project\nuid: demo-app\n---\n")
	testCases := []struct{ id, status, lane, check, badge string }{
		{"CANONICAL", "building", "Working", " ", ""},
		{"ALIAS", " wiP ", "Working", " ", ""},
		{"FINISHED", "released", "Released", "x", ""},
		{"EMPTY", "", "Queue", " ", ""},
		{"UNKNOWN", "paused", "Queue", " ", " · [paused]"},
	}
	for _, tc := range testCases {
		v.write(t, "items/"+tc.id+".md", fmt.Sprintf("---\nentity: task\nuid: %s\nlabel: Ticket\nstate: %q\nportfolio: demo-app\nboard_ref: KANBAN-DEMO\niteration: S1\nworker: dev\n---\nOriginal body\n", tc.id, tc.status))
	}
	v.index(t)
	r, board := v.board(t, "", "", "")
	var headings []string
	for line := range strings.SplitSeq(board, "\n") {
		if name, ok := strings.CutPrefix(line, "## "); ok {
			headings = append(headings, name)
		}
	}
	if !slices.Equal(headings, []string{"Working", "Released", "Queue"}) ||
		!reflect.DeepEqual(r.CountsByLane, map[string]int{"Working": 2, "Released": 1, "Queue": 2}) {
		t.Fatalf("configured headings %q and lane counts %+v", headings, r.CountsByLane)
	}
	for _, tc := range testCases {
		t.Run(tc.id, func(t *testing.T) {
			for _, card := range cards(t, board, tc.lane) {
				if strings.HasPrefix(card, "- ["+tc.check+"] "+tc.id+" Ticket ") {
					for _, want := range []string{"[Task](../items/" + tc.id + ".md)", "[S1](../somewhere/iteration.md)", "@dev", tc.badge} {
						if !strings.Contains(card, want) {
							t.Errorf("card %q missing %q", card, want)
						}
					}
					return
				}
			}
			t.Errorf("missing %s with checkbox [%s] in lane %s", tc.id, tc.check, tc.lane)
		})
	}
	fm := v.indexedNote(t, r.KanbanPath).Frontmatter
	if fm["entity"] != "kanban" || fm["uid"] != "KANBAN-DEMO" || fm["portfolio"] != "demo-app" ||
		fm["kanban-plugin"] != "board" || fm["label"] == nil || !reflect.DeepEqual(fm["policies"], []any{"R1", "R2"}) {
		t.Fatalf("generated board metadata: %+v", fm)
	}
	fresh, _ := v.board(t, "demo-app", "", "views/new.md")
	newFields := v.indexedNote(t, fresh.KanbanPath).Frontmatter
	wantFields := map[string]any{
		"entity": string(model.NodeKindKanban), "portfolio": "demo-app", "label": "demo-app Task Board", "kanban-plugin": "board",
	}
	if !reflect.DeepEqual(newFields, wantFields) {
		t.Errorf("new board frontmatter = %+v, want %+v", newFields, wantFields)
	}
	for _, literal := range []string{"kind", "id", "title", "project", "rules"} {
		if _, exists := fm[literal]; exists {
			t.Errorf("existing board contains unmapped key %q: %+v", literal, fm)
		}
	}

	// Alias and unknown statuses stay intact while the user leaves their cards in place.
	v.write(t, r.KanbanPath, dragCard(t, board, "EMPTY", "Queue", "Released"))
	applied, err := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, "")
	if err != nil || len(applied.Updated) != 1 || applied.Updated[0].TaskID != "EMPTY" || applied.Unchanged != 4 {
		t.Fatalf("apply configured board = %+v, %v", applied, err)
	}
	n := v.indexedNote(t, "EMPTY")
	if n.Frontmatter["state"] != "released" || n.Status == nil || *n.Status != "released" || n.Frontmatter["status"] != nil ||
		n.Content != readText(t, filepath.Join(v.root, "items/EMPTY.md")) || !strings.HasSuffix(n.Content, "Original body\n") {
		t.Errorf("applied task has wrong disk content or indexed metadata: %+v", n)
	}
}

func TestProjectAndSprintFilters(t *testing.T) {
	v := newVault(t)
	v.cfg.Schema.DefaultKanbanPath = "views/default.md"
	for _, task := range []struct{ id, project, sprint string }{
		{"ONE", "P", "S"}, {"TWO", "P", "Elsewhere"}, {"THREE", "Other", "S"},
	} {
		v.write(t, "tasks/"+task.id+".md", fmt.Sprintf("---\nkind: task\nid: %s\nproject: %s\nsprint: %s\n---\n", task.id, task.project, task.sprint))
	}
	v.index(t)
	for _, tc := range []struct {
		project, sprint, output, path, scope string
		want                                 []string
	}{
		{"P", "", "", "views/default.md", "P", []string{"ONE", "TWO"}},
		{"", "S", "views/sprint.md", "views/sprint.md", "S", []string{"ONE", "THREE"}},
		{"P", "S", "views/scoped.md", "views/scoped.md", "P / S", []string{"ONE"}},
		{"missing", "", "views/empty.md", "views/empty.md", "missing", nil},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			r, board := v.board(t, tc.project, tc.sprint, tc.output)
			if r.KanbanPath != tc.path || r.TotalTasks != len(tc.want) || !strings.Contains(board, "\n# "+tc.scope+" Task Board\n") {
				t.Fatalf("scope %q produced %+v\n%s", tc.scope, r, board)
			}
			laneCards := cards(t, board, "To Do")
			if len(laneCards) != len(tc.want) {
				t.Errorf("got cards %v, want IDs %v", laneCards, tc.want)
			}
			for _, id := range tc.want {
				if !strings.Contains(board, "- [ ] "+id+" ") || !strings.Contains(board, "[Task](../tasks/"+id+".md)") {
					t.Errorf("missing card or relative link for %s in\n%s", id, board)
				}
			}
		})
	}
}

func TestBoardsScopeTasksThroughSprintMembership(t *testing.T) {
	v := newVault(t)
	v.write(t, "note.md", "---\nkind: project\nid: P\n---\n")
	boards := []struct{ id, metadata, reference string }{
		{"A", "id: BOARD-A\n", "BOARD-A"},
		{"B", "id: BOARD-B\n", "BOARD-B"},
		{"C", "", "'[[views/C]]'"},
	}
	for _, board := range boards {
		id := board.id
		v.write(t, "views/"+id+".md", "---\nkind: kanban\n"+board.metadata+"project: P\n---\n")
		v.write(t, "sprints/"+id+".md", fmt.Sprintf("---\nkind: sprint\nid: SPRINT-%s\nkanban: %s\n---\n", id, board.reference))
		v.write(t, "items/"+id+".md", fmt.Sprintf("---\nkind: task\nid: TASK-%s\nsprint: SPRINT-%s\n---\n", id, id))
	}
	v.index(t)
	for _, board := range boards {
		id := board.id
		t.Run("BOARD-"+id, func(t *testing.T) {
			r, board := v.board(t, "", "", "views/"+id+".md")
			lane := cards(t, board, "To Do")
			if r.TotalTasks != 1 || len(lane) != 1 || !strings.HasPrefix(lane[0], "- [ ] TASK-"+id+" ") ||
				!strings.Contains(lane[0], "[SPRINT-"+id+"](../sprints/"+id+".md)") {
				t.Fatalf("sprint-scoped board %s has cards %q", id, lane)
			}
		})
	}
	r, _ := v.board(t, "P", "", "views/project.md")
	if r.TotalTasks != len(boards) {
		t.Errorf("project board omitted tasks belonging through board and sprint: %+v", r)
	}
}

func TestSortedCardsAndWorkflowAttachments(t *testing.T) {
	v := newVault(t)
	// Reverse file names so that a path-sorted search cannot accidentally pass.
	for i := range 24 {
		v.write(t, fmt.Sprintf("task-%02d.md", 23-i), fmt.Sprintf("---\nkind: task\nid: T%02d\nproject: P%d\nsprint: S%d\nstatus: done\n---\n", i, i%2, i%3))
	}
	for path, entry := range map[string]struct{ metadata, body string }{
		"special.md":    {"kind: task\nid: CUSTOM\ntitle: |-\n  Multi-line\n  title\nstatus: Parked\nevidence: [PROOF]", ""},
		"a-proof.md":    {"kind: evidence\nid: PROOF", ""},
		"z-proof.md":    {"kind: evidence\ntask: '[[CUSTOM]]'", ""},
		"a-handoff.md":  {"kind: handoff\ntask: CUSTOM", "## 交接时间 · 2026-12-10T02:00:00Z\n"},
		"z-handoff.md":  {"kind: handoff\ntask: CUSTOM", "## 交接时间 · 2026-12-10T09:00:00+08:00\n"},
		"a-approval.md": {"kind: approval\ntask: CUSTOM\ndecision: approved", "提交时间：2026-12-08T06:00:00Z\n\n## 审批记录 · 2026-12-10T00:00:00Z\n"},
		"z-approval.md": {"kind: approval\ntask: CUSTOM\ndecision: pending", "提交时间：2026-12-08T06:00:00Z\n\n## 重新提交审批 · 2026-12-09T17:00:00Z\n"},
	} {
		v.write(t, path, "---\n"+entry.metadata+"\n---\n\n"+entry.body)
	}
	v.index(t)
	r, board := v.board(t, "", "", "")
	done := cards(t, board, "Done")
	if r.TotalTasks != 25 || len(done) != 24 {
		t.Fatalf("got %d tasks and %d completed cards, want 25 and 24", r.TotalTasks, len(done))
	}
	// Each row below is one (project, sprint), followed by its ordered task IDs.
	wantIDs := strings.Fields(`
		T00 T06 T12 T18
		T04 T10 T16 T22
		T02 T08 T14 T20
		T03 T09 T15 T21
		T01 T07 T13 T19
		T05 T11 T17 T23`)
	for i, id := range wantIDs {
		if !strings.HasPrefix(done[i], "- [x] "+id+" ") {
			t.Errorf("card %d = %q, want completed task %s", i, done[i], id)
		}
	}
	want := "- [ ] CUSTOM Multi-line title · [Task](special.md) · [Parked] · [Evidence(2)](a-proof.md) · [Handoff](a-handoff.md) · [Approval(approved)](a-approval.md)"
	if got := cards(t, board, "To Do"); !slices.Equal(got, []string{want}) {
		t.Errorf("attached workflow records: got %q, want %q", got, want)
	}
	v.write(t, "z-handoff.md", "---\nkind: handoff\ntask: CUSTOM\ncreated_at: 2027-01-01\nupdated_at: 2020-01-01\n---\n## 交接时间 · 2000-01-01\n")
	v.write(t, "z-approval.md", "---\nkind: approval\ntask: CUSTOM\ndecision: pending\ncreated_at: 2020-01-01\nupdated_at: '2027-01-01'\n---\n提交时间：2000-01-01\n")
	v.index(t)
	_, board = v.board(t, "", "", "")
	want = strings.ReplaceAll(want, "a-handoff.md", "z-handoff.md")
	want = strings.ReplaceAll(want, "[Approval(approved)](a-approval.md)", "[Approval(pending)](z-approval.md)")
	if got := cards(t, board, "To Do"); !slices.Equal(got, []string{want}) {
		t.Errorf("indexed workflow dates: got %q, want %q", got, want)
	}
}

func TestDuplicateTaskIDsOrderedAndLinkedByPath(t *testing.T) {
	v := newVault(t)
	const task = "---\nkind: task\nid: SHARED\ntitle: Duplicate\nstatus: blocked\n---\n"
	v.write(t, "z-task.md", task)
	v.write(t, "history.md", "---\nkind: handoff\ntask: z-task.md\n---\n")
	v.index(t)
	// Insert the lexicographically first path last so row order differs from path order.
	v.write(t, "a-task.md", task)
	v.index(t)
	r, board := v.board(t, "", "", "")
	want := []string{
		"- [ ] SHARED Duplicate · [Task](a-task.md)",
		"- [ ] SHARED Duplicate · [Task](z-task.md) · [Handoff](history.md)",
	}
	if got := cards(t, board, "Blocked"); r.TotalTasks != 2 || !slices.Equal(got, want) {
		t.Errorf("duplicate-ID cards = %q, want %q", got, want)
	}
}

func TestRetryIndexesUnchangedBoard(t *testing.T) {
	v := newVault(t)
	v.cfg.Schema.Frontmatter.KindKey = "type"
	v.write(t, "task.md", "---\ntype: task\nid: T\n---\n")
	v.index(t)
	v.write(t, "broken.md", "# Storage failure probe\n")
	testutil.RejectIndexPath(v.st.Ent(), "broken.md")
	if _, err := kanban.Sync(t.Context(), v.root, v.cfg, v.st, "", "", ""); err == nil {
		t.Fatal("expected the injected index write failure")
	}
	content := readText(t, filepath.Join(v.root, "kanban.md"))
	if err := os.Remove(filepath.Join(v.root, "broken.md")); err != nil {
		t.Fatal(err)
	}
	r, board := v.board(t, "", "", "")
	if r.Changed || r.TotalTasks != 1 || content != board {
		t.Fatalf("retry rewrote the board or lost its task: %+v", r)
	}
	n, err := v.st.GetNote(t.Context(), r.KanbanPath)
	if err != nil || n == nil || n.Kind != model.NodeKindKanban || n.Content != board || n.Frontmatter["type"] != string(model.NodeKindKanban) {
		t.Fatalf("retry did not restore the indexed board: %+v, err = %v", n, err)
	}
	if _, found := n.Frontmatter["kind"]; found {
		t.Errorf("board with configured kind_key=type also emitted kind: %+v", n.Frontmatter)
	}
}

func TestRejectsInvalidBoardDestinations(t *testing.T) {
	v := newVault(t)
	v.root = filepath.Join(v.root, "vault")
	v.write(t, "config.toml", "keep")
	const source = "---\nkind: task\nid: TASK\nstatus: todo\n---\n"
	v.write(t, "task.md", source)
	v.index(t)
	outside := filepath.Join(filepath.Dir(v.root), "outside.md")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside.md", outside, "config.toml"} {
		if _, err := kanban.Sync(t.Context(), v.root, v.cfg, v.st, "", "", path); err == nil {
			t.Errorf("accepted invalid board destination %q", path)
		}
		if _, err := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, path); err == nil {
			t.Errorf("applied invalid board path %q", path)
		}
	}
	if readText(t, outside) != "keep" || readText(t, filepath.Join(v.root, "config.toml")) != "keep" {
		t.Error("invalid destination was overwritten")
	}
	t.Run("linked directory", func(t *testing.T) {
		dir := filepath.Join(filepath.Dir(v.root), "outside-dir")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "board.md"), []byte("---\nkind: kanban\n---\n\n## 进行中\n\n- [ ] TASK\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS == "windows" {
			// Junctions work without the Windows symbolic-link privilege.
			cmd := exec.Command("cmd.exe", "/D", "/C", "mklink", "/J", "linked", `..\outside-dir`)
			cmd.Dir = v.root
			if msg, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("creating test junction: %v: %s", err, msg)
			}
		} else if err := os.Symlink(dir, filepath.Join(v.root, "linked")); err != nil {
			t.Fatal(err)
		}
		if _, err := kanban.Sync(t.Context(), v.root, v.cfg, v.st, "", "", "linked/new/board.md"); err == nil {
			t.Error("accepted a directory link outside the vault")
		}
		if _, err := kanban.ApplyBoard(t.Context(), v.root, v.cfg, v.st, "linked/board.md"); err == nil {
			t.Error("applied a board via a directory link outside the vault")
		}
		if readText(t, filepath.Join(v.root, "task.md")) != source {
			t.Error("outside board changed the task")
		}
		if _, err := os.Stat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
			t.Errorf("outside destination should be untouched, stat returned %v", err)
		}
	})
}
