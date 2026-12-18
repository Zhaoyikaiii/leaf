package index

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"go.abhg.dev/goldmark/wikilink"
	"gopkg.in/yaml.v3"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
	"wuwei.local/app/internal/dbsql"
	"wuwei.local/app/internal/workflow"
)

var (
	ErrInvalidEdit = errors.New("invalid note edit")
	ErrNoteExists  = errors.New("目标路径已存在")
	assetTypes     = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".pdf": "application/pdf"}
)

const (
	hashConflictMessage = "笔记已在磁盘上变更，请用最新内容重新生成修改"
	assetLimit          = 32 << 20
)

type EditRequest struct {
	Path         string  `json:"path" jsonschema:"Vault-relative path returned by read_note"`
	ExpectedHash string  `json:"expected_hash" jsonschema:"Current SHA-256 content_hash returned by read_note"`
	Content      *string `json:"content,omitempty" jsonschema:"Full replacement Markdown text. Omit when using old_text and new_text."`
	OldText      *string `json:"old_text,omitempty" jsonschema:"Exact nonempty text occurring once in the note"`
	NewText      *string `json:"new_text,omitempty" jsonschema:"Replacement for old_text. An empty string deletes the matched text."`
}
type EditResult struct {
	WorkflowActions []workflow.WorkflowRecord `json:"workflow_actions,omitempty"`
	Path            string                    `json:"path"`
	ContentHash     string                    `json:"content_hash"`
	Updated         bool                      `json:"updated"`
}
type LineDifference struct {
	StartLine int    `json:"start_line"`
	Proposed  string `json:"proposed"`
	Current   string `json:"current"`
}
type EditConflict struct {
	Path           string         `json:"path"`
	ContentHash    string         `json:"content_hash"`
	CurrentContent string         `json:"current_content"`
	Difference     LineDifference `json:"difference"`
}

func (*EditConflict) Error() string { return hashConflictMessage }

type HashConflict struct {
	Path        string `json:"path"`
	ContentHash string `json:"content_hash"`
}

func (*HashConflict) Error() string { return hashConflictMessage }

type CreateRequest struct {
	Path    string  `json:"path" jsonschema:"New vault-relative Markdown path"`
	Content *string `json:"content" jsonschema:"UTF-8 Markdown content, which may be empty"`
}
type BatchEditOp struct {
	Action       string  `json:"action" jsonschema:"Operation kind: 'create' for a new note or 'edit' for an existing note"`
	Path         string  `json:"path" jsonschema:"Vault-relative Markdown path"`
	ExpectedHash string  `json:"expected_hash,omitempty" jsonschema:"Required for action='edit': current SHA-256 content_hash returned by read_note"`
	Content      *string `json:"content,omitempty" jsonschema:"Full UTF-8 Markdown content. For edit, omit when using old_text and new_text."`
	OldText      *string `json:"old_text,omitempty" jsonschema:"For edit: exact nonempty text occurring once in the note"`
	NewText      *string `json:"new_text,omitempty" jsonschema:"For edit: replacement for old_text. An empty string deletes the matched text."`
}
type BatchEditRequest struct {
	Operations []BatchEditOp `json:"operations" jsonschema:"Note creates and edits staged together with guarded rollback"`
}
type BatchEditResult struct {
	Results []EditResult `json:"results"`
}
type ArchiveRequest struct {
	Path         string `json:"path" jsonschema:"Vault-relative path of the note to move"`
	Destination  string `json:"destination" jsonschema:"Unused vault-relative Markdown path for the archived note"`
	ExpectedHash string `json:"expected_hash" jsonschema:"Current SHA-256 content_hash returned by read_note"`
}
type ArchiveResult struct {
	Path        string `json:"path"`
	SourcePath  string `json:"source_path"`
	ContentHash string `json:"content_hash"`
}
type CanvasNoteRequest struct {
	Path         string            `json:"path"`
	Entity       string            `json:"entity,omitempty"`
	Properties   map[string]string `json:"properties,omitempty"`
	Body         string            `json:"body,omitempty"`
	Source       string            `json:"source,omitempty"`
	ExpectedHash string            `json:"expected_hash,omitempty"`
	Relation     string            `json:"relation,omitempty"`
	Reverse      bool              `json:"reverse,omitempty"`
}
type ReplaceMatch struct {
	Path    string `json:"path"`
	Count   int    `json:"count"`
	Snippet string `json:"snippet"`
}
type ReplaceResult struct {
	Matches []ReplaceMatch `json:"matches"`
	Token   string         `json:"token"`
}

