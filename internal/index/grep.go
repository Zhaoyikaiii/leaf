package index

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
)

var grepBuffers = sync.Pool{New: func() any { return new([64 << 10]byte) }}

type textMatcher struct {
	literal []byte
	re      *regexp.Regexp
}

func matcher(q string, regex bool) (textMatcher, error) {
	if !regex {
		return textMatcher{literal: []byte(q)}, nil
	}
	re, err := regexp.Compile(q)
	if err != nil {
		return textMatcher{}, invalid("invalid grep expression: %v", err)
	}
	prefix, _ := re.LiteralPrefix()
	return textMatcher{[]byte(prefix), re}, nil
}

// Read whole blocks, keeping the unfinished line across reads. A literal
// prefix eliminates irrelevant blocks before per-line regex work.
func (m textMatcher) find(ctx context.Context, r io.Reader) (line int, snippet string, err error) {
	const maxLineBytes = 1 << 20
	buf := grepBuffers.Get().(*[64 << 10]byte)
	defer grepBuffers.Put(buf)
	var tail []byte
	number := 1
	inspect := func(lines []byte) {
		// Keep validating the whole file after a hit so invalid UTF-8
		// later in the file cannot turn a binary file into a grep result.
		if line != 0 {
			return
		}
		if !bytes.Contains(lines, m.literal) {
			number += bytes.Count(lines, []byte{'\n'})
			return
		}
		for len(lines) > 0 {
			row, rest, _ := bytes.Cut(lines, []byte{'\n'})
			row = bytes.TrimSuffix(row, []byte{'\r'})
			at := -1
			if m.re != nil {
				if loc := m.re.FindIndex(row); loc != nil {
					at = loc[0]
				}
			} else {
				at = bytes.Index(row, m.literal)
			}
			if at >= 0 {
				start := max(0, at-100)
				for start < at && !utf8.RuneStart(row[start]) {
					start++
				}
				line, snippet = number, shortSnippet(string(row[start:min(len(row), start+768)]))
				return
			}
			number++
			lines = rest
		}
	}
	for {
		if err = ctx.Err(); err != nil {
			return 0, "", err
		}
		n, readErr := r.Read(buf[:])
		block := buf[:n]
		if end := bytes.LastIndexByte(block, '\n'); end >= 0 {
			first := bytes.IndexByte(block, '\n') + 1
			if len(tail) > 0 {
				if len(tail)+first-1 > maxLineBytes {
					return 0, "", nil
				}
				tail = append(tail, block[:first]...)
				if !utf8.Valid(tail) {
					return 0, "", nil
				}
				inspect(tail)
				tail = nil
				block = block[first:]
				end -= first
			}
			complete := block[:end+1]
			if !utf8.Valid(complete) {
				return 0, "", nil
			}
			inspect(complete)
			block = block[end+1:]
		}
		if len(tail)+len(block) > maxLineBytes {
			return 0, "", nil
		}
		tail = append(tail, block...)
		if readErr != nil {
			if readErr != io.EOF {
				return 0, "", readErr
			}
			if !utf8.Valid(tail) {
				return 0, "", nil
			}
			inspect(tail)
			return line, snippet, nil
		}
	}
}
func (s *Store) grep(ctx context.Context, root string, m textMatcher, allowed, excluded map[string]bool, limit int) ([]Hit, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	rules, _, err := loadSchema(dir)
	if err != nil {
		return nil, err
	}
	if rules.Lint.Enforce {
		return s.grepAccepted(ctx, m, allowed, excluded, limit)
	}
	group, ctx := errgroup.WithContext(ctx)
	jobs := make(chan string)
	group.Go(func() error {
		defer close(jobs)
		submit := func(p string) error {
			if excluded[p] || rules.IsIgnored(p) {
				return nil
			}
			select {
			case jobs <- p:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if allowed != nil {
			for p := range allowed {
				if err := submit(p); err != nil {
					return err
				}
			}
			return nil
		}
		return fs.WalkDir(dir.FS(), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if rules.IsIgnored(p) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() && markdownPath(p) {
				return submit(p)
			}
			return nil
		})
	})
	var mu sync.Mutex
	best := make([]Hit, 0, limit)
	for range min(4, runtime.GOMAXPROCS(0)) {
		group.Go(func() error {
			for p := range jobs {
				ok, err := regularNote(dir, p)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				f, err := dir.Open(filepath.FromSlash(p))
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				line, snippet, err := m.find(ctx, f)
				f.Close()
				if err != nil {
					return err
				}
				if line == 0 {
					continue
				}
				hit := Hit{Path: p, Title: stem(path.Base(p)), Snippet: snippet, Line: line}
				mu.Lock()
				pos, _ := slices.BinarySearchFunc(best, p, func(h Hit, p string) int { return strings.Compare(h.Path, p) })
				if pos < limit {
					if len(best) == limit {
						best = best[:limit-1]
					}
					best = slices.Insert(best, pos, hit)
				}
				mu.Unlock()
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return best, nil
}

func (s *Store) grepAccepted(ctx context.Context, m textMatcher, allowed, excluded map[string]bool, limit int) ([]Hit, error) {
	rows, err := s.readDB.QueryContext(ctx, "SELECT path, title, content FROM notes ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for len(hits) < limit && rows.Next() {
		var hit Hit
		var content string
		if err := rows.Scan(&hit.Path, &hit.Title, &content); err != nil {
			return nil, err
		}
		if excluded[hit.Path] || allowed != nil && !allowed[hit.Path] {
			continue
		}
		hit.Line, hit.Snippet, err = m.find(ctx, strings.NewReader(content))
		if err != nil {
			return nil, err
		}
		if hit.Line > 0 {
			hits = append(hits, hit)
		}
	}
	return hits, rows.Err()
}
