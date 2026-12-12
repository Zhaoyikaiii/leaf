package index

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type Workspace struct {
	Views      []ViewRule          `json:"views"`
	ViewsError string              `json:"views_error,omitempty"`
	Schema     string              `json:"schema"`
	Folders    []string            `json:"folders"`
	Tags       []string            `json:"tags"`
	Relations  []string            `json:"relations"`
	Aliases    map[string][]string `json:"aliases"`
}

func (s *Store) Workspace(ctx context.Context, root string) (Workspace, error) {
	var w Workspace
	dir, err := os.OpenRoot(root)
	if err != nil {
		return w, err
	}
	defer dir.Close()
	w.Folders = []string{}
	w.Tags = []string{}
	w.Relations = []string{}
	w.Aliases = map[string][]string{}
	rules, _, err := loadSchema(dir)
	if err != nil {
		return w, err
	}
	merged, err := rules.MergedYAML()
	if err != nil {
		return w, err
	}
	w.Schema = merged
	w.Views, w.ViewsError = rules.workspaceViews(dir)
	err = fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != "." {
			if rules.IsIgnored(p) {
				return fs.SkipDir
			}
			if p != ".leaf" {
				w.Folders = append(w.Folders, p+"/")
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return w, err
	}
	rows, err := s.readDB.QueryContext(ctx, "SELECT path,aliases,tags FROM notes WHERE aliases != '[]' OR tags != '[]'")
	if err != nil {
		return w, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var p, a, t string
		if err := rows.Scan(&p, &a, &t); err != nil {
			return w, err
		}
		var aliases, tags []string
		if err := json.Unmarshal([]byte(a), &aliases); err != nil {
			return w, err
		}
		if err := json.Unmarshal([]byte(t), &tags); err != nil {
			return w, err
		}
		if len(aliases) > 0 {
			w.Aliases[p] = aliases
		}
		for _, tag := range tags {
			if !seen[tag] {
				w.Tags = append(w.Tags, tag)
				seen[tag] = true
			}
		}
	}
	slices.Sort(w.Tags)
	if err := rows.Err(); err != nil {
		return w, err
	}
	relRows, err := s.readDB.QueryContext(ctx, "SELECT DISTINCT relation FROM links WHERE relation != ? ORDER BY relation", relationLinksTo)
	if err != nil {
		return w, err
	}
	defer relRows.Close()
	for relRows.Next() {
		var rel string
		if err := relRows.Scan(&rel); err != nil {
			return w, err
		}
		if rel != "" {
			w.Relations = append(w.Relations, rel)
		}
	}
	return w, relRows.Err()
}

// Preview operates on the live vault. Apply must match the exact set of paths,
// contents and replacement from the prior preview.
type ReplaceMatch struct {
	Path    string `json:"path"`
	Count   int    `json:"count"`
	Snippet string `json:"snippet"`
}
type ReplaceResult struct {
	Matches []ReplaceMatch `json:"matches"`
	Token   string         `json:"token"`
}

func (s *Store) Replace(ctx context.Context, root, find, replacement, token string) (ReplaceResult, error) {
	result := ReplaceResult{Matches: []ReplaceMatch{}}
	if find == "" || find == replacement {
		return result, ErrInvalidEdit
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return result, err
	}
	defer dir.Close()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	notes, err := readVaultNotes(ctx, dir, rules)
	if err != nil {
		return result, err
	}
	changes := map[string]string{}
	hashes := map[string]string{}
	for p, n := range notes {
		if count := strings.Count(n.note.Content, find); count > 0 {
			hashes[p] = digest([]byte(n.note.Content))
			changes[p] = strings.ReplaceAll(n.note.Content, find, replacement)
			at := strings.Index(n.note.Content, find)
			result.Matches = append(result.Matches, ReplaceMatch{p, count, shortSnippet(n.note.Content[max(0, at-55):])})
		}
	}
	slices.SortFunc(result.Matches, func(a, b ReplaceMatch) int { return strings.Compare(a.Path, b.Path) })
	raw, _ := json.Marshal([]any{root, find, replacement, hashes})
	result.Token = digest(raw)
	if token == "" {
		return result, nil
	}
	if token != result.Token {
		return result, errors.New("匹配内容已变更，请重新预览")
	}
	if rules.Lint.Enforce {
		next := make(map[string]parsed, len(notes))
		for p, n := range notes {
			if change, ok := changes[p]; ok {
				n = rules.parseNote(p, []byte(change), false)
			}
			next[p] = n
		}
		if err := rules.validateChanges(ctx, next); err != nil {
			return result, err
		}
	}
	return result, publishChanges(ctx, dir, notes, changes, func() error { return ctx.Err() })
}

const assetLimit = 32 << 20

var assetTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".pdf": "application/pdf"}

func SaveAsset(root, folder, name, data string) (string, error) {
	ext := strings.ToLower(path.Ext(name))
	if !validEntry(folder) || strings.ContainsAny(folder, "|[]#") || assetTypes[ext] == "" || len(data) > base64.StdEncoding.EncodedLen(assetLimit) {
		return "", ErrInvalidEdit
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) > assetLimit || http.DetectContentType(raw) != assetTypes[ext] {
		return "", errors.New("附件格式不匹配或超过 32 MiB")
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	target := folder + "/" + rand.Text() + ext
	if rules.IsIgnored(target) {
		return "", ErrInvalidEdit
	}
	if err := prepareNoteParent(dir, target); err != nil {
		return "", err
	}
	temp, err := stageNote(dir, filepath.FromSlash(target), string(raw), 0600)
	if err != nil {
		return "", err
	}
	defer dir.Remove(temp)
	return target, linkNote(dir, temp, filepath.FromSlash(target))
}

// Only return known, signature-checked media from regular files. Never expose
// arbitrary file URLs, HTML, SVG or a web server to the renderer.
func ReadAsset(ctx context.Context, root, origin, raw string, wiki bool) (string, error) {
	if !validEntry(origin) || !markdownPath(origin) || !internal(raw) {
		return "", ErrInvalidEdit
	}
	target, _, _ := strings.Cut(raw, "#")
	if !wiki {
		target, _, _ = strings.Cut(target, "?")
		decoded, err := url.PathUnescape(target)
		if err != nil {
			return "", err
		}
		target = decoded
	}
	if !strings.HasPrefix(target, "/") && (!wiki || strings.HasPrefix(target, ".")) {
		target = path.Join(path.Dir(origin), target)
	}
	target = strings.TrimPrefix(target, "/")
	mime := assetTypes[strings.ToLower(path.Ext(target))]
	if mime == "" || !validEntry(target) {
		return "", ErrInvalidEdit
	}
	dir, rules, err := openVault(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if rules.IsIgnored(target) || rules.IsIgnored(origin) {
		return "", ErrInvalidEdit
	}
	ok, err := regularNote(dir, target)
	if err != nil {
		return "", err
	}
	if !ok && wiki {
		var match string
		err = fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if rules.IsIgnored(p) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() && strings.HasSuffix("/"+p, "/"+target) {
				if match != "" {
					return fmt.Errorf("附件名称不唯一 %s", target)
				}
				match = p
			}
			return ctx.Err()
		})
		if err != nil {
			return "", err
		}
		if match != "" {
			ok, err = regularNote(dir, match)
			target = match
		}
	}
	if err != nil || !ok {
		return "", fs.ErrNotExist
	}
	f, err := dir.Open(filepath.FromSlash(target))
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, assetLimit+1))
	if err != nil {
		return "", err
	}
	if len(buf) > assetLimit || http.DetectContentType(buf) != mime {
		return "", ErrInvalidEdit
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(buf), nil
}
