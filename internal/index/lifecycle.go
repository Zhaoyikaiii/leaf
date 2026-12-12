package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"leaf.local/app/internal/dbsql"
)

var ErrNoteExists = errors.New("目标路径已存在")

type CreateRequest struct {
	Path    string  `json:"path" jsonschema:"New vault-relative Markdown path"`
	Content *string `json:"content" jsonschema:"UTF-8 Markdown content, which may be empty"`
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

func (s *Store) CreateNote(ctx context.Context, root string, req CreateRequest) (EditResult, error) {
	if err := validateNotePath(req.Path); err != nil {
		return EditResult{}, err
	}
	if req.Content == nil || !utf8.ValidString(*req.Content) {
		return EditResult{}, fmt.Errorf("%w: content must be UTF-8 Markdown", ErrInvalidEdit)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Close()
	rules, _, err := loadSchema(dir)
	if err != nil {
		return EditResult{}, err
	}
	if err := checkDestination(rules, req.Path); err != nil {
		return EditResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return EditResult{}, err
	}
	local := filepath.FromSlash(req.Path)
	if rules.Lint.Enforce {
		// Serialize the vault-wide draft check and publication with other
		// writers sharing this cache.
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return EditResult{}, err
		}
		defer tx.Rollback()
		if _, err := dir.Lstat(local); err == nil {
			return EditResult{}, ErrNoteExists
		} else if !errors.Is(err, fs.ErrNotExist) {
			return EditResult{}, err
		}
		if err := rules.enforceDraft(ctx, dir, req.Path, *req.Content); err != nil {
			return EditResult{}, err
		}
	}
	if err := prepareNoteParent(dir, req.Path); err != nil {
		return EditResult{}, err
	}
	temp, err := stageNote(dir, local, *req.Content, 0600)
	if err != nil {
		return EditResult{}, err
	}
	defer dir.Remove(temp)
	if err := ctx.Err(); err != nil {
		return EditResult{}, err
	}
	if err := linkNote(dir, temp, local); err != nil {
		if err := s.createOnLinkError(ctx, dir, local, *req.Content, err, rules.Lint.Enforce); err != nil {
			return EditResult{}, err
		}
	}
	return EditResult{Path: req.Path, ContentHash: digest([]byte(*req.Content)), Updated: true}, nil
}

func (s *Store) createOnLinkError(ctx context.Context, dir *os.Root, local, content string, linkErr error, locked bool) error {
	if !errors.Is(linkErr, errors.ErrUnsupported) {
		return linkErr
	}
	// The final path is visible during the fallback write. Keep indexers
	// using this cache out until the file is complete or cleaned up.
	if !locked {
		lockCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		defer cancel()
		// Cancellation may interrupt lock acquisition. Keep the lock during I/O.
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

	f, err := dir.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, fs.ErrExist) {
		return ErrNoteExists
	}
	if err != nil {
		return err
	}
	created, infoErr := f.Stat()
	_, err = f.WriteString(content)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		if infoErr != nil {
			return errors.Join(err, infoErr)
		}
		current, statErr := dir.Lstat(local)
		switch {
		case errors.Is(statErr, fs.ErrNotExist):
			return err
		case statErr != nil:
			return errors.Join(err, statErr)
		case os.SameFile(created, current):
			return errors.Join(err, dir.Remove(local))
		}
		return err
	}
	return nil
}

func (s *Store) ArchiveNote(ctx context.Context, root string, req ArchiveRequest) (ArchiveResult, error) {
	if err := validateNotePath(req.Path); err != nil {
		return ArchiveResult{}, err
	}
	if err := validateNotePath(req.Destination); err != nil {
		return ArchiveResult{}, err
	}
	expected, err := validateNoteHash(req.ExpectedHash)
	if err != nil {
		return ArchiveResult{}, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return ArchiveResult{}, err
	}
	defer dir.Close()
	rules, _, err := loadSchema(dir)
	if err != nil {
		return ArchiveResult{}, err
	}
	if rules.IsIgnored(req.Path) {
		return ArchiveResult{}, sql.ErrNoRows
	}
	if err := checkDestination(rules, req.Destination); err != nil {
		return ArchiveResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return ArchiveResult{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ArchiveResult{}, err
	}
	defer tx.Rollback() // Hold the same cross-process writer lock as EditNote.
	if _, err := dbsql.New(tx).RequirePath(ctx, req.Path); err != nil {
		return ArchiveResult{}, err
	}
	raw, _, err := readEditableNote(dir, req.Path)
	if err != nil {
		return ArchiveResult{}, err
	}
	if hash := digest(raw); hash != expected {
		return ArchiveResult{}, &HashConflict{Path: req.Path, ContentHash: hash}
	}
	source, target := filepath.FromSlash(req.Path), filepath.FromSlash(req.Destination)
	if rules.Lint.Enforce {
		if _, err := dir.Lstat(target); err == nil {
			return ArchiveResult{}, ErrNoteExists
		} else if !errors.Is(err, fs.ErrNotExist) {
			return ArchiveResult{}, err
		}
		if err := rules.enforceArchive(ctx, dir, req, raw); err != nil {
			return ArchiveResult{}, err
		}
		current, _, err := readEditableNote(dir, req.Path)
		if err != nil {
			return ArchiveResult{}, err
		}
		if hash := digest(current); hash != expected {
			return ArchiveResult{}, &HashConflict{Path: req.Path, ContentHash: hash}
		}
	}
	if err := ctx.Err(); err != nil {
		return ArchiveResult{}, err
	}
	if err := prepareNoteParent(dir, req.Destination); err != nil {
		return ArchiveResult{}, err
	}
	if err := linkNote(dir, source, target); err != nil {
		return ArchiveResult{}, err
	}
	result := ArchiveResult{Path: req.Destination, SourcePath: req.Path, ContentHash: expected}
	// Publish the destination before unlinking the source so interruption can
	// leave two names for the note but cannot lose its contents.
	sourceInfo, sourceErr := dir.Lstat(source)
	targetInfo, targetErr := dir.Lstat(target)
	if err := errors.Join(sourceErr, targetErr); err != nil {
		return result, fmt.Errorf("verify archive before removing %q: %w", req.Path, err)
	}
	if !sourceInfo.Mode().IsRegular() || !targetInfo.Mode().IsRegular() || !os.SameFile(sourceInfo, targetInfo) {
		return result, fmt.Errorf("archive source or destination changed before unlinking %q", req.Path)
	}
	if err := dir.Remove(source); err != nil {
		return result, fmt.Errorf("archive retained %q after saving %q: %w", req.Path, req.Destination, err)
	}
	return result, nil
}

func checkDestination(rules *Schema, path string) error {
	if rules.IsIgnored(path) {
		return fmt.Errorf("%w: destination is ignored", ErrInvalidEdit)
	}
	return nil
}

func prepareNoteParent(dir *os.Root, path string) error {
	parts := strings.Split(path, "/")
	var parent string
	for _, part := range parts[:len(parts)-1] {
		parent = filepath.Join(parent, part)
		if err := dir.Mkdir(parent, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, err := dir.Lstat(parent)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: destination parent is not a regular directory", ErrInvalidEdit)
		}
	}
	return nil
}

func linkNote(dir *os.Root, source, target string) error {
	err := dir.Link(source, target)
	if errors.Is(err, fs.ErrExist) {
		return ErrNoteExists
	}
	return err
}
