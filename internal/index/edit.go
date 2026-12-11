package index

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"leaf.local/app/internal/dbsql"
)

var ErrInvalidEdit = errors.New("invalid note edit")

type EditRequest struct {
	Path         string  `json:"path" jsonschema:"Vault-relative path returned by read_note"`
	ExpectedHash string  `json:"expected_hash" jsonschema:"Current SHA-256 content_hash returned by read_note"`
	Content      *string `json:"content" jsonschema:"Full replacement Markdown text"`
}

type EditResult struct {
	Path        string `json:"path"`
	ContentHash string `json:"content_hash"`
	Updated     bool   `json:"updated"`
}

type EditConflict struct {
	Path           string         `json:"path"`
	ContentHash    string         `json:"content_hash"`
	CurrentContent string         `json:"current_content"`
	Difference     LineDifference `json:"difference"`
}

func (*EditConflict) Error() string {
	return "笔记已在磁盘上变更，请用最新内容重新生成修改"
}

type LineDifference struct {
	StartLine int    `json:"start_line"`
	Proposed  string `json:"proposed"`
	Current   string `json:"current"`
}

// EditNote replaces an indexed Markdown file after checking the live bytes.
// The immediate SQLite transaction serializes editors sharing this vault cache.
func (s *Store) EditNote(ctx context.Context, root string, req EditRequest) (EditResult, error) {
	local := filepath.FromSlash(req.Path)
	if !fs.ValidPath(req.Path) || strings.Contains(req.Path, "\\") || !filepath.IsLocal(local) || !markdownPath(req.Path) {
		return EditResult{}, fmt.Errorf("%w: path must be a vault-relative Markdown file", ErrInvalidEdit)
	}
	if len(req.ExpectedHash) != 64 {
		return EditResult{}, fmt.Errorf("%w: expected_hash must be a SHA-256 hex digest", ErrInvalidEdit)
	}
	var hashBytes [32]byte
	if _, err := hex.Decode(hashBytes[:], []byte(req.ExpectedHash)); err != nil {
		return EditResult{}, fmt.Errorf("%w: expected_hash must be a SHA-256 hex digest", ErrInvalidEdit)
	}
	if req.Content == nil || !utf8.ValidString(*req.Content) {
		return EditResult{}, fmt.Errorf("%w: content must be UTF-8 Markdown", ErrInvalidEdit)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Close()
	if _, err := dbsql.New(s.readDB).RequirePath(ctx, req.Path); err != nil {
		return EditResult{}, err
	}
	rules, _, err := loadSchema(dir)
	if err != nil {
		return EditResult{}, err
	}
	if rules.IsIgnored(req.Path) {
		return EditResult{}, sql.ErrNoRows
	}

	proposed := *req.Content
	expected := strings.ToLower(req.ExpectedHash)
	check := func() (fs.FileMode, error) {
		current, mode, err := readEditableNote(dir, req.Path)
		if err != nil {
			return 0, err
		}
		if hash := digest(current); hash != expected {
			text := string(current)
			return 0, &EditConflict{
				Path: req.Path, ContentHash: hash, CurrentContent: text, Difference: lineDifference(proposed, text),
			}
		}
		return mode, nil
	}
	mode, err := check()
	if err != nil {
		return EditResult{}, err
	}
	result := EditResult{Path: req.Path, ContentHash: digest([]byte(proposed))}
	if result.ContentHash == expected {
		return result, nil
	}
	temp := filepath.Join(filepath.Dir(local), ".leaf-edit-"+rand.Text()+".tmp")
	f, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Remove(temp)
	_, err = f.WriteString(proposed)
	if err == nil {
		err = f.Chmod(mode.Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return EditResult{}, err
	}
	// Stage the replacement before taking the shared writer lock. Recheck
	// both the index and the live bytes before publishing it.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return EditResult{}, err
	}
	defer tx.Rollback()
	if _, err := dbsql.New(tx).RequirePath(ctx, req.Path); err != nil {
		return EditResult{}, err
	}
	if _, err := check(); err != nil {
		return EditResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return EditResult{}, err
	}
	if err := dir.Rename(temp, local); err != nil {
		return EditResult{}, err
	}
	result.Updated = true
	return result, nil
}

func readEditableNote(dir *os.Root, path string) ([]byte, fs.FileMode, error) {
	regular, err := regularNote(dir, path)
	if err != nil {
		return nil, 0, err
	}
	if !regular {
		return nil, 0, sql.ErrNoRows
	}
	f, err := dir.Open(filepath.FromSlash(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, sql.ErrNoRows
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, sql.ErrNoRows
	}
	raw, err := io.ReadAll(f)
	return raw, info.Mode(), err
}

// Report the range between the common leading and trailing lines.
func lineDifference(proposed, current string) LineDifference {
	a, b := strings.SplitAfter(proposed, "\n"), strings.SplitAfter(current, "\n")
	start := 1
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
		start++
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return LineDifference{StartLine: start, Proposed: strings.Join(a, ""), Current: strings.Join(b, "")}
}
