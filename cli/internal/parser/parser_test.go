package parser

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"theforest/cli/internal/model"
)

var testKeys = model.FrontmatterKeys{
	KindKey: "kind", IDKey: "id", TitleKey: "title", StatusKey: "status",
	ProjectKey: "project", KanbanKey: "kanban", SprintKey: "sprint", TaskKey: "task",
	RulesKey: "rules", ScopeKey: "scope", TagsKey: "tags", OwnerKey: "owner", AssigneeKey: "assignee",
	DecisionKey: "decision", FromAgentKey: "from_agent", ToAgentKey: "to_agent",
	EvidenceKey: "evidence", DependsOnKey: "depends_on", RelatedKey: "related", NextFilesKey: "next_files",
	CreatedAtKey: "created_at", UpdatedAtKey: "updated_at",
}

func TestHashAndCanonicalPath(t *testing.T) {
	// 内容哈希按原始字节计算，记录键则只取规范化相对路径的哈希前 24 位。
	for _, raw := range []string{"", "abc", "中文\r\n"} {
		want := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
		if got := SHA256Hex([]byte(raw)); got != want {
			t.Errorf("SHA256Hex(%q) = %q, want %q", raw, got, want)
		}
	}
	for _, tc := range []struct{ path, want string }{
		{"custom/笔记.md", "custom/笔记.md"},
		{`./custom\old\..\笔记.md`, "custom/笔记.md"},
		{"../../knowledge//./index.md", "knowledge/index.md"},
		{"archive/../../../index.md", "index.md"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if got := NormalizeRelPath(tc.path); got != tc.want {
				t.Errorf("NormalizeRelPath = %q, want %q", got, tc.want)
			}
			wantKey := fmt.Sprintf("%x", sha256.Sum256([]byte(tc.want)))[:24]
			if got := RecordKey(tc.path); got != wantKey {
				t.Errorf("RecordKey = %q, want %q", got, wantKey)
			}
		})
	}
}

func TestTimestampFrontmatter(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"2026-01-01T00:30:00+08:00", "2025-12-31T16:30:00Z"},
		{`"2026-01-01T00:00:00.123456789Z"`, "2026-01-01T00:00:00.123456789Z"},
		{"2026-01-01", "2026-01-01T00:00:00Z"},
		{"'2026-01-01'", "2026-01-01T00:00:00Z"},
	} {
		n, err := ParseMarkdown("time.md", "---\ncreated_at: "+tc.raw+"\n---\n", testKeys)
		if err != nil || n.CreatedAt == nil || n.UpdatedAt != nil || n.CreatedAt.Location() != time.UTC ||
			n.CreatedAt.Format(time.RFC3339Nano) != tc.want {
			t.Errorf("created_at %s => %v, %v", tc.raw, n.CreatedAt, err)
		}
	}
	for _, key := range []string{"created_at", "updated_at"} {
		for _, raw := range []string{"null", "42", "[]", "false", "''", "'2026-02-31'"} {
			_, err := ParseMarkdown("broken.md", "---\n"+key+": "+raw+"\n---\n", testKeys)
			if err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "broken.md") {
				t.Errorf("%s: %s => %v", key, raw, err)
			}
		}
	}
}

