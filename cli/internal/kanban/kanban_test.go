package kanban_test

import (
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
	v := newVault(t)
	repo := filepath.Join("..", "..", "..")
	demo := filepath.Join("projects", "demo-app")
	if err := os.CopyFS(filepath.Join(v.root, demo), os.DirFS(filepath.Join(repo, demo))); err != nil {
		t.Fatal(err)
	}
	v.index(t)
	r, board := v.board(t, "", "", "")
	wantCounts := map[string]int{"阻塞": 0, "待处理": 1, "进行中": 0, "待审批": 1, "已完成": 0}
	if r.KanbanPath != "kanban.md" || r.TotalTasks != 2 || !r.Changed || !reflect.DeepEqual(r.CountsByLane, wantCounts) {
		t.Fatalf("unexpected initial report: %+v", r)
	}
	var headings []string
	for line := range strings.SplitSeq(board, "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			headings = append(headings, heading)
		}
	}
	if want := []string{"阻塞", "待处理", "进行中", "待审批", "已完成"}; !slices.Equal(headings, want) {
		t.Errorf("lane headings = %q, want %q", headings, want)
	}
	const base = "projects/demo-app/sprints/sprint-01/"
	const taskOne = base + "task-01/"
	wantReview := "- [ ] DEMO-01 建立增量索引与任务交接 · [任务](" + taskOne + "spec.md) · @codex · [证据(1)](" +
		taskOne + "evidence-01.md) · [交接](" + taskOne + "handoff-01.md) · [审批(pending)](" + taskOne + "approval.md)"
	wantTodo := "- [ ] DEMO-02 接入外部知识库自动化测试 · [任务](" + base + "task-02/spec.md)"
	for lane, want := range map[string]string{"待审批": wantReview, "待处理": wantTodo} {
		if got := cards(t, board, lane); !slices.Equal(got, []string{want}) {
			t.Errorf("cards in %s = %q, want %q", lane, got, want)
		}
	}
	indexed, err := v.st.GetNote(t.Context(), r.KanbanPath)
	if err != nil || indexed == nil || indexed.Kind != "kanban" || indexed.Content != board {
		t.Fatalf("indexed board = %+v, err = %v", indexed, err)
	}
	if indexed.Frontmatter["kanban-plugin"] != "board" || indexed.Title != "TheForest 任务看板" {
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
	if !updated.Changed || updated.TotalTasks != 2 || updated.CountsByLane["待处理"] != 0 || updated.CountsByLane["进行中"] != 1 {
		t.Fatalf("expected an updated board after the task changed: %+v", updated)
	}
	if got := cards(t, content, "进行中"); !slices.Equal(got, []string{wantTodo}) || len(cards(t, content, "待处理")) != 0 {
		t.Errorf("expected DEMO-02 to move from 待处理 to 进行中:\n%s", content)
	}
}

func TestStatusAliasesAndCustomBadges(t *testing.T) {
	v := newVault(t)
	groups := []struct {
		lane     string
		statuses []string
	}{
		{"阻塞", []string{" BLOCKED ", "阻塞"}},
		{"待处理", []string{"", "todo", "backlog", "pending", "待处理", "OnHold"}},
		{"进行中", []string{"in_progress", "in-progress", "Doing", "active", "进行中"}},
		{"待审批", []string{"pending_approval", "review", "in_review", "待审批"}},
		{"已完成", []string{"done", "Completed", "closed", "已完成"}},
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
				if group.lane == "已完成" {
					check = "x"
				}
				id := fmt.Sprintf("T%d-%d", i, j)
				want := fmt.Sprintf("- [%s] %s Alias · [任务](%s.md)", check, id, id)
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
			if r.KanbanPath != tc.path || r.TotalTasks != len(tc.want) || !strings.Contains(board, "\n# "+tc.scope+" 任务看板\n") {
				t.Fatalf("scope %q produced %+v\n%s", tc.scope, r, board)
			}
			laneCards := cards(t, board, "待处理")
			if len(laneCards) != len(tc.want) {
				t.Errorf("got cards %v, want IDs %v", laneCards, tc.want)
			}
			for _, id := range tc.want {
				if !strings.Contains(board, "- [ ] "+id+" ") || !strings.Contains(board, "[任务](../tasks/"+id+".md)") {
					t.Errorf("missing card or relative link for %s in\n%s", id, board)
				}
			}
		})
	}
}

