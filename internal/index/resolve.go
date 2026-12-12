package index

import (
	"context"
	"encoding/json"
	"net/url"
	"path"
	"strings"
	"unicode"

	"leaf.local/app/internal/dbsql"
)

// A key with two different destinations is ambiguous even if a later note
// happens to have the same name. Never pick the first directory visited.
type names map[string]string

func (m names) add(key, p string) {
	if key == "" {
		return
	}
	if previous, exists := m[key]; exists && previous != p {
		m[key] = ""
		return
	}
	m[key] = p
}

type lookup struct {
	paths, folded, stems, titles, aliases, suffixes names
	headings                                        map[string][]Heading
	titlesForPath                                   map[string]string
}

func newLookup() lookup {
	return lookup{
		paths: names{}, folded: names{}, stems: names{}, titles: names{}, aliases: names{}, suffixes: names{},
		headings: map[string][]Heading{}, titlesForPath: map[string]string{},
	}
}

func (idx lookup) addNote(p, title string, headings []Heading, aliases []string) {
	idx.headings[p] = headings
	idx.titlesForPath[p] = title
	idx.paths.add(p, p)
	idx.paths.add(stem(p), p)
	idx.folded.add(strings.ToLower(p), p)
	idx.folded.add(strings.ToLower(stem(p)), p)
	idx.stems.add(strings.ToLower(stem(path.Base(p))), p)
	idx.titles.add(strings.ToLower(title), p)
	for _, a := range aliases {
		idx.aliases.add(strings.ToLower(a), p)
	}
	for suffix := strings.ToLower(p); strings.Contains(suffix, "/"); {
		idx.suffixes.add(suffix, p)
		idx.suffixes.add(stem(suffix), p)
		_, suffix, _ = strings.Cut(suffix, "/")
	}
}

func (idx lookup) byPath(p string) (string, string) {
	if result, ok := idx.paths[p]; ok {
		return choice(result)
	}
	if result, ok := idx.folded[strings.ToLower(p)]; ok {
		return choice(result)
	}
	return "", "missing"
}
func choice(p string) (string, string) {
	if p == "" {
		return "", "ambiguous"
	}
	return p, "resolved"
}
func (idx lookup) resolve(source, kind, raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	name, _, _ := strings.Cut(raw, "#")
	if kind == "markdown" {
		name, _, _ = strings.Cut(name, "?")
		decoded, err := url.PathUnescape(name)
		if err != nil {
			return "", "invalid"
		}
		name = decoded
	}
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if name == "" {
		return source, "resolved"
	}
	if externalURL.MatchString(name) || strings.HasPrefix(name, "//") {
		return "", "external"
	}
	if kind == "markdown" || strings.Contains(name, "/") {
		var p string
		switch {
		case strings.HasPrefix(name, "/"):
			p = path.Clean(strings.TrimPrefix(name, "/"))
		case kind == "markdown" || strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../"):
			p = path.Join(path.Dir(source), name)
		default:
			p = path.Clean(name)
		}
		if p == ".." || strings.HasPrefix(p, "../") {
			return "", "outside"
		}
		found, status := idx.byPath(p)
		if status == "missing" && kind != "markdown" && !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../") {
			if match, ok := idx.suffixes[strings.ToLower(p)]; ok {
				return choice(match)
			}
		}
		return found, status
	}
	if found, ok := idx.stems[strings.ToLower(stem(name))]; ok {
		return choice(found)
	}
	if found, ok := idx.titles[strings.ToLower(name)]; ok {
		return choice(found)
	}
	if found, ok := idx.aliases[strings.ToLower(name)]; ok {
		return choice(found)
	}
	return "", "missing"
}
func slug(s string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsSpace(r):
			out.WriteByte('-')
		case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '-' || r == '_':
			out.WriteRune(r)
		}
	}
	return out.String()
}
func fragmentLocation(headings []Heading, frag string) (string, int) {
	if frag == "" {
		return "", 0
	}
	// Block references and nested Obsidian selectors are preserved verbatim.
	if strings.HasPrefix(frag, "^") || strings.Contains(frag, "#") {
		return "unverified", 0
	}
	line := 0
	for _, h := range headings {
		if strings.EqualFold(h.Text, frag) || slug(h.Text) == strings.ToLower(frag) {
			if line != 0 {
				return "ambiguous", 0
			}
			line = h.Line
		}
	}
	if line == 0 {
		return "missing", 0
	}
	return "resolved", line
}
func loadDestinations(ctx context.Context, q *dbsql.Queries) (lookup, error) {
	idx := newLookup()
	ns, err := q.LinkDestinations(ctx)
	if err != nil {
		return idx, err
	}
	for _, n := range ns {
		var headings []Heading
		if err := json.Unmarshal([]byte(n.Headings), &headings); err != nil {
			return idx, err
		}
		var aliases []string
		if err := json.Unmarshal([]byte(n.Aliases), &aliases); err != nil {
			return idx, err
		}
		idx.addNote(n.Path, n.Title, headings, aliases)
	}
	return idx, nil
}

func relink(ctx context.Context, q *dbsql.Queries, changed map[string]bool, destinationsChanged bool) error {
	// A body-only edit recreates that source's links with an empty status.
	// A path, title, or heading change can affect links from any source.
	next := q.NewLinksToResolve
	if destinationsChanged {
		next = q.LinksToResolve
	}
	var idx lookup
	var cursor int64
	for {
		links, err := next(ctx, cursor)
		if err != nil {
			return err
		}
		if len(links) == 0 {
			return nil
		}
		if idx.paths == nil {
			idx, err = loadDestinations(ctx, q)
			if err != nil {
				return err
			}
		}
		for _, l := range links {
			source := l.Origin
			target, status := idx.resolve(l.Origin, l.Kind, l.Raw)
			if l.Kind == "outline" {
				source, _ = idx.resolve(l.Origin, "wikilink", l.RawSource)
				if source == "" || target == "" {
					status = "missing"
				}
			}
			frag, line := "", 0
			if target != "" {
				frag, line = fragmentLocation(idx.headings[target], l.Fragment)
			}
			if l.Source == source && l.Target == target && l.Status == status && l.FragmentStatus == frag && l.TargetLine == int64(line) {
				continue
			}
			if err = q.ResolveLink(ctx, dbsql.ResolveLinkParams{
				ID: l.ID, Source: source, Target: target, Status: status, FragmentStatus: frag, TargetLine: int64(line),
			}); err != nil {
				return err
			}
			if l.Target != target || l.Source != source {
				if source != "" {
					changed[source] = true
				}
				if l.Source != "" {
					changed[l.Source] = true
				}
			}
		}
		cursor = links[len(links)-1].ID
	}
}