func TestParseTask(t *testing.T) {
	const path = "projects/demo-app/sprints/sprint-01/task-01/spec.md"
	// BOM 参与哈希和偏移计算。CRLF 和多字节汉字使字节偏移、字符数和行数彼此不同。
	raw := "\uFEFF" + strings.Join([]string{
		"---", "kind: task", "id: DEMO-01", "title: 任务说明", "status: active",
		"project: demo-app", "sprint: SPRINT-01", "task: PARENT-01", "owner: lee",
		"assignee: codex", "tags: [zebra, same]", "evidence: [EV-1]", "depends_on: [TASK-0]",
		"related: [NOTE-1]", "extra: 保留", "---", "",
		"# 实施记录", "正文 #alpha #same", "## 链接",
		"[图谱](../../../../../knowledge/graph-index-notes.md)",
		"[原稿](draft%20%23%25.md#part) ~~[[NOTE-1#章节|笔记别名]]~~",
		"[内含 #label](approval.md) [外部](https://example.org/note.md) [旧站](http://example.org/x) [邮箱](mailto:lee@example.org) [本页](#section)",
		"`#inline [[false]]`", "```md", "# 伪标题", "[忽略](false.md) #fenced", "```",
		"### 核查", "子节正文", "## 结束", "完成。",
	}, "\r\n")
	note, err := ParseMarkdown(path, raw, testKeys)
	if err != nil {
		t.Fatal(err)
	}
	checkFields(t, note, "task", "DEMO-01", "任务说明")
	if note.RelPath != path || note.Frontmatter["extra"] != "保留" {
		t.Errorf("RelPath = %q, extra = %v", note.RelPath, note.Frontmatter["extra"])
	}
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(raw))); note.ContentHash != want {
		t.Errorf("ContentHash = %q, want %q", note.ContentHash, want)
	}
	for _, tc := range []struct {
		field string
		got   *string
		want  string
	}{
		{"status", note.Status, "active"}, {"project", note.Project, "demo-app"},
		{"sprint", note.Sprint, "SPRINT-01"}, {"task", note.Task, "PARENT-01"},
		{"owner", note.Owner, "lee"}, {"assignee", note.Assignee, "codex"},
	} {
		if tc.got == nil || *tc.got != tc.want {
			t.Errorf("%s must equal %q, got %v", tc.field, tc.want, tc.got)
		}
	}
	for _, tc := range []struct {
		field     string
		got, want []string
	}{
		{"tags", note.Tags, []string{"alpha", "same", "zebra"}},
		{"evidence", note.EvidenceRefs, []string{"EV-1"}},
		{"depends_on", note.DependsOn, []string{"TASK-0"}},
		{"related", note.Related, []string{"NOTE-1"}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s = %q, want %q", tc.field, tc.got, tc.want)
		}
	}
	// 每节包含子节，到下一个同级或更高层标题为止。最后一节一直延伸到文件末尾。
	start := func(marker string) int { return strings.Index(raw, marker) }
	end := start("## 结束")
	wantHeadings := []model.Heading{
		{Level: 1, Text: "实施记录", Line: 18, ByteStart: start("# 实施记录"), ByteEnd: len(raw)},
		{Level: 2, Text: "链接", Line: 20, ByteStart: start("## 链接"), ByteEnd: end},
		{Level: 3, Text: "核查", Line: 29, ByteStart: start("### 核查"), ByteEnd: end},
		{Level: 2, Text: "结束", Line: 31, ByteStart: end, ByteEnd: len(raw)},
	}
	for i, h := range wantHeadings {
		wantHeadings[i].BodyStart = h.ByteStart + strings.IndexByte(raw[h.ByteStart:], '\n') + 1
	}
	if !slices.Equal(note.Headings, wantHeadings) {
		t.Errorf("Headings = %+v, want %+v", note.Headings, wantHeadings)
	}
	// URL 中原样的 # 是锚点，%23 和 %25 解码后则属于文件名。
	dir := "projects/demo-app/sprints/sprint-01/task-01/"
	wantLinks := []model.LinkRef{
		{Target: "knowledge/graph-index-notes.md", Display: "图谱", Kind: model.LinkKindMarkdown},
		{Target: dir + "draft #%.md", Display: "原稿", Kind: model.LinkKindMarkdown},
		{Target: "NOTE-1", Display: "笔记别名", Kind: model.LinkKindWikilink},
		{Target: dir + "approval.md", Display: "内含 #label", Kind: model.LinkKindMarkdown},
	}
	if len(note.Links) != len(wantLinks) {
		t.Errorf("Links = %+v, want %d links", note.Links, len(wantLinks))
	}
	for _, link := range wantLinks {
		if !slices.Contains(note.Links, link) {
			t.Errorf("Links missing %+v", link)
		}
	}
}

func checkFields(t *testing.T, note model.ParsedNote, kind model.NodeKind, id, title string) {
	t.Helper()
	if note.Kind != kind || note.NoteID != id || note.Title != title {
		t.Errorf("kind, id, title = %q, %q, %q; want %q, %q, %q", note.Kind, note.NoteID, note.Title, kind, id, title)
	}
}

func checkOptional[T ~string](t *testing.T, name string, got *T, want T) {
	t.Helper()
	if got == nil {
		t.Errorf("%s is nil, want %q", name, want)
	} else if *got != want {
		t.Errorf("%s = %q, want %q", name, *got, want)
	}
}

