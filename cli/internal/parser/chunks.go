package parser

import (
	"strings"

	"github.com/yuin/goldmark/text"

	"theforest/cli/internal/model"
)

type HeadingChunk struct {
	ChunkIndex int
	Heading    string
	Text       string
	ChunkHash  string
}

// SplitHeadingChunks partitions the body at H2/H3 starts. The end of a parent
// section may include its children, so using ByteEnd alone would duplicate text.
func SplitHeadingChunks(n model.ParsedNote) []HeadingChunk {
	raw := n.Content
	_, base := splitFrontmatter(raw)
	headings := n.Headings
	if headings == nil || len(headings) > 0 && headings[0].BodyStart == 0 {
		source := []byte(raw[base:])
		doc := markdown.Parser().Parse(text.NewReader(source))
		headings = collectHeadings(doc, source, base, 1)
	}
	var chunks []HeadingChunk
	appendChunk := func(heading, body string) {
		body = strings.TrimSpace(body)
		if body == "" && heading == "" {
			return
		}
		content := strings.TrimSpace(strings.Join([]string{n.Title, heading, body}, "\n"))
		chunks = append(chunks, HeadingChunk{ChunkIndex: len(chunks), Heading: heading, Text: content, ChunkHash: SHA256Hex([]byte(content))})
	}
	start := base
	var heading, parent string
	var parentEnd int
	for _, h := range headings {
		if h.Level != 2 && h.Level != 3 {
			continue
		}
		part := raw[start:h.ByteStart]
		if start == base && headings[0].Level == 1 && strings.TrimSpace(raw[base:headings[0].ByteStart]) == "" {
			// A document title alone does not form an introductory paragraph.
			part = raw[headings[0].BodyStart:h.ByteStart]
		}
		appendChunk(heading, part)
		heading = h.Text
		if h.Level == 2 {
			parent, parentEnd = h.Text, h.ByteEnd
		} else if parent != "" && h.ByteStart < parentEnd {
			heading = parent + " / " + h.Text
		}
		start = h.BodyStart
	}
	appendChunk(heading, raw[start:])
	return chunks
}
