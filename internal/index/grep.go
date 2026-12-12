package index

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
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

// Keep validating after the first hit. Invalid UTF-8 or an oversized line
// anywhere in a file disqualifies it, including after a matching line.
func (m textMatcher) find(ctx context.Context, r io.Reader) (line int, snippet string, err error) {
	buf := grepBuffers.Get().(*[64 << 10]byte)
	defer grepBuffers.Put(buf)
	sc := bufio.NewScanner(r)
	sc.Buffer(buf[:], (1<<20)+1) // Allow the newline following a 1 MiB line.
	for number := 1; sc.Scan(); number++ {
		if err := ctx.Err(); err != nil {
			return 0, "", err
		}
		row := sc.Bytes()
		if !utf8.Valid(row) {
			return 0, "", nil
		}
		if line != 0 {
			continue
		}
		at := bytes.Index(row, m.literal)
		if at < 0 {
			continue
		}
		if m.re != nil {
			loc := m.re.FindIndex(row)
			if loc == nil {
				continue
			}
			at = loc[0]
		}
		start := max(0, at-100)
		for start < at && !utf8.RuneStart(row[start]) {
			start++
		}
		line, snippet = number, shortSnippet(string(row[start:min(len(row), start+768)]))
	}
	if errors.Is(sc.Err(), bufio.ErrTooLong) {
		return 0, "", nil
	}
	return line, snippet, sc.Err()
}

func (s *Store) grep(ctx context.Context, root string, m textMatcher, allowed, excluded map[string]bool, limit int) ([]Hit, error) {
	dir, rules, err := openVault(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if rules.Lint.Enforce {
		return s.grepAccepted(ctx, m, allowed, excluded, limit)
	}
	group, ctx := errgroup.WithContext(ctx)
	workers := min(8, runtime.GOMAXPROCS(0))
	jobs := make(chan string)
	var mu sync.Mutex
	best := make([]Hit, 0, limit)
	// WalkDir is depth first, not globally path ordered (a/b.md vs a.md).
	// Prune only paths that cannot precede the worst confirmed hit.
	ignore := func(p string) bool {
		mu.Lock()
		full := len(best) == limit && p >= best[limit-1].Path
		mu.Unlock()
		return full || rules.IsIgnored(p)
	}
	group.Go(func() error {
		defer close(jobs)
		submit := func(p string) error {
			if excluded[p] {
				return nil
			}
			select {
			case jobs <- p:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if allowed == nil {
			return walkMarkdown(ctx, dir, ignore, submit)
		}
		for _, p := range slices.Sorted(maps.Keys(allowed)) {
			if !ignore(p) {
				if err := submit(p); err != nil {
					return err
				}
			}
		}
		return ctx.Err()
	})
	for range workers {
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
