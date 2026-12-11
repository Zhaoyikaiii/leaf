package index

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

type ContextRequest struct {
	Query    QueryRequest `json:"query" jsonschema:"Vault query to supply the ranked notes and scope"`
	MaxChars int          `json:"max_chars,omitempty" jsonschema:"Maximum Unicode characters in context, 1 to 50000 (default 6000)"`
}

type PackedContext struct {
	Mode       string `json:"mode"`
	Context    string `json:"context"`
	Characters int    `json:"characters"`
	Truncated  bool   `json:"truncated"`
}

func (s *Store) PackContext(ctx context.Context, root string, req ContextRequest, vectors VectorSearcher) (PackedContext, error) {
	if req.MaxChars == 0 {
		req.MaxChars = 6000
	}
	if req.MaxChars < 1 || req.MaxChars > 50000 {
		return PackedContext{}, invalid("max_chars must be between 1 and 50000")
	}
	req.Query.Enrich.Ancestors = true
	if req.Query.Enrich.Related == 0 {
		req.Query.Enrich.Related = 1
	}
	result, err := s.Query(ctx, root, req.Query, vectors)
	if err != nil {
		return PackedContext{}, err
	}
	return packQuery(result, req.MaxChars), nil
}

func packQuery(result QueryResult, budget int) PackedContext {
	var out strings.Builder
	remaining := budget
	done := func(truncated bool) PackedContext {
		return PackedContext{Mode: result.Mode, Context: out.String(), Characters: budget - remaining, Truncated: truncated}
	}
	add := func(line string) bool {
		if remaining == 0 {
			return false
		}
		if out.Len() > 0 {
			line = "\n" + line
		}
		size := utf8.RuneCountInString(line)
		if size <= remaining {
			out.WriteString(line)
			remaining -= size
			return true
		}
		out.WriteString(rangePrefix(line, remaining-1))
		out.WriteRune('…')
		remaining = 0
		return false
	}
	noteLabel := func(path, title string) string {
		if title == "" {
			return path
		}
		return fmt.Sprintf("%s (%s)", strings.Join(strings.Fields(title), " "), path)
	}

	if len(result.Items) > 0 && !add("## Matches") {
		return done(true)
	}
	seen := make(map[string]bool)
	for _, item := range result.Items {
		if !seen[item.Path] {
			label := "- " + noteLabel(item.Path, item.Title)
			if item.Snippet != "" {
				label += " — " + strings.Join(strings.Fields(item.Snippet), " ")
			}
			if !add(label) {
				return done(true)
			}
			seen[item.Path] = true
		}
	}

	hasAncestors := false
	ancestorsSeen := make(map[[2]string]bool)
	for _, item := range result.Items {
		for _, ancestor := range item.Ancestors {
			key := [2]string{item.Path, ancestor.Path}
			if ancestorsSeen[key] {
				continue
			}
			ancestorsSeen[key] = true
			if !hasAncestors {
				if !add("## Ancestors") {
					return done(true)
				}
				hasAncestors = true
			}
			label := ancestor.Path
			if !seen[ancestor.Path] {
				label = noteLabel(ancestor.Path, ancestor.Title)
				seen[ancestor.Path] = true
			}
			if !add(fmt.Sprintf("- %s ← %s (depth %d)", item.Path, label, ancestor.Depth)) {
				return done(true)
			}
		}
	}

	hasEvidence := false
	evidenceSeen := make(map[Evidence]bool)
	for _, item := range result.Items {
		for _, related := range item.Related {
			for _, evidence := range related.Evidence {
				evidence.Direction = "" // The source and target already identify the directed edge.
				if evidenceSeen[evidence] {
					continue
				}
				evidenceSeen[evidence] = true
				if !hasEvidence {
					if !add("## Related evidence") {
						return done(true)
					}
					hasEvidence = true
				}
				if !add(fmt.Sprintf("- %s → %s [%s, %s] — %s", evidence.Source, evidence.Target,
					evidence.Relation, evidence.Origin, strings.Join(strings.Fields(evidence.Snippet), " "))) {
					return done(true)
				}
			}
		}
	}
	return done(false)
}

func rangePrefix(text string, runes int) string {
	for pos := range text {
		if runes == 0 {
			return text[:pos]
		}
		runes--
	}
	return text
}