func TestParseNodeKinds(t *testing.T) {
	metadata := map[model.NodeKind]string{
		model.NodeKindRule:   "scope: global\n",
		model.NodeKindKanban: "project: demo-app\n",
	}
	for _, value := range model.NodeKind("").Values() {
		t.Run(value, func(t *testing.T) {
			kind := model.NodeKind(value)
			raw := "---\nkind: " + value + "\n" + metadata[kind] + "---\n"
			note, err := ParseMarkdown("entry.md", raw, testKeys)
			if err != nil {
				t.Fatal(err)
			}
			checkFields(t, note, kind, "entry", "entry")
			switch kind {
			case model.NodeKindRule:
				checkOptional(t, "scope", note.RuleScope, model.RuleScopeGlobal)
			case model.NodeKindKanban:
				checkOptional(t, "project", note.Project, "demo-app")
			}
		})
	}
}

func TestParseOptionalEnums(t *testing.T) {
	for _, decision := range model.ApprovalDecision("").Values() {
		t.Run("decision/"+decision, func(t *testing.T) {
			raw := "---\nkind: approval\ndecision: ' " + strings.ToUpper(decision) + " '\n---\n"
			note, err := ParseMarkdown("review.md", raw, testKeys)
			if err != nil {
				t.Fatal(err)
			}
			checkOptional(t, "decision", note.Decision, model.ApprovalDecision(decision))
		})
	}
	for _, scope := range model.RuleScope("").Values() {
		t.Run("scope/"+scope, func(t *testing.T) {
			raw := "---\nkind: rule\nscope: ' " + strings.ToUpper(scope) + " '\n---\n"
			note, err := ParseMarkdown("rule.md", raw, testKeys)
			if err != nil {
				t.Fatal(err)
			}
			checkOptional(t, "scope", note.RuleScope, model.RuleScope(scope))
		})
	}
	for _, fields := range []string{"", "kind: null\ndecision: null\nscope: null\n", "kind: ''\ndecision: ''\nscope: ''\n"} {
		note, err := ParseMarkdown("entry.md", "---\n"+fields+"---\n", testKeys)
		if err != nil {
			t.Fatalf("fields %q: %v", fields, err)
		}
		if note.Kind != model.NodeKindNote || note.RuleScope != nil || note.Decision != nil {
			t.Errorf("fields %q: got kind %q, scope %v, decision %v", fields, note.Kind, note.RuleScope, note.Decision)
		}
	}
}

func TestRejectInvalidEnums(t *testing.T) {
	for _, tc := range []struct{ name, fields string }{
		{"unknown kind", "kind: unknown"},
		{"unknown decision", "kind: approval\ndecision: rejected"},
		{"unknown scope", "kind: rule\nscope: local"},
		{"numeric kind", "kind: 42"},
		{"boolean decision", "kind: approval\ndecision: false"},
		{"list scope", "kind: rule\nscope: [global]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseMarkdown("entry.md", "---\n"+tc.fields+"\n---\n", testKeys); err == nil {
				t.Errorf("accepted invalid frontmatter %q", tc.fields)
			}
		})
	}
}

func TestParseFallbacks(t *testing.T) {
	for _, tc := range []struct{ name, path, raw, id, title string }{
		{"首个一级标题", "other/entry.md", "## 小节\n# 主标题\n# 另一个标题\n", "other/entry", "主标题"},
		{"文件名", "随笔/一月记录.md", "只有正文。", "随笔/一月记录", "一月记录"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			note, err := ParseMarkdown(tc.path, tc.raw, testKeys)
			if err != nil {
				t.Fatal(err)
			}
			checkFields(t, note, "note", tc.id, tc.title)
		})
	}
}