func TestSortedCardsAndWorkflowAttachments(t *testing.T) {
	v := newVault(t)
	// Reverse file names so that a path-sorted search cannot accidentally pass.
	for i := range 24 {
		v.write(t, fmt.Sprintf("task-%02d.md", 23-i), fmt.Sprintf("---\nkind: task\nid: T%02d\nproject: P%d\nsprint: S%d\nstatus: done\n---\n", i, i%2, i%3))
	}
	for path, metadata := range map[string]string{
		"special.md":    "kind: task\nid: CUSTOM\ntitle: |-\n  Multi-line\n  title\nstatus: Parked\nevidence: [PROOF]",
		"a-proof.md":    "kind: evidence\nid: PROOF",
		"z-proof.md":    "kind: evidence\ntask: '[[CUSTOM]]'",
		"a-handoff.md":  "kind: handoff\ntask: CUSTOM\ncreated_at: 2026-12-10T02:00:00Z",
		"z-handoff.md":  "kind: handoff\ntask: CUSTOM\ncreated_at: 2026-12-10T09:00:00+08:00",
		"a-approval.md": "kind: approval\ntask: CUSTOM\nupdated_at: 2026-12-10\ndecision: approved",
		"z-approval.md": "kind: approval\ntask: CUSTOM\nupdated_at: 2026-12-09T17:00:00Z\ndecision: pending",
	} {
		v.write(t, path, "---\n"+metadata+"\n---\n")
	}
	v.index(t)
	r, board := v.board(t, "", "", "")
	done := cards(t, board, "已完成")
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
	want := "- [ ] CUSTOM Multi-line title · [任务](special.md) · [Parked] · [证据(2)](a-proof.md) · [交接](a-handoff.md) · [审批(approved)](a-approval.md)"
	if got := cards(t, board, "待处理"); !slices.Equal(got, []string{want}) {
		t.Errorf("attached workflow records: got %q, want %q", got, want)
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
		"- [ ] SHARED Duplicate · [任务](a-task.md)",
		"- [ ] SHARED Duplicate · [任务](z-task.md) · [交接](history.md)",
	}
	if got := cards(t, board, "阻塞"); r.TotalTasks != 2 || !slices.Equal(got, want) {
		t.Errorf("duplicate-ID cards = %q, want %q", got, want)
	}
}

func TestRetryIndexesUnchangedBoard(t *testing.T) {
	v := newVault(t)
	v.cfg.Schema.Frontmatter.KindKey = "type"
	v.write(t, "task.md", "---\ntype: task\nid: T\n---\n")
	v.index(t)
	v.write(t, "broken.md", "---\nid: [\n---\n")
	if _, err := kanban.Sync(t.Context(), v.root, v.cfg, v.st, "", "", ""); err == nil {
		t.Fatal("expected indexing invalid YAML to fail")
	}
	content := readText(t, filepath.Join(v.root, "kanban.md"))
	v.write(t, "broken.md", "# Repaired\n")
	r, board := v.board(t, "", "", "")
	if r.Changed || r.TotalTasks != 1 || content != board {
		t.Fatalf("retry rewrote the board or lost its task: %+v", r)
	}
	n, err := v.st.GetNote(t.Context(), r.KanbanPath)
	if err != nil || n == nil || n.Kind != "kanban" || n.Content != board || n.Frontmatter["kind"] != "kanban" || n.Frontmatter["type"] != "kanban" {
		t.Fatalf("retry did not restore the indexed board: %+v, err = %v", n, err)
	}
}

func TestRejectsInvalidBoardDestinations(t *testing.T) {
	v := newVault(t)
	v.root = filepath.Join(v.root, "vault")
	v.write(t, "config.toml", "keep")
	outside := filepath.Join(filepath.Dir(v.root), "outside.md")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside.md", outside, "config.toml"} {
		if _, err := kanban.Sync(t.Context(), v.root, v.cfg, v.st, "", "", path); err == nil {
			t.Errorf("accepted invalid board destination %q", path)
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
		if _, err := os.Stat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
			t.Errorf("outside destination should be untouched, stat returned %v", err)
		}
	})
}