func validEntry(name string) bool {
	return name != "." && fs.ValidPath(name) && filepath.IsLocal(filepath.FromSlash(name)) && !strings.ContainsAny(name, "\\\x00\r\n")
}
func validateNotePath(p string) error {
	if !fs.ValidPath(p) || strings.Contains(p, "\\") || !filepath.IsLocal(filepath.FromSlash(p)) || !markdownPath(p) {
		return fmt.Errorf("%w: path must be a vault-relative Markdown file", ErrInvalidEdit)
	}
	return nil
}
func validateNoteHash(hash string) (string, error) {
	var dec [32]byte
	if _, err := hex.Decode(dec[:], []byte(hash)); len(hash) == 64 && err == nil {
		return strings.ToLower(hash), nil
	}
	return "", fmt.Errorf("%w: expected_hash must be a SHA-256 hex digest", ErrInvalidEdit)
}
func isLinkFallbackErr(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EXDEV)
}
func stageNote(dir *os.Root, local, content string, mode fs.FileMode) (string, error) {
	temp := filepath.Join(filepath.Dir(local), ".wuwei-edit-"+rand.Text()+".tmp")
	f, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, wErr := f.WriteString(content)
	if err := errors.Join(wErr, f.Chmod(mode.Perm()), f.Sync(), f.Close()); err != nil {
		_ = dir.Remove(temp)
		return "", err
	}
	return temp, nil
}
func readEditableNote(dir *os.Root, p, expected string, proposed *string) ([]byte, fs.FileMode, error) {
	if reg, err := regularNote(dir, p); err != nil || !reg {
		return nil, 0, cmp.Or(err, sql.ErrNoRows)
	}
	f, err := dir.Open(filepath.FromSlash(p))
	if err != nil {
		return nil, 0, iff(errors.Is(err, fs.ErrNotExist), sql.ErrNoRows, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, 0, cmp.Or(err, sql.ErrNoRows)
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, 0, err
	}
	if hash := digest(raw); hash != expected {
		if proposed == nil {
			return nil, 0, &HashConflict{p, hash}
		}
		cur := string(raw)
		a, b, start := strings.SplitAfter(*proposed, "\n"), strings.SplitAfter(cur, "\n"), 1
		for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
			a, b, start = a[1:], b[1:], start+1
		}
		for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
			a, b = a[:len(a)-1], b[:len(b)-1]
		}
		return nil, 0, &EditConflict{p, hash, cur, LineDifference{start, strings.Join(a, ""), strings.Join(b, "")}}
	}
	return raw, info.Mode(), nil
}
func requireUnused(dir *os.Root, local string) error {
	_, err := dir.Lstat(local)
	return iff(err == nil, ErrNoteExists, iff(errors.Is(err, fs.ErrNotExist), nil, err))
}
func checkDestination(rules *Schema, p string) error {
	return iff(rules.IsIgnored(p), fmt.Errorf("%w: destination is ignored", ErrInvalidEdit), nil)
}
func prepareNoteParent(dir *os.Root, p string) error {
	var parent string
	for _, part := range strings.Split(p, "/")[:max(0, strings.Count(p, "/"))] {
		parent = filepath.Join(parent, part)
		if err := dir.Mkdir(parent, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if info, err := dir.Lstat(parent); err != nil || !info.IsDir() {
			return cmp.Or(err, fmt.Errorf("%w: destination parent is not a regular directory", ErrInvalidEdit))
		}
	}
	return nil
}
func linkNote(dir *os.Root, src, dst string) error {
	err := dir.Link(src, dst)
	return iff(errors.Is(err, fs.ErrExist), ErrNoteExists, err)
}
func (s *Store) EditNote(ctx context.Context, root string, req EditRequest) (EditResult, error) {
	expected, hErr := validateNoteHash(req.ExpectedHash)
	if err := cmp.Or(validateNotePath(req.Path), hErr); err != nil {
		return EditResult{}, err
	}
	if req.Content != nil {
		if req.OldText != nil || req.NewText != nil || !utf8.ValidString(*req.Content) {
			return EditResult{}, fmt.Errorf("%w: content must be UTF-8 Markdown and cannot be combined with a patch", ErrInvalidEdit)
		}
	} else if req.OldText == nil || req.NewText == nil || *req.OldText == "" || !utf8.ValidString(*req.OldText) || !utf8.ValidString(*req.NewText) {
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
	if err != nil || rules.IsIgnored(req.Path) {
		return EditResult{}, cmp.Or(err, sql.ErrNoRows)
	}
	current, mode, err := readEditableNote(dir, req.Path, expected, req.Content)
	if err != nil {
		return EditResult{}, err
	}
	var proposed string
	if req.Content != nil {
		proposed = *req.Content
	} else {
		txt := string(current)
		at := strings.Index(txt, *req.OldText)
		if at < 0 || strings.Contains(txt[at+1:], *req.OldText) {
			return EditResult{}, fmt.Errorf("%w: old_text must occur exactly once", ErrInvalidEdit)
		}
		if proposed = txt[:at] + *req.NewText + txt[at+len(*req.OldText):]; !utf8.ValidString(proposed) {
			return EditResult{}, fmt.Errorf("%w: note must be UTF-8 Markdown", ErrInvalidEdit)
		}
	}
	res := EditResult{Path: req.Path, ContentHash: digest([]byte(proposed))}
	if res.ContentHash == expected {
		return res, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return EditResult{}, err
	}
	defer tx.Rollback()
	if _, err := dbsql.New(tx).RequirePath(ctx, req.Path); err != nil {
		return EditResult{}, err
	}
	if rules.Lint.Enforce {
		if err := s.checkDrafts(ctx, dir, rules, map[string]string{req.Path: proposed}); err != nil {
			return EditResult{}, err
		}
	}
	local := filepath.FromSlash(req.Path)
	temp, err := stageNote(dir, local, proposed, mode)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Remove(temp)
	_, _, rErr := readEditableNote(dir, req.Path, expected, req.Content)
	if err := cmp.Or(rErr, ctx.Err()); err != nil {
		return EditResult{}, err
	}
	if err := dir.Rename(temp, local); err != nil {
		return EditResult{}, err
	}
	res.Updated = true
	s.recordCheckedWrite(rules, req.Path, expected, res.ContentHash)
	return res, nil
}
func (s *Store) CreateNote(ctx context.Context, root string, req CreateRequest) (EditResult, error) {
	if err := validateNotePath(req.Path); err != nil {
		return EditResult{}, err
	}
	if req.Content == nil || !utf8.ValidString(*req.Content) {
		return EditResult{}, fmt.Errorf("%w: content must be UTF-8 Markdown", ErrInvalidEdit)
	}
	return withVault(root, func(dir *os.Root, rules *Schema) (EditResult, error) {
		if err := cmp.Or(checkDestination(rules, req.Path), ctx.Err()); err != nil {
			return EditResult{}, err
		}
		if rules.Lint.Enforce {
			tx, err := s.db.BeginTx(ctx, nil)
			if err != nil {
				return EditResult{}, err
			}
			defer tx.Rollback()
			if err := cmp.Or(requireUnused(dir, filepath.FromSlash(req.Path)), s.checkDrafts(ctx, dir, rules, map[string]string{req.Path: *req.Content})); err != nil {
				return EditResult{}, err
			}
		}
		res, err := s.publishNote(ctx, dir, req.Path, *req.Content, rules.Lint.Enforce)
		if err == nil {
			s.recordCheckedWrite(rules, req.Path, "", res.ContentHash)
		}
		return res, err
	})
}
func (s *Store) BatchEdit(ctx context.Context, root string, req BatchEditRequest) (BatchEditResult, error) {
	if len(req.Operations) == 0 {
		return BatchEditResult{}, fmt.Errorf("%w: operations must not be empty", ErrInvalidEdit)
	}
	type preparedOp struct {
		op       BatchEditOp
		local    string
		expected string
		proposed string
		hash     string
		changed  bool
	}
	seen := make(map[string]bool, len(req.Operations))
	ops := make([]preparedOp, len(req.Operations))
	for i, op := range req.Operations {
		if err := validateNotePath(op.Path); err != nil {
			return BatchEditResult{}, err
		}
		if seen[op.Path] {
			return BatchEditResult{}, fmt.Errorf("%w: duplicate path %q in batch", ErrInvalidEdit, op.Path)
		}
		seen[op.Path] = true
		p := preparedOp{op: op, local: filepath.FromSlash(op.Path)}
		switch op.Action {
		case "create":
			if op.Content == nil || !utf8.ValidString(*op.Content) || op.OldText != nil || op.NewText != nil || op.ExpectedHash != "" {
				return BatchEditResult{}, fmt.Errorf("%w: create operation for %q requires UTF-8 content without patch or expected_hash", ErrInvalidEdit, op.Path)
			}
			p.proposed = *op.Content
			p.hash = digest([]byte(p.proposed))
			p.changed = true
		case "edit":
			h, err := validateNoteHash(op.ExpectedHash)
			if err != nil {
				return BatchEditResult{}, err
			}
			p.expected = h
			if op.Content != nil {
				if op.OldText != nil || op.NewText != nil || !utf8.ValidString(*op.Content) {
					return BatchEditResult{}, fmt.Errorf("%w: edit content for %q must be UTF-8 Markdown and cannot be combined with a patch", ErrInvalidEdit, op.Path)
				}
			} else if op.OldText == nil || op.NewText == nil || *op.OldText == "" || !utf8.ValidString(*op.OldText) || !utf8.ValidString(*op.NewText) {
				return BatchEditResult{}, fmt.Errorf("%w: edit patch for %q requires nonempty old_text and UTF-8 new_text", ErrInvalidEdit, op.Path)
			}
		default:
			return BatchEditResult{}, fmt.Errorf("%w: unsupported batch action %q (expected 'create' or 'edit')", ErrInvalidEdit, op.Action)
		}
		ops[i] = p
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return BatchEditResult{}, err
	}
	defer dir.Close()
	rules, _, err := loadSchema(dir)
	if err != nil {
		return BatchEditResult{}, err
	}
	for _, p := range ops {
		if err := checkDestination(rules, p.op.Path); err != nil {
			return BatchEditResult{}, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return BatchEditResult{}, err
	}
	defer tx.Rollback()
	drafts := make(map[string]string, len(ops))
	for i := range ops {
		p := &ops[i]
		if p.op.Action == "create" {
			if err := requireUnused(dir, p.local); err != nil {
				return BatchEditResult{}, err
			}
			drafts[p.op.Path] = p.proposed
			continue
		}
		if _, err := dbsql.New(tx).RequirePath(ctx, p.op.Path); err != nil {
			return BatchEditResult{}, err
		}
		current, _, err := readEditableNote(dir, p.op.Path, p.expected, p.op.Content)
		if err != nil {
			return BatchEditResult{}, err
		}
		if p.op.Content != nil {
			p.proposed = *p.op.Content
		} else {
			txt := string(current)
			at := strings.Index(txt, *p.op.OldText)
			if at < 0 || strings.Contains(txt[at+1:], *p.op.OldText) {
				return BatchEditResult{}, fmt.Errorf("%w: old_text in %q must occur exactly once", ErrInvalidEdit, p.op.Path)
			}
			if p.proposed = txt[:at] + *p.op.NewText + txt[at+len(*p.op.OldText):]; !utf8.ValidString(p.proposed) {
				return BatchEditResult{}, fmt.Errorf("%w: note %q must be UTF-8 Markdown", ErrInvalidEdit, p.op.Path)
			}
		}
		p.hash = digest([]byte(p.proposed))
		p.changed = p.hash != p.expected
		if p.changed {
			drafts[p.op.Path] = p.proposed
		}
	}
	if len(drafts) > 0 && rules.Lint.Enforce {
		if err := s.checkDrafts(ctx, dir, rules, drafts); err != nil {
			return BatchEditResult{}, err
		}
	}
	writes := make([]noteWrite, 0, len(drafts))
	results := make([]EditResult, len(ops))
	for i, p := range ops {
		results[i] = EditResult{Path: p.op.Path, ContentHash: p.hash, Updated: p.changed}
		if p.changed {
			writes = append(writes, noteWrite{path: p.op.Path, expected: p.expected, content: p.proposed, proposed: p.op.Content})
		}
	}
	if err := publishWrites(ctx, dir, writes, ctx.Err); err != nil {
		return BatchEditResult{}, err
	}
	for _, p := range ops {
		if p.changed {
			s.recordCheckedWrite(rules, p.op.Path, p.expected, p.hash)
		}
	}
	return BatchEditResult{Results: results}, nil
}
func (s *Store) publishNote(ctx context.Context, dir *os.Root, name, content string, locked bool) (EditResult, error) {
	local := filepath.FromSlash(name)
	if err := prepareNoteParent(dir, name); err != nil {
		return EditResult{}, err
	}
	temp, err := stageNote(dir, local, content, 0600)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Remove(temp)
	if err := ctx.Err(); err != nil {
		return EditResult{}, err
	}
	if err := linkNote(dir, temp, local); err != nil {
		if err := s.createOnLinkError(ctx, dir, local, content, err, locked); err != nil {
			return EditResult{}, err
		}
	}
	return EditResult{Path: name, ContentHash: digest([]byte(content)), Updated: true}, nil
}
func (s *Store) createOnLinkError(ctx context.Context, dir *os.Root, local, content string, linkErr error, locked bool) error {
	if !isLinkFallbackErr(linkErr) {
		return linkErr
	}
	if !locked {
		lockCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		tx, err := s.db.BeginTx(lockCtx, nil)
		stop()
		if err != nil {
			return err
		}
		defer tx.Rollback()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := createExclusive(dir, local, content)
	return err
}
func createExclusive(dir *os.Root, local, content string) (fs.FileInfo, error) {
	f, err := dir.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, iff(errors.Is(err, fs.ErrExist), ErrNoteExists, err)
	}
	created, infoErr := f.Stat()
	_, wErr := f.WriteString(content)
	if err := errors.Join(wErr, f.Sync(), f.Close()); err != nil {
		if infoErr != nil {
			return nil, errors.Join(err, infoErr)
		}
		cur, statErr := dir.Lstat(local)
		if errors.Is(statErr, fs.ErrNotExist) {
			return nil, err
		}
		if statErr != nil {
			return nil, errors.Join(err, statErr)
		}
		if os.SameFile(created, cur) {
			return nil, errors.Join(err, dir.Remove(local))
		}
		return nil, err
	}
	return created, nil
}
func CreateFolder(root, name string) error {
	_, err := withVault(root, func(dir *os.Root, rules *Schema) (bool, error) {
		if !validEntry(name) || rules.IsIgnored(name) {
			return false, ErrInvalidEdit
		}
		if err := prepareNoteParent(dir, name); err != nil {
			return false, err
		}
		return true, dir.Mkdir(filepath.FromSlash(name), 0755)
	})
	return err
}
func (s *Store) ArchiveNote(ctx context.Context, root string, req ArchiveRequest) (ArchiveResult, error) {
	h, err := validateNoteHash(req.ExpectedHash)
	if err = cmp.Or(validateNotePath(req.Path), validateNotePath(req.Destination), err); err != nil {
		return ArchiveResult{}, err
	}
	req.ExpectedHash = h
	return s.relocateMode(ctx, root, req, false, false, true)
}
func (s *Store) RenameNote(ctx context.Context, root string, req ArchiveRequest) (ArchiveResult, error) {
	return s.MoveNote(ctx, root, req)
}
func (s *Store) MoveNote(ctx context.Context, root string, req ArchiveRequest) (ArchiveResult, error) {
	return s.relocateMode(ctx, root, req, false, false, false)
}
func (s *Store) RenameFolder(ctx context.Context, root, from, to string) (ArchiveResult, error) {
	return s.relocateMode(ctx, root, ArchiveRequest{Path: from, Destination: to}, true, false, false)
}
func (s *Store) TrashNote(ctx context.Context, root, name, hash string) (ArchiveResult, error) {
	return s.relocateMode(ctx, root, ArchiveRequest{Path: name, ExpectedHash: hash, Destination: ".trash/" + rand.Text() + "/" + name}, false, true, false)
}
func (s *Store) moveSingleFile(ctx context.Context, dir *os.Root, from, to, expected string) error {
	src, dst := filepath.FromSlash(from), filepath.FromSlash(to)
	raw, _, err := readEditableNote(dir, from, expected, nil)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := linkNote(dir, src, dst); err != nil {
		if err := s.createOnLinkError(ctx, dir, dst, string(raw), err, true); err != nil {
			return err
		}
		if _, _, err := readEditableNote(dir, from, expected, nil); err != nil {
			_ = dir.Remove(dst)
			return err
		}
		return dir.Remove(src)
	}
	orig, sErr := dir.Lstat(src)
	pub, tErr := dir.Lstat(dst)
	if err := errors.Join(sErr, tErr); err != nil {
		return err
	}
	if !orig.Mode().IsRegular() || !pub.Mode().IsRegular() || !os.SameFile(orig, pub) {
		return fmt.Errorf("移动时源文件已变化，保留两个路径 %s 和 %s", from, to)
	}
	if err := dir.Remove(src); err != nil {
		return errors.Join(err, dir.Remove(dst))
	}
	return nil
}
func (s *Store) relocateMode(ctx context.Context, root string, req ArchiveRequest, folder, trash, archiveOnly bool) (ArchiveResult, error) {
	from, to := req.Path, req.Destination
	if !archiveOnly && (!validEntry(from) || !validEntry(to) || strings.HasPrefix(to, from+"/") || strings.ContainsAny(to, "#[]|") || (!folder && (!markdownPath(from) || !markdownPath(to)))) {
		return ArchiveResult{}, ErrInvalidEdit
	}
	return withVault(root, func(dir *os.Root, rules *Schema) (res ArchiveResult, err error) {
		if archiveOnly {
			if err := cmp.Or(iff(rules.IsIgnored(from), sql.ErrNoRows, nil), checkDestination(rules, to)); err != nil {
				return res, err
			}
		} else if from == ".wuwei" || to == ".wuwei" || rules.IsIgnored(from) || (!trash && rules.IsIgnored(to)) {
			return res, ErrInvalidEdit
		}
		if err := ctx.Err(); err != nil {
			return res, err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return res, err
		}
		defer tx.Rollback()
		src, dst := filepath.FromSlash(from), filepath.FromSlash(to)
		if archiveOnly {
			if _, err := dbsql.New(tx).RequirePath(ctx, from); err != nil {
				return res, err
			}
		} else if err := requireUnused(dir, dst); err != nil {
			return res, err
		}
		if folder {
			for p := from; p != "."; p = path.Dir(p) {
				if info, err := dir.Lstat(filepath.FromSlash(p)); err != nil || !info.IsDir() {
					return res, cmp.Or(err, ErrInvalidEdit)
				}
			}
		} else {
			if req.ExpectedHash, err = validateNoteHash(req.ExpectedHash); err != nil {
				return res, err
			}
			if _, _, err := readEditableNote(dir, from, req.ExpectedHash, nil); err != nil {
				return res, err
			}
		}
		if archiveOnly && !rules.Lint.Enforce {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if err := prepareNoteParent(dir, to); err != nil {
				return res, err
			}
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if err := s.moveSingleFile(ctx, dir, from, to, req.ExpectedHash); err != nil {
				return res, err
			}
			return ArchiveResult{to, from, req.ExpectedHash}, nil
		}
		if archiveOnly {
			if err := requireUnused(dir, dst); err != nil {
				return res, err
			}
		}
		notes, err := readVaultNotes(ctx, dir, rules)
		if err != nil {
			return res, err
		}
		if !folder {
			n, ok := notes[from]
			if !ok {
				return res, iff(archiveOnly, sql.ErrNoRows, ErrInvalidEdit)
			}
			if h := digest([]byte(n.note.Content)); h != req.ExpectedHash {
				return res, &HashConflict{from, h}
			}
		}
		move := func(name string) string {
			if name == from || (folder && strings.HasPrefix(name, from+"/")) {
				return to + name[len(from):]
			}
			return name
		}
		next := make(map[string]parsed, len(notes))
		for p, n := range notes {
			if trash && p == from {
				continue
			}
			if dest := move(p); dest != p {
				if rules.IsIgnored(dest) {
					return res, ErrInvalidEdit
				}
				n = rules.parseNote(dest, []byte(n.note.Content), false)
				next[dest] = n
			} else {
				next[p] = n
			}
		}
		changes := map[string]string{}
		before := noteDestinations(notes)
		if !trash && !archiveOnly {
			after := noteDestinations(next)
			for p, n := range notes {
				if err := ctx.Err(); err != nil {
					return res, err
				}
				content, err := rewriteTargets(dir, rules, n, before, after, move)
				if err != nil {
					return res, fmt.Errorf("%s: %w", p, err)
				}
				if content != n.note.Content {
					changes[p], next[move(p)] = content, rules.parseNote(move(p), []byte(content), false)
				}
			}
		}
		if err := rules.validateChanges(ctx, next); err != nil {
			return res, err
		}
		if !trash {
			final := noteDestinations(next)
			var issues []LintIssue
			for _, p := range slices.Sorted(maps.Keys(notes)) {
				updated, j := next[move(p)].note.Links, 0
				for _, l := range notes[p].note.Links {
					if l.Kind == "outline" {
						continue
					}
					if archiveOnly {
						if want, st := before.resolve(p, l.Kind, l.Raw); st == "resolved" {
							if got, st2 := final.resolve(move(p), l.Kind, l.Raw); st2 != "resolved" || got != move(want) {
								issues = append(issues, LintIssue{Path: p, Line: l.line, Code: "link", Message: fmt.Sprintf("moving %q to %q would break or redirect link %q. Expected target %q.", from, to, l.Raw, move(want))})
							}
						}
						continue
					}
					for j < len(updated) && updated[j].Kind == "outline" {
						j++
					}
					if j >= len(updated) {
						return res, fmt.Errorf("%s: 无法保留链接 %s", p, l.Raw)
					}
					want, _ := before.resolve(p, l.Kind, l.Raw)
					got, _ := final.resolve(move(p), updated[j].Kind, updated[j].Raw)
					if want != "" && got != move(want) {
						return res, fmt.Errorf("%s: 无法保留链接 %s", p, l.Raw)
					}
					j++
				}
			}
			if err := lintErrors(issues); err != nil {
				return res, err
			}
		}
		if err := prepareNoteParent(dir, to); err != nil {
			return res, err
		}
		err = publishChanges(ctx, dir, notes, changes, func() error {
			if !archiveOnly {
				if err := requireUnused(dir, dst); err != nil {
					return err
				}
			}
			if folder {
				return dir.Rename(src, dst)
			}
			expected := req.ExpectedHash
			if c, ok := changes[from]; ok {
				expected = digest([]byte(c))
			}
			res.ContentHash = expected
			return s.moveSingleFile(ctx, dir, from, to, expected)
		})
		if err == nil {
			res.Path, res.SourcePath = to, from
		}
		return res, err
	})
}
func (s *Schema) validateChanges(ctx context.Context, notes map[string]parsed) error {
	if !s.Lint.Enforce {
		return ctx.Err()
	}
	issues, err := s.lintNotes(ctx, notes)
	return cmp.Or(err, lintErrors(issues))
}
func publishChanges(ctx context.Context, dir *os.Root, notes map[string]parsed, changes map[string]string, finish func() error) error {
	writes := make([]noteWrite, 0, len(changes))
	for _, p := range slices.Sorted(maps.Keys(changes)) {
		writes = append(writes, noteWrite{path: p, expected: digest([]byte(notes[p].note.Content)), content: changes[p]})
	}
	return publishWrites(ctx, dir, writes, finish)
}

type noteWrite struct {
	path, expected, content string  // An empty expected hash denotes an exclusive create.
	proposed                *string // Complete replacement for a conflict diff, if supplied.
}

// Stage the entire set before publishing. The caller holds the database writer
// lock, but external editors can still replace a path or save it in place.
func publishWrites(ctx context.Context, dir *os.Root, writes []noteWrite, finish func() error) (err error) {
	type staged struct {
		noteWrite
		local, temp, backup string
		identity            fs.FileInfo
		published           bool
	}
	files := make([]staged, len(writes))
	defer func() {
		for i := len(files) - 1; i >= 0; i-- {
			f := &files[i]
			if f.temp != "" {
				_ = dir.Remove(f.temp)
			}
			if err == nil || !f.published {
				if f.backup != "" {
					_ = dir.Remove(f.backup)
				}
				continue
			}
			// Check both the file identity and its content before undoing this write.
			cur, check := dir.Lstat(f.local)
			if check == nil && (f.identity == nil || !os.SameFile(cur, f.identity)) {
				check = errors.New("file was replaced")
			}
			if check == nil {
				_, _, check = readEditableNote(dir, f.path, digest([]byte(f.content)), nil)
			}
			if check == nil {
				if f.backup == "" {
					check = dir.Remove(f.local)
				} else {
					check = dir.Rename(f.backup, f.local)
				}
			}
			if check != nil {
				detail := fmt.Sprintf("rollback %q failed: %v", f.path, check)
				if f.backup != "" {
					detail += "; original saved at " + f.backup
				}
				err = errors.Join(err, errors.New(detail))
			}
		}
	}()
	for i, w := range writes {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := &files[i]
		f.noteWrite, f.local = w, filepath.FromSlash(w.path)
		mode := fs.FileMode(0600)
		if w.expected == "" {
			if err := prepareNoteParent(dir, w.path); err != nil {
				return err
			}
			if err := requireUnused(dir, f.local); err != nil {
				return err
			}
		} else {
			var raw []byte
			raw, mode, err = readEditableNote(dir, w.path, w.expected, w.proposed)
			if err != nil {
				return err
			}
			backup := filepath.Join(filepath.Dir(f.local), ".wuwei-backup-"+rand.Text()+".tmp")
			if err := dir.Link(f.local, backup); err != nil {
				if !isLinkFallbackErr(err) {
					return err
				}
				if backup, err = stageNote(dir, f.local, string(raw), mode); err != nil {
					return err
				}
			}
			f.backup = backup
		}
		if f.temp, err = stageNote(dir, f.local, w.content, mode); err != nil {
			return err
		}
		if f.identity, err = dir.Lstat(f.temp); err != nil {
			return err
		}
	}
	for i := range files {
		f := &files[i]
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.expected == "" {
			if err := linkNote(dir, f.temp, f.local); err != nil {
				if !isLinkFallbackErr(err) {
					return err
				}
				if f.identity, err = createExclusive(dir, f.local, f.content); err != nil {
					return err
				}
			}
		} else {
			if _, _, err := readEditableNote(dir, f.path, f.expected, f.proposed); err != nil {
				return err
			}
			if err := dir.Rename(f.temp, f.local); err != nil {
				return err
			}
			f.temp = ""
		}
		f.published = true
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return finish()
}
func sourceOffset(src, target []byte) int {
	if len(target) == 0 {
		return -1
	}
	if i := cap(src) - cap(target); i >= 0 && i < len(src) && &src[i] == &target[0] {
		return i
	}
	for i := 0; i < len(src); i++ {
		n := bytes.Index(src[i:], target)
		if n < 0 {
			break
		}
		if i += n; &src[i] == &target[0] {
			return i
		}
	}
	return -1
}
func rewriteTargets(dir *os.Root, rules *Schema, n parsed, before, after lookup, move func(string) string) (string, error) {
	content, origin := n.note.Content, n.note.Path
	_, base := frontmatter(content)
	src, dest := []byte(content[base:]), move(origin)
	type patch struct {
		end   int
		value string
	}
	edits := map[int]patch{}
	replace := func(pos int, raw string, md bool) {
		kind := iff(md, "markdown", "wikilink")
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
			cand, ok := parseLinkTarget(raw, md)
			if status != "missing" || !ok {
				return
			}
			if !strings.HasPrefix(cand, "/") && (md || strings.HasPrefix(cand, ".")) {
				cand = path.Join(path.Dir(origin), cand)
			}
			cand = strings.TrimPrefix(cand, "/")
			if reg, _ := regularNote(dir, cand); !validEntry(cand) || !reg {
				return
			}
			target, asset = cand, true
		}
		want := move(target)
		if !asset {
			if got, _ := after.resolve(dest, kind, raw); got == want && (target == want || (!md && !strings.Contains(name, "/") && !strings.EqualFold(stem(path.Base(target)), stem(name)))) {
				return
			}
		} else if target == want && (!md || path.Dir(origin) == path.Dir(dest)) {
			return
		}
		rep := want
		if md {
			if strings.HasPrefix(name, "/") {
				rep = "/" + want
			} else if rel, err := filepath.Rel(filepath.FromSlash(path.Dir(dest)), filepath.FromSlash(want)); err == nil {
				rep = filepath.ToSlash(rel)
			} else {
				return
			}
			rep = strings.Join(mapSlice(strings.Split(rep, "/"), url.PathEscape), "/")
		} else {
			rep = iff(strings.HasPrefix(name, "/"), "/", "") + iff(!markdownPath(name), stem(want), want)
			if !asset {
				if short := path.Base(rep); !strings.Contains(name, "/") {
					if got, _ := after.resolve(dest, kind, short); got == want {
						rep = short
					}
				}
				if got, _ := after.resolve(dest, kind, rep); got != want {
					rep = "/" + want
				}
			}
		}
		if pos >= 0 && rep != name && strings.HasPrefix(content[pos:], name) {
			edits[pos] = patch{pos + len(name), rep}
		}
	}
	rows := lineStarts([]byte(content))
	for _, f := range n.fields {
		key := normalizeKey(f.key)
		_, typed := rules.propertyRule(n.entityRule, origin, key)
		if f.value == nil || typed || key == "aliases" || key == "alias" || key == "tags" || key == "tree_scope" {
			continue
		}
		for _, item := range iff(f.value.Kind == yaml.SequenceNode, f.value.Content, []*yaml.Node{f.value}) {
			val := strings.TrimSpace(item.Value)
			if item.Kind != yaml.ScalarNode || item.Line >= len(rows) || !strings.HasPrefix(val, "[[") || !strings.HasSuffix(val, "]]") {
				continue
			}
			raw, _, _ := strings.Cut(val[2:len(val)-2], "|")
			raw, start := strings.TrimSpace(raw), rows[item.Line]
			for i := 1; i < item.Column && start < base; i++ {
				_, sz := utf8.DecodeRuneInString(content[start:])
				start += sz
			}
			if start <= base {
				if at := strings.Index(content[start:base], raw); at >= 0 {
					replace(start+at, raw, false)
				}
			}
		}
	}
	_ = ast.Walk(markdown.Parser().Parse(text.NewReader(src)), func(node ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		var target []byte
		switch x := node.(type) {
		case *wikilink.Node:
			name := strings.TrimSuffix(string(x.Target), "\\")
			if trim := strings.TrimSpace(name); trim != "" {
				if at := sourceOffset(src, x.Target); at >= 0 {
					replace(base+at+strings.Index(name, trim), trim, false)
				} else if start := wikilinkOffset(x, src); start >= 0 {
					replace(base+start+2+strings.Index(name, trim), trim, false)
				}
			}
			return ast.WalkSkipChildren, nil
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
		out.WriteString(content[start:at] + edits[at].value)
		start = edits[at].end
	}
	return out.String() + content[start:], nil
}
func appendSection(content, text, eol string) string {
	if text == "" {
		return content
	}
	if content != "" && !strings.HasSuffix(content, eol) {
		content += eol
	}
	if content != "" && !strings.HasSuffix(content, eol+eol) {
		content += eol
	}
	return content + text + eol
}
func appendBody(content, body string) string {
	return appendSection(content, strings.TrimSpace(body), "\n")
}
func appendLink(content, link string) string {
	return appendSection(content, link, iff(strings.Contains(content, "\r\n"), "\r\n", "\n"))
}
func (s *Store) CreateCanvasNote(ctx context.Context, root string, req CanvasNoteRequest) (EditResult, error) {
	if err := validateNotePath(req.Path); err != nil {
		return EditResult{}, err
	}
	tpl := ScaffoldRequest{Path: req.Path, Entity: normalizeKey(req.Entity), Properties: maps.Clone(req.Properties)}
	if req.Source == "" && req.Relation == "" && tpl.Entity != "" {
		return s.scaffoldWithBody(ctx, root, tpl, req.Body)
	}
	return withVault(root, func(dir *os.Root, rules *Schema) (EditResult, error) {
		renderDraft := func() (string, error) {
			if tpl.Entity != "" {
				c, err := rules.scaffoldContent(tpl)
				return appendBody(c, req.Body), iff(err != nil, fmt.Errorf("%w: %v", ErrInvalidEdit, err), nil)
			}
			var fm string
			if len(tpl.Properties) > 0 {
				var err error
				if fm, err = rules.renderFrontmatter(req.Path, nil, tpl.Properties, false); err != nil {
					return "", fmt.Errorf("%w: %v", ErrInvalidEdit, err)
				}
			}
			return appendBody(fm+"# "+stem(path.Base(req.Path))+"\n\n", req.Body), nil
		}
		if req.Source == "" && req.Relation == "" {
			c, err := renderDraft()
			if err != nil {
				return EditResult{}, err
			}
			return s.CreateNote(ctx, root, CreateRequest{Path: req.Path, Content: &c})
		}
		rel := normalizeKey(req.Relation)
		if validateNotePath(req.Source) != nil || !fieldName.MatchString(rel) || strings.ContainsAny(req.Source+req.Path, "[]|#\r\n") || rules.IsIgnored(req.Source) || rules.IsIgnored(req.Path) {
			return EditResult{}, ErrInvalidEdit
		}
		hash, err := validateNoteHash(req.ExpectedHash)
		if err != nil {
			return EditResult{}, err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return EditResult{}, err
		}
		defer tx.Rollback()
		_, pErr := dbsql.New(tx).RequirePath(ctx, req.Source)
		raw, _, rErr := readEditableNote(dir, req.Source, hash, nil)
		if err := cmp.Or(pErr, requireUnused(dir, req.Path), rErr); err != nil {
			return EditResult{}, err
		}
		from, to := iff(req.Reverse, req.Path, req.Source), iff(req.Reverse, req.Source, req.Path)
		link := "[[/" + to + "]]"
		if req.Reverse && rel != relationLinksTo {
			if tpl.Properties == nil {
				tpl.Properties = map[string]string{}
			}
			if _, ok := tpl.Properties[rel]; ok {
				return EditResult{}, fmt.Errorf("%w: 重复的关联属性 %s", ErrInvalidEdit, rel)
			}
			tpl.Properties[rel] = link
		}
		content, err := renderDraft()
		if err != nil {
			return EditResult{}, err
		}
		source, changes := string(raw), map[string]string{}
		if !req.Reverse {
			source = appendLink(source, iff(rel != relationLinksTo, rel+":: "+link, link))
			changes[from] = source
		} else if rel == relationLinksTo {
			content = appendLink(content, link)
		}
		notes := map[string]parsed{}
		if rules.Lint.Enforce || tpl.Entity != "" {
			if notes, err = readVaultNotes(ctx, dir, rules); err != nil {
				return EditResult{}, err
			}
		}
		notes[req.Source], notes[req.Path] = rules.parseNote(req.Source, []byte(source), false), rules.parseNote(req.Path, []byte(content), false)
		if !slices.ContainsFunc(notes[from].note.Links, func(l Link) bool { return l.Relation == rel && l.Raw == "/"+to && l.Kind != "outline" }) {
			return EditResult{}, fmt.Errorf("%w: 无法解析关联，请检查关系名、属性类型和 Markdown 分隔符", ErrInvalidEdit)
		}
		if r, ok := rules.relations[rel]; ok && !r.allows(notes[from].note.Entity, notes[to].note.Entity) {
			return EditResult{}, fmt.Errorf("%w: %s 不支持此实体类型或方向", ErrInvalidEdit, rel)
		}
		if rules.Lint.Enforce || tpl.Entity != "" {
			issues, err := rules.lintNotes(ctx, notes)
			if err != nil {
				return EditResult{}, err
			}
			if !rules.Lint.Enforce {
				issues = slices.DeleteFunc(issues, func(i LintIssue) bool { return i.Path != req.Path })
			}
			if err := lintErrors(issues); err != nil {
				return EditResult{}, err
			}
		}
		var res EditResult
		err = publishChanges(ctx, dir, map[string]parsed{req.Source: {note: Note{Content: string(raw)}}}, changes, func() error {
			if req.Reverse {
				if _, _, err := readEditableNote(dir, req.Source, hash, nil); err != nil {
					return err
				}
			}
			res, err = s.publishNote(ctx, dir, req.Path, content, true)
			return err
		})
		return res, err
	})
}
func (s *Store) Replace(ctx context.Context, root, find, replacement, token string) (ReplaceResult, error) {
	res := ReplaceResult{Matches: []ReplaceMatch{}}
	if find == "" || find == replacement {
		return res, ErrInvalidEdit
	}
	return withVault(root, func(dir *os.Root, rules *Schema) (ReplaceResult, error) {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return res, err
		}
		defer tx.Rollback()
		notes, err := readVaultNotes(ctx, dir, rules)
		if err != nil {
			return res, err
		}
		changes, hashes := map[string]string{}, map[string]string{}
		for p, n := range notes {
			if cnt := strings.Count(n.note.Content, find); cnt > 0 {
				hashes[p], changes[p] = digest([]byte(n.note.Content)), strings.ReplaceAll(n.note.Content, find, replacement)
				res.Matches = append(res.Matches, ReplaceMatch{p, cnt, shortSnippet(n.note.Content[max(0, strings.Index(n.note.Content, find)-55):])})
			}
		}
		slices.SortFunc(res.Matches, func(a, b ReplaceMatch) int { return strings.Compare(a.Path, b.Path) })
		raw, _ := json.Marshal([]any{root, find, replacement, hashes})
		if res.Token = digest(raw); token == "" || token != res.Token {
			return res, iff(token == "", nil, errors.New("匹配内容已变更，请重新预览"))
		}
		if rules.Lint.Enforce {
			next := maps.Clone(notes)
			for p, ch := range changes {
				next[p] = rules.parseNote(p, []byte(ch), false)
			}
			if err := rules.validateChanges(ctx, next); err != nil {
				return res, err
			}
			if err := lintErrors(rules.lintTransitions(notes, next)); err != nil {
				return res, err
			}
		}
		err = publishChanges(ctx, dir, notes, changes, ctx.Err)
		if err == nil {
			for p, content := range changes {
				s.recordCheckedWrite(rules, p, hashes[p], digest([]byte(content)))
			}
		}
		return res, err
	})
}
func SaveAsset(root, folder, name, data string) (string, error) {
	ext := strings.ToLower(path.Ext(name))
	if !validEntry(folder) || strings.ContainsAny(folder, "|[]#") || assetTypes[ext] == "" || len(data) > base64.StdEncoding.EncodedLen(assetLimit) {
		return "", ErrInvalidEdit
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) > assetLimit || http.DetectContentType(raw) != assetTypes[ext] {
		return "", errors.New("附件格式不匹配或超过 32 MiB")
	}
	return withVault(root, func(dir *os.Root, rules *Schema) (string, error) {
		target := folder + "/" + rand.Text() + ext
		if rules.IsIgnored(target) {
			return "", ErrInvalidEdit
		}
		if err := prepareNoteParent(dir, target); err != nil {
			return "", err
		}
		local := filepath.FromSlash(target)
		temp, err := stageNote(dir, local, string(raw), 0600)
		if err != nil {
			return "", err
		}
		defer dir.Remove(temp)
		if err := linkNote(dir, temp, local); err != nil {
			if !isLinkFallbackErr(err) {
				return "", err
			}
			if err := dir.Rename(temp, local); err != nil {
				return "", err
			}
		}
		return target, nil
	})
}
func ReadAsset(ctx context.Context, root, origin, raw string, wiki bool) (string, error) {
	target, ok := parseLinkTarget(raw, !wiki)
	if !ok || !validEntry(origin) || !markdownPath(origin) || !internal(raw) {
		return "", ErrInvalidEdit
	}
	if !strings.HasPrefix(target, "/") && (!wiki || strings.HasPrefix(target, ".")) {
		target = path.Join(path.Dir(origin), target)
	}
	target = strings.TrimPrefix(target, "/")
	mime := assetTypes[strings.ToLower(path.Ext(target))]
	if mime == "" || !validEntry(target) {
		return "", ErrInvalidEdit
	}
	return withVault(root, func(dir *os.Root, rules *Schema) (string, error) {
		if rules.IsIgnored(target) || rules.IsIgnored(origin) {
			return "", ErrInvalidEdit
		}
		reg, err := regularNote(dir, target)
		if err == nil && !reg && wiki {
			var match string
			err = fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, err error) error {
				if err != nil || rules.IsIgnored(p) {
					return iff(err != nil, err, iff(d != nil && d.IsDir(), fs.SkipDir, nil))
				}
				if d.Type().IsRegular() && strings.HasSuffix("/"+p, "/"+target) {
					if match != "" {
						return fmt.Errorf("附件名称不唯一 %s", target)
					}
					match = p
				}
				return ctx.Err()
			})
			if err == nil && match != "" {
				reg, err = regularNote(dir, match)
				target = match
			}
		}
		if err != nil || !reg {
			return "", cmp.Or(err, fs.ErrNotExist)
		}
		f, err := dir.Open(filepath.FromSlash(target))
		if err != nil {
			return "", err
		}
		defer f.Close()
		buf, err := io.ReadAll(io.LimitReader(f, assetLimit+1))
		if err != nil || len(buf) > assetLimit || http.DetectContentType(buf) != mime {
			return "", cmp.Or(err, ErrInvalidEdit)
		}
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(buf), nil
	})
}