func TestCustomKeys(t *testing.T) {
	keys := model.FrontmatterKeys{
		KindKey: "类型", IDKey: "编号", TitleKey: "标题", StatusKey: "状态",
		ProjectKey: "项目", KanbanKey: "看板", SprintKey: "迭代", TaskKey: "任务",
		RulesKey: "规则", ScopeKey: "范围", TagsKey: "标签", OwnerKey: "负责人", AssigneeKey: "执行人",
		DecisionKey: "审批决定", FromAgentKey: "发起者", ToAgentKey: "接收者",
		EvidenceKey: "证据", DependsOnKey: "依赖", RelatedKey: "关联", NextFilesKey: "优先阅读文件",
		CreatedAtKey: "创建时间", UpdatedAtKey: "更新时间",
	}
	// 所有字段使用自定义键，列表字段也可接收单个字符串。
	raw := strings.Join([]string{
		"---", "类型: task", "编号: T1", "标题: 自定义标题", "状态: active",
		"项目: P1", "看板: K1", "迭代: S1", "任务: T0", "规则: R1", "范围: sprint",
		"标签: tag", "负责人: Li", "执行人: Wu", "证据: E1", "依赖: T2", "关联: N1",
		"审批决定: pending", "发起者: coder", "接收者: reviewer", "优先阅读文件: custom/entry.md",
		"---", "# 标题", "",
	}, "\n")
	note, err := ParseMarkdown("任意/路径.md", raw, keys)
	if err != nil {
		t.Fatal(err)
	}
	checkFields(t, note, model.NodeKindTask, "T1", "自定义标题")
	checkOptional(t, "审批决定", note.Decision, model.ApprovalPending)
	checkOptional(t, "范围", note.RuleScope, model.RuleScopeSprint)
	for _, tc := range []struct {
		name string
		got  *string
		want string
	}{
		{"状态", note.Status, "active"}, {"项目", note.Project, "P1"}, {"看板", note.Kanban, "K1"}, {"迭代", note.Sprint, "S1"},
		{"任务", note.Task, "T0"}, {"负责人", note.Owner, "Li"}, {"执行人", note.Assignee, "Wu"},
		{"交接发起者", note.FromAgent, "coder"}, {"交接接收者", note.ToAgent, "reviewer"},
	} {
		checkOptional(t, tc.name, tc.got, tc.want)
	}
	for _, tc := range []struct {
		name string
		got  []string
		want string
	}{
		{"标签", note.Tags, "tag"}, {"规则", note.RuleRefs, "R1"}, {"证据", note.EvidenceRefs, "E1"},
		{"依赖", note.DependsOn, "T2"}, {"关联", note.Related, "N1"},
		{"优先阅读文件", note.NextFiles, "custom/entry.md"},
	} {
		if !slices.Equal(tc.got, []string{tc.want}) {
			t.Errorf("%s = %q, want [%q]", tc.name, tc.got, tc.want)
		}
	}

	t.Run("default names are ignored", func(t *testing.T) {
		raw := strings.Join([]string{
			"---", "kind: rule", "id: T1", "title: default title", "status: active",
			"project: P1", "kanban: K1", "sprint: S1", "task: T0", "rules: R1", "scope: global",
			"tags: tag", "owner: Li", "assignee: Wu", "evidence: E1", "depends_on: T2", "related: N1",
			"decision: pending", "from_agent: coder", "to_agent: reviewer", "next_files: custom/entry.md",
			"---", "# Heading", "",
		}, "\n")
		note, err := ParseMarkdown("custom/entry.md", raw, keys)
		if err != nil {
			t.Fatal(err)
		}
		checkFields(t, note, model.NodeKindNote, "custom/entry", "Heading")
		for field, value := range map[string]*string{
			"status": note.Status, "project": note.Project, "kanban": note.Kanban, "sprint": note.Sprint,
			"task": note.Task, "owner": note.Owner, "assignee": note.Assignee,
			"from_agent": note.FromAgent, "to_agent": note.ToAgent,
		} {
			if value != nil {
				t.Errorf("read default %s = %q", field, *value)
			}
		}
		if note.RuleScope != nil || note.Decision != nil {
			t.Error("read a default scope or decision")
		}
		for field, values := range map[string][]string{
			"tags": note.Tags, "rules": note.RuleRefs, "evidence": note.EvidenceRefs,
			"depends_on": note.DependsOn, "related": note.Related, "next_files": note.NextFiles,
		} {
			if len(values) != 0 {
				t.Errorf("read default %s = %q", field, values)
			}
		}
	})
}

func TestSummary(t *testing.T) {
	// 末尾的四字节字符可以发现按字节而非按 Unicode 字符截断的错误。
	for _, tc := range []struct{ raw, want string }{
		{"短文", "短文"},
		// 反斜线保护的实体保持原文，数字实体解出的 & 不再参与第二次解码。
		{`Fish \&amp; &#38;amp; &amp;`, "Fish &amp; &amp; &"},
		{"# 标题\n\n```go\n代码不进摘要\n```\n\n**第一段**有~~旧~~[材料](entry.md)。\n\n另一段。", "第一段有旧材料。"},
		{strings.Repeat("林", 239) + "🌲尾", strings.Repeat("林", 239) + "🌲"},
	} {
		note, err := ParseMarkdown("index.md", tc.raw, testKeys)
		if err != nil {
			t.Fatal(err)
		}
		if note.Summary != tc.want {
			t.Errorf("Summary = %q, want %q", note.Summary, tc.want)
		}
	}
}

