package index

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"go.abhg.dev/goldmark/wikilink"
	"gopkg.in/yaml.v3"
)

func validEntry(name string) bool {
	return name != "." && fs.ValidPath(name) && filepath.IsLocal(filepath.FromSlash(name)) && !strings.ContainsAny(name, "\\\x00\r\n")
}

func CreateFolder(root, name string) error {
	dir, rules, err := openVault(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	if !validEntry(name) || rules.IsIgnored(name) {
		return ErrInvalidEdit
	}
	if err := prepareNoteParent(dir, name); err != nil {
		return err
	}
	return dir.Mkdir(filepath.FromSlash(name), 0755)
}

func (s *Store) RenameNote(ctx context.Context, root string, req ArchiveRequest) (ArchiveResult, error) {
	return s.MoveNote(ctx, root, req)
}
func (s *Store) MoveNote(ctx context.Context, root string, req ArchiveRequest) (ArchiveResult, error) {
	return s.relocate(ctx, root, req, false, false)
}
func (s *Store) RenameFolder(ctx context.Context, root, from, to string) (ArchiveResult, error) {
	return s.relocate(ctx, root, ArchiveRequest{Path: from, Destination: to}, true, false)
}
func (s *Store) TrashNote(ctx context.Context, root, name, hash string) (ArchiveResult, error) {
	return s.relocate(ctx, root, ArchiveRequest{Path: name, ExpectedHash: hash, Destination: ".trash/" + rand.Text() + "/" + name}, false, true)
}

func (s *Store) relocate(ctx context.Context, root string, req ArchiveRequest, folder, trash bool) (ArchiveResult, error) {
	from, to := req.Path, req.Destination
	var result ArchiveResult
	if !validEntry(from) || !validEntry(to) || strings.HasPrefix(to, from+"/") || strings.ContainsAny(to, "#[]|") {
		return result, ErrInvalidEdit
	}
	if !folder && (!markdownPath(from) || !markdownPath(to)) {
		return result, ErrInvalidEdit
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return result, err
	}
	defer dir.Close()
	if from == ".leaf" || to == ".leaf" || rules.IsIgnored(from) || !trash && rules.IsIgnored(to) {
		return result, ErrInvalidEdit
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	src, dst := filepath.FromSlash(from), filepath.FromSlash(to)
	if err := requireUnused(dir, dst); err != nil {
		return result, err
	}
	if folder {
		for p := from; p != "."; p = path.Dir(p) {
			info, err := dir.Lstat(filepath.FromSlash(p))
			if err != nil {
				return result, err
			}
			if !info.IsDir() {
				return result, ErrInvalidEdit
			}
		}
	} else {
		if _, err := validateNoteHash(req.ExpectedHash); err != nil {
			return result, err
		}
		if _, _, err := readEditableNote(dir, from, req.ExpectedHash, nil); err != nil {
			return result, err
		}
	}
	notes, err := readVaultNotes(ctx, dir, rules)
	if err != nil {
		return result, err
	}
	if !folder {
		n, ok := notes[from]
		if !ok {
			return result, ErrInvalidEdit
		}
		if hash := digest([]byte(n.note.Content)); hash != req.ExpectedHash {
			return result, &HashConflict{Path: from, ContentHash: hash}
		}
	}
	move := func(name string) string {
		if name == from || folder && strings.HasPrefix(name, from+"/") {
			return to + name[len(from):]
		}
		return name
	}
	next := make(map[string]parsed, len(notes))
	for p, n := range notes {
		dest := move(p)
		if trash && p == from {
			continue
		}
		if dest != p {
			if rules.IsIgnored(dest) {
				return result, ErrInvalidEdit
			}
			n = rules.parseNote(dest, []byte(n.note.Content), false)
		}
		next[dest] = n
	}
	changes := map[string]string{}
	if !trash {
		before, after := noteDestinations(notes), noteDestinations(next)
		for p, n := range notes {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			dest := move(p)
			content, err := rewriteTargets(dir, rules, n, before, after, move)
			if err != nil {
				return result, fmt.Errorf("%s: %w", p, err)
			}
			if content != n.note.Content {
				changes[p] = content
				next[dest] = rules.parseNote(dest, []byte(content), false)
			}
		}
		// A heading can itself contain a link. Verify the final destinations
		// after reparsing all edits, including changes to titles.
		final := noteDestinations(next)
		for p, n := range notes {
			updated := next[move(p)].note.Links
			j := 0
			for _, l := range n.note.Links {
				if l.Kind == "outline" {
					continue
				}
				for j < len(updated) && updated[j].Kind == "outline" {
					j++
				}
				if j >= len(updated) {
					return result, fmt.Errorf("%s: 无法保留链接 %s", p, l.Raw)
				}
				want, _ := before.resolve(p, l.Kind, l.Raw)
				got, _ := final.resolve(move(p), updated[j].Kind, updated[j].Raw)
				if want != "" && got != move(want) {
					return result, fmt.Errorf("%s: 无法保留链接 %s", p, l.Raw)
				}
				j++
			}
		}
	}
	if err := rules.validateChanges(ctx, next); err != nil {
		return result, err
	}
	if err := prepareNoteParent(dir, to); err != nil {
		return result, err
	}
	err = publishChanges(ctx, dir, notes, changes, func() error {
		if err := requireUnused(dir, dst); err != nil {
			return err
		}
		if folder {
			return dir.Rename(src, dst)
		}
		expected := req.ExpectedHash
		if content, ok := changes[from]; ok {
			expected = digest([]byte(content))
		}
		if _, _, err := readEditableNote(dir, from, expected, nil); err != nil {
			return err
		}
		if err := linkNote(dir, src, dst); err != nil {
			return err
		}
		original, sourceErr := dir.Lstat(src)
		published, targetErr := dir.Lstat(dst)
		if err := errors.Join(sourceErr, targetErr); err != nil {
			return err
		}
		if !original.Mode().IsRegular() || !os.SameFile(original, published) {
			return fmt.Errorf("移动时源文件已变化，保留两个路径 %s 和 %s", from, to)
		}
		if err := dir.Remove(src); err != nil {
			return errors.Join(err, dir.Remove(dst))
		}
		result.ContentHash = expected
		return nil
	})
	if err == nil {
		result.Path = to
		result.SourcePath = from
	}
	return result, err
}

func (s *Schema) validateChanges(ctx context.Context, notes map[string]parsed) error {
	if !s.Lint.Enforce {
		return ctx.Err()
	}
	issues, err := s.lintNotes(ctx, notes)
	if err != nil {
		return err
	}
	return lintErrors(issues)
}

// Stage every replacement before touching originals. Keep recovery links
// until the last filesystem operation succeeds. Never roll back over a
// subsequent external edit.
func publishChanges(ctx context.Context, dir *os.Root, notes map[string]parsed, changes map[string]string, finish func() error) (err error) {
	type staged struct {
		path, temp, backup, hash string
		published                bool
	}
	var files []*staged
	defer func() {
		for _, f := range files {
			dir.Remove(f.temp)
			if f.backup == "" {
				continue
			}
			if err != nil && f.published {
				_, _, check := readEditableNote(dir, f.path, digest([]byte(changes[f.path])), nil)
				if check == nil {
					check = dir.Rename(f.backup, filepath.FromSlash(f.path))
				}
				if check != nil {
					err = errors.Join(err, fmt.Errorf("原文件保留在 %s: %w", f.backup, check))
				}
			} else {
				dir.Remove(f.backup)
			}
		}
	}()
	for _, p := range slices.Sorted(maps.Keys(changes)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		hash := digest([]byte(notes[p].note.Content))
		_, mode, err := readEditableNote(dir, p, hash, nil)
		if err != nil {
			return err
		}
		temp, err := stageNote(dir, filepath.FromSlash(p), changes[p], mode)
		if err != nil {
			return err
		}
		f := &staged{path: p, temp: temp, hash: hash}
		files = append(files, f)
		backup := ".leaf-backup-" + rand.Text() + ".tmp"
		if err := dir.Link(filepath.FromSlash(p), backup); err != nil {
			return err
		}
		f.backup = backup
	}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, _, err := readEditableNote(dir, f.path, f.hash, nil); err != nil {
			return err
		}
		if err := dir.Rename(f.temp, filepath.FromSlash(f.path)); err != nil {
			return err
		}
		f.published = true
	}
	return finish()
}

// Goldmark's destinations are slices of the Markdown input, including
// destinations in reference definitions. Check identity, not just spelling.
func sourceOffset(src, target []byte) int {
	if len(target) == 0 {
		return -1
	}
	if i := cap(src) - cap(target); i >= 0 && i < len(src) && &src[i] == &target[0] {
		return i
	}
	for i := 0; i < len(src); {
		n := bytes.Index(src[i:], target)
		if n < 0 {
			break
		}
		i += n
		if &src[i] == &target[0] {
			return i
		}
		i++
	}
	return -1
}

func rewriteTargets(dir *os.Root, rules *Schema, n parsed, before, after lookup, move func(string) string) (string, error) {
	content, origin := n.note.Content, n.note.Path
	_, base := frontmatter(content)
	src := []byte(content[base:])
	dest := move(origin)
	type patch struct {
		end   int
		value string
	}
	edits := map[int]patch{}
	replace := func(pos int, raw string, md bool) {
		kind := "wikilink"
		if md {
			kind = "markdown"
		}
		name, _, _ := strings.Cut(raw, "#")
		if md {
			name, _, _ = strings.Cut(name, "?")
		}
		if name == "" || !internal(raw) {
			return
		}
		target, status := before.resolve(origin, kind, raw)
		asset := false
		if status != "resolved" {
			if status != "missing" {
				return
			}
			candidate := name
			if md {
				decoded, err := url.PathUnescape(name)
				if err != nil {
					return
				}
				candidate = decoded
			}
			if !strings.HasPrefix(candidate, "/") && (md || strings.HasPrefix(candidate, ".")) {
				candidate = path.Join(path.Dir(origin), candidate)
			}
			candidate = strings.TrimPrefix(candidate, "/")
			if !validEntry(candidate) {
				return
			}
			if regular, _ := regularNote(dir, candidate); !regular {
				return
			}
			target = candidate
			asset = true
		}
		want := move(target)
		if !asset {
			got, _ := after.resolve(dest, kind, raw)
			if got == want && (target == want || !md && !strings.Contains(name, "/") && !strings.EqualFold(stem(path.Base(target)), stem(name))) {
				return
			}
		} else if target == want && (!md || path.Dir(origin) == path.Dir(dest)) {
			return
		}
		replacement := want
		if md {
			if strings.HasPrefix(name, "/") {
				replacement = "/" + want
			} else {
				rel, err := filepath.Rel(filepath.FromSlash(path.Dir(dest)), filepath.FromSlash(want))
				if err != nil {
					return
				}
				replacement = filepath.ToSlash(rel)
			}
			parts := strings.Split(replacement, "/")
			for i, p := range parts {
				parts[i] = url.PathEscape(p)
			}
			replacement = strings.Join(parts, "/")
		} else {
			if !markdownPath(name) {
				replacement = stem(want)
			}
			if strings.HasPrefix(name, "/") {
				replacement = "/" + replacement
			}
			if !asset {
				short := path.Base(replacement)
				if got, _ := after.resolve(dest, kind, short); !strings.Contains(name, "/") && got == want {
					replacement = short
				}
				if got, _ := after.resolve(dest, kind, replacement); got != want {
					replacement = "/" + want
				}
			}
		}
		if pos >= 0 && replacement != name && strings.HasPrefix(content[pos:], name) {
			edits[pos] = patch{pos + len(name), replacement}
		}
	}
	// YAML line and column are one-based and count Unicode code points.
	rows := lineStarts([]byte(content))
	for _, f := range n.fields {
		key := normalizeKey(f.key)
		typed := rules.hasTypedProperty(key)
		if f.value == nil || typed || key == "aliases" || key == "alias" || key == "tags" || key == "tree_scope" {
			continue
		}
		items := []*yaml.Node{f.value}
		if f.value.Kind == yaml.SequenceNode {
			items = f.value.Content
		}
		for _, item := range items {
			if item.Kind != yaml.ScalarNode || item.Line >= len(rows) {
				continue
			}
			value := strings.TrimSpace(item.Value)
			if !strings.HasPrefix(value, "[[") || !strings.HasSuffix(value, "]]") {
				continue
			}
			raw, _, _ := strings.Cut(value[2:len(value)-2], "|")
			raw = strings.TrimSpace(raw)
			start := rows[item.Line]
			for i := 1; i < item.Column && start < base; i++ {
				_, size := utf8.DecodeRuneInString(content[start:])
				start += size
			}
			if start <= base {
				if at := strings.Index(content[start:base], raw); at >= 0 {
					replace(start+at, raw, false)
				}
			}
		}
	}
	doc := markdown.Parser().Parse(text.NewReader(src))
	ast.Walk(doc, func(node ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		var target []byte
		switch x := node.(type) {
		case *wikilink.Node:
			child := x.FirstChild().(*ast.Text)
			start := bytes.LastIndex(src[:child.Segment.Start], []byte("[["))
			if start >= 0 {
				name := string(x.Target)
				trim := strings.TrimSpace(name)
				replace(base+start+2+strings.Index(name, trim), trim, false)
			}
		case *ast.Link:
			target = x.Destination
		case *ast.Image:
			target = x.Destination
		default:
			return ast.WalkContinue, nil
		}
		if at := sourceOffset(src, target); at >= 0 {
			replace(base+at, string(target), true)
		}
		return ast.WalkSkipChildren, nil
	})
	var out strings.Builder
	start := 0
	for _, at := range slices.Sorted(maps.Keys(edits)) {
		if at < start {
			return "", ErrInvalidEdit
		}
		out.WriteString(content[start:at])
		out.WriteString(edits[at].value)
		start = edits[at].end
	}
	out.WriteString(content[start:])
	return out.String(), nil
}
