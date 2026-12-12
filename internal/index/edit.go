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
	Content      *string `json:"content,omitempty" jsonschema:"Full replacement Markdown text. Omit when using old_text and new_text."`
	OldText      *string `json:"old_text,omitempty" jsonschema:"Exact nonempty text occurring once in the note"`
	NewText      *string `json:"new_text,omitempty" jsonschema:"Replacement for old_text. An empty string deletes the matched text."`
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
	return hashConflictMessage
}

const hashConflictMessage = "笔记已在磁盘上变更，请用最新内容重新生成修改"

type HashConflict struct {
	Path        string `json:"path"`
	ContentHash string `json:"content_hash"`
}

func (*HashConflict) Error() string { return hashConflictMessage }

type LineDifference struct {
	StartLine int    `json:"start_line"`
	Proposed  string `json:"proposed"`
	Current   string `json:"current"`
}

// EditNote replaces an indexed Markdown file after checking the live bytes.
// The immediate SQLite transaction serializes editors sharing this vault cache.
func (s *Store) EditNote(ctx context.Context, root string, req EditRequest) (EditResult, error) {
	if err := validateNotePath(req.Path); err != nil {
		return EditResult{}, err
	}
	expected, err := validateNoteHash(req.ExpectedHash)
	if err != nil {
		return EditResult{}, err
	}
	if req.Content != nil {
		if req.OldText != nil || req.NewText != nil || !utf8.ValidString(*req.Content) {
			return EditResult{}, fmt.Errorf("%w: content must be UTF-8 Markdown and cannot be combined with a patch", ErrInvalidEdit)
		}
	} else if req.OldText == nil || req.NewText == nil || *req.OldText == "" ||
		!utf8.ValidString(*req.OldText) || !utf8.ValidString(*req.NewText) {
		return EditResult{}, fmt.Errorf("%w: a patch requires nonempty old_text and UTF-8 new_text", ErrInvalidEdit)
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

	check := func() ([]byte, fs.FileMode, error) {
		current, mode, err := readEditableNote(dir, req.Path)
		if err != nil {
			return nil, 0, err
		}
		if hash := digest(current); hash != expected {
			if req.Content == nil {
				return nil, 0, &HashConflict{Path: req.Path, ContentHash: hash}
			}
			text := string(current)
			return nil, 0, &EditConflict{
				Path: req.Path, ContentHash: hash, CurrentContent: text, Difference: lineDifference(*req.Content, text),
			}
		}
		return current, mode, nil
	}
	current, mode, err := check()
	if err != nil {
		return EditResult{}, err
	}
	var proposed string
	if req.Content == nil {
		text := string(current)
		at := strings.Index(text, *req.OldText)
		if at < 0 || strings.Contains(text[at+1:], *req.OldText) {
			return EditResult{}, fmt.Errorf("%w: old_text must occur exactly once", ErrInvalidEdit)
		}
		proposed = text[:at] + *req.NewText + text[at+len(*req.OldText):]
		if !utf8.ValidString(proposed) {
			return EditResult{}, fmt.Errorf("%w: note must be UTF-8 Markdown", ErrInvalidEdit)
		}
	} else {
		proposed = *req.Content
	}
	result := EditResult{Path: req.Path, ContentHash: digest([]byte(proposed))}
	if result.ContentHash == expected {
		return result, nil
	}
	// Check the proposed vault and publish the replacement under the same
	// writer lock used by other edits and strict creates.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return EditResult{}, err
	}
	defer tx.Rollback() // This transaction only holds the cross-process writer lock.
	if _, err := dbsql.New(tx).RequirePath(ctx, req.Path); err != nil {
		return EditResult{}, err
	}
	if err := rules.enforceDraft(ctx, dir, req.Path, proposed); err != nil {
		return EditResult{}, err
	}
	local := filepath.FromSlash(req.Path)
	temp, err := stageNote(dir, local, proposed, mode)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Remove(temp)
	if _, _, err := check(); err != nil {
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

func validateNotePath(path string) error {
	if !fs.ValidPath(path) || strings.Contains(path, "\\") || !filepath.IsLocal(filepath.FromSlash(path)) || !markdownPath(path) {
		return fmt.Errorf("%w: path must be a vault-relative Markdown file", ErrInvalidEdit)
	}
	return nil
}

func validateNoteHash(hash string) (string, error) {
	var decoded [32]byte
	if len(hash) != 64 {
		return "", fmt.Errorf("%w: expected_hash must be a SHA-256 hex digest", ErrInvalidEdit)
	}
	if _, err := hex.Decode(decoded[:], []byte(hash)); err != nil {
		return "", fmt.Errorf("%w: expected_hash must be a SHA-256 hex digest", ErrInvalidEdit)
	}
	return strings.ToLower(hash), nil
}

func stageNote(dir *os.Root, local, content string, mode fs.FileMode) (string, error) {
	temp := filepath.Join(filepath.Dir(local), ".leaf-edit-"+rand.Text()+".tmp")
	f, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(content)
	if err == nil {
		err = f.Chmod(mode.Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		dir.Remove(temp)
		return "", err
	}
	return temp, nil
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