func TestTagBoundaries(t *testing.T) {
	// 结束斜体的下划线属于 Markdown 语法，标签自身的下划线和层级斜杠则属于名称。
	for _, tc := range []struct {
		raw  string
		want []string
	}{
		{"_#em_", []string{"em"}},
		{"#_private #draft_ #草稿/计划", []string{"_private", "draft_", "草稿/计划"}},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			note, err := ParseMarkdown("tags.md", tc.raw, testKeys)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(note.Tags, tc.want) {
				t.Errorf("Tags = %q, want %q", note.Tags, tc.want)
			}
		})
	}
}

func TestFrontmatterYAML(t *testing.T) {
	// 空文档（含纯注释）可以正常解析，提供了内容时则必须是有效的 YAML 映射。
	for _, tc := range []struct {
		name, yaml string
		wantErr    bool
	}{
		{"空", "", false}, {"只有注释", "# 注释\n", false}, {"空映射", "{}\n", false},
		{"非法语法", "tags: [unterminated\n", true}, {"列表", "- first\n- second\n", true},
		{"标量", "text\n", true}, {"显式空值", "null\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "---\n" + tc.yaml + "---\n# 正文\n"
			note, err := ParseMarkdown("any.md", raw, testKeys)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseMarkdown error = %v, wantErr %t", err, tc.wantErr)
			}
			if !tc.wantErr {
				checkFields(t, note, "note", "any", "正文")
			} else if _, err := UpdateFrontmatterFields(raw, map[string]any{"status": "done"}); err == nil {
				t.Error("UpdateFrontmatterFields accepted invalid frontmatter")
			}
		})
	}
}

func TestFallbackKeepsBodyAndOriginalOffsets(t *testing.T) {
	for _, header := range []string{"tags: [unfinished", "- a scalar item", "kind: bogus", "decision: never", "scope: unknown"} {
		t.Run(header, func(t *testing.T) {
			raw := "\uFEFF---\r\n" + header + "\r\n# Hidden [[NO]]\r\n---\r\n# Body\r\n\r\nText #visible [[YES]].\r\n"
			if _, err := ParseMarkdown("docs/bad.MD", raw, testKeys); err == nil {
				t.Fatal("strict parser accepted invalid frontmatter")
			}
			n := ParseMarkdownFallback("docs/bad.MD", raw)
			if n.Kind != model.NodeKindNote || n.NoteID != "docs/bad" || n.Title != "Body" || n.Frontmatter == nil || len(n.Frontmatter) != 0 ||
				n.Content != raw || n.ContentHash != SHA256Hex([]byte(raw)) || !strings.HasPrefix(n.Summary, "Text") ||
				!slices.Equal(n.Tags, []string{"visible"}) || len(n.Links) != 1 || n.Links[0].Target != "YES" {
				t.Fatalf("incorrect fallback: %+v", n)
			}
			if len(n.Headings) != 1 || n.Headings[0].Line != 5 || n.Headings[0].ByteStart != strings.Index(raw, "# Body") ||
				n.Headings[0].ByteEnd != len(raw) {
				t.Fatalf("incorrect heading offsets: %+v", n.Headings)
			}
			section, found, err := ExtractSection(raw, n.Title)
			if err != nil || !found || section != raw[n.Headings[0].ByteStart:] {
				t.Fatalf("read fallback section = %q, %v, %v", section, found, err)
			}
		})
	}
}

func TestExtractSection(t *testing.T) {
	const draft = "## Build Plan Draft\r\n草稿\r\n"
	const child = "### 细节\r\n嵌套内容\r\n"
	const parent = "## Build Plan\r\n计划\r\n" + child
	const last = "## 收尾\r\n结尾"
	const raw = "---\ntitle: 章节测试\n---\n# 目录\r\n" + draft + parent + last
	for _, tc := range []struct {
		query, want string
		found       bool
	}{
		// 完全匹配优先，在没有完全匹配时才选取首个包含查询词的标题。
		{"Build Plan", parent, true}, {"PLAN", draft, true}, {"build plan", parent, true},
		{"细节", child, true}, {"收尾", last, true}, {"缺失", "", false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			got, found, err := ExtractSection(raw, tc.query)
			if err != nil || found != tc.found || got != tc.want {
				t.Errorf("ExtractSection = (%q, %t, %v), want (%q, %t, nil)", got, found, err, tc.want, tc.found)
			}
		})
	}
}

