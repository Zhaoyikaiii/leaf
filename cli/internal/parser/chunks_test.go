package parser

import (
	"reflect"
	"strings"
	"testing"

	"theforest/cli/internal/model"
)

func TestHeadingChunks(t *testing.T) {
	raw := "\ufeff---\r\ntitle: 文档\r\nsecret: exclude\r\n---\r\n# 文档\r\n导语\r\n## 安装\r\n父段\r\n### 环境\r\n子段\r\n```\r\n## fenced\r\n```\r\n## 使用\r\n尾段"
	n, err := ParseMarkdown("file.md", raw, testKeys)
	if err != nil {
		t.Fatal(err)
	}
	chunks := SplitHeadingChunks(n)
	if len(chunks) != 4 {
		t.Fatalf("chunks = %#v", chunks)
	}
	for i, want := range []struct{ heading, body string }{{"", "导语"}, {"安装", "父段"}, {"安装 / 环境", "子段"}, {"使用", "尾段"}} {
		c := chunks[i]
		if c.ChunkIndex != i || c.Heading != want.heading || !strings.Contains(c.Text, want.body) || !strings.Contains(c.Text, "文档") || strings.Contains(c.Text, "secret") || SHA256Hex([]byte(c.Text)) != c.ChunkHash {
			t.Errorf("chunk %d = %+v", i, c)
		}
	}
	if strings.Contains(chunks[1].Text, "子段") || !strings.Contains(chunks[2].Text, "## fenced") {
		t.Fatal(chunks)
	}
	// Re-indexing an unchanged note starts with stored raw bytes, without the AST.
	if got := SplitHeadingChunks(model.ParsedNote{Content: raw, Title: n.Title}); !reflect.DeepEqual(got, chunks) {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		raw      string
		headings []string
	}{
		{"---\nx: y\n---\n  ", nil}, {"only prose", []string{""}}, {"# Only H1", []string{""}},
		{"# Title\n\n## First\nbody", []string{"First"}},
		{"Top\n===\n\nFirst\n-----\nbody\n### Child\ntext", []string{"First", "First / Child"}},
		{"### Alone\ntext\n## Parent\n### Child\n# New\n### Next", []string{"Alone", "Parent", "Parent / Child", "Next"}},
		{"> ## Parent\n> content\n> ### Child\n> detail\n\n---", []string{"Parent", "Parent / Child"}},
		{"# Title\n\nMulti\nline\n-----\nbody\n### Next", []string{"Multi line", "Multi line / Next"}},
	} {
		var got []string
		for _, c := range SplitHeadingChunks(model.ParsedNote{Content: tc.raw, Title: "title"}) {
			got = append(got, c.Heading)
		}
		if !reflect.DeepEqual(got, tc.headings) {
			t.Errorf("%q: %v, want %v", tc.raw, got, tc.headings)
		}
	}
}