func TestEmptyAndSetextHeadingOffsets(t *testing.T) {
	// 空 ATX 标题没有正文文本，多行 Setext 标题的下划线也不是章节起点。
	const prefix = "导语。\r\n\r\n"
	const empty = "##\r\n空标题后的内容。\r\n\r\n"
	const setext = "标题上行\r\n标题下行\r\n------\r\n最后一段。"
	const raw = prefix + empty + setext
	note, err := ParseMarkdown("test.md", raw, testKeys)
	if err != nil {
		t.Fatal(err)
	}
	if len(note.Headings) != 2 {
		t.Fatalf("Headings = %+v, want two headings", note.Headings)
	}
	for i, tc := range []struct {
		line, start, end int
	}{
		{3, len(prefix), len(prefix + empty)},
		{6, len(prefix + empty), len(raw)},
	} {
		h := note.Headings[i]
		if h.Line != tc.line || h.Level != 2 || h.ByteStart != tc.start || h.ByteEnd != tc.end {
			t.Errorf("heading %d = %+v, want level 2 line %d bytes [%d:%d]", i, h, tc.line, tc.start, tc.end)
		}
	}
	if h := note.Headings[0]; h.Text != "" {
		t.Errorf("empty ATX heading text = %q", h.Text)
	}
	if h := note.Headings[1]; !strings.Contains(h.Text, "标题上行") || !strings.Contains(h.Text, "标题下行") {
		t.Errorf("incomplete Setext heading text = %q", h.Text)
	}
}

func TestDiscoverMarkdownFiles(t *testing.T) {
	root := t.TempDir()
	// 在真实临时目录中打乱建档顺序，检查排序，以及任意深度上按完整目录名忽略。
	for _, path := range []string{
		"z/custom/inside.md", "ignored/no.md", "a/child/ignored/no.md", "ignored-also/yes.md",
		"memos/nested/entry.md", "memos/readme.txt", "a.md",
	} {
		abs := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(path), 0644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := DiscoverMarkdownFiles(root, []string{"ignored"})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, file := range got {
		paths = append(paths, file.RelPath)
		wantAbs := filepath.Join(root, filepath.FromSlash(file.RelPath))
		if !filepath.IsAbs(file.AbsPath) || filepath.Clean(file.AbsPath) != wantAbs {
			t.Errorf("AbsPath = %q, want %q", file.AbsPath, wantAbs)
		}
	}
	if want := []string{"a.md", "ignored-also/yes.md", "memos/nested/entry.md", "z/custom/inside.md"}; !slices.Equal(paths, want) {
		t.Errorf("discovered paths = %q, want %q", paths, want)
	}
}

func TestUpdateFrontmatterFields(t *testing.T) {
	// 空行、尾随空格、换行风格和文件末尾都属于正文，更新字段时须逐字节保留。
	const body = "\r\n# 正文  \r\n\r\n---\r\n尾行"
	for _, tc := range []struct{ name, prefix string }{
		{"修改已有字段", "---\nstatus: old\nkeep: [one, two]\n---\n"},
		{"新建元数据", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.prefix + body
			updated, err := UpdateFrontmatterFields(raw, map[string]any{"status": "done", "owner": "Li"})
			if err != nil {
				t.Fatal(err)
			}
			// 从头部的结束定界符处分割，避免漏检正文前多出的换行。
			lines := strings.SplitAfter(updated, "\n")
			if len(lines) < 2 || strings.TrimRight(lines[0], "\r\n") != "---" {
				t.Fatalf("missing frontmatter opener in %q", updated)
			}
			closing := slices.IndexFunc(lines[1:], func(line string) bool { return strings.TrimRight(line, "\r\n") == "---" })
			if closing < 0 {
				t.Fatalf("missing frontmatter closer in %q", updated)
			}
			if rest := strings.Join(lines[closing+2:], ""); rest != body {
				t.Errorf("body = %q, want %q", rest, body)
			}
			note, err := ParseMarkdown("updated.md", updated, testKeys)
			if err != nil {
				t.Fatal(err)
			}
			if note.Frontmatter["status"] != "done" || note.Frontmatter["owner"] != "Li" {
				t.Errorf("updated fields missing in %v", note.Frontmatter)
			}
			if tc.prefix != "" {
				original, err := ParseMarkdown("updated.md", raw, testKeys)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(note.Frontmatter["keep"], original.Frontmatter["keep"]) {
					t.Errorf("unchanged field differs: %v -> %v", original.Frontmatter["keep"], note.Frontmatter["keep"])
				}
			}
		})
	}
}
