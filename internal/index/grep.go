package index

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
	"unsafe"
)

type textMatcher struct {
	literal []byte
	re      *regexp.Regexp
}
type grepFile struct {
	path, name, title, content string
	fileVersion
	seen  uint64
	valid bool
}
type grepDir struct {
	rel, absPath string
	files        map[string]*grepFile
	seen         uint64
}
type grepVault struct {
	mu                  sync.Mutex
	absRoot, schemaHash string
	gen                 uint64
	dirs                map[string]*grepDir
	ordered             []*grepFile
	trigrams            map[uint32][]uint32
	dirtyIndex          bool
}

func asciiLower(b byte) byte          { return iff(b >= 'A' && b <= 'Z', b+32, b) }
func joinRel(dir, name string) string { return iff(dir == "", name, dir+"/"+name) }
func isMarkdownBytes(nb []byte) bool {
	return len(nb) > 3 && nb[len(nb)-3] == '.' && asciiLower(nb[len(nb)-2]) == 'm' && asciiLower(nb[len(nb)-1]) == 'd'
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
func (m textMatcher) matchRow(row string) (string, bool) {
	at := strings.Index(row, string(m.literal))
	if at >= 0 && m.re != nil {
		loc := m.re.FindStringIndex(row)
		if loc == nil {
			return "", false
		}
		at = loc[0]
	}
	if at < 0 {
		return "", false
	}
	start := max(0, at-100)
	for start < at && !utf8.RuneStart(row[start]) {
		start++
	}
	return shortSnippet(row[start:min(len(row), start+768)]), true
}
func (m textMatcher) find(ctx context.Context, r io.Reader) (int, string, error) {
	raw, err := io.ReadAll(r)
	if err != nil || !validForGrep(raw) {
		return 0, "", err
	}
	return m.findValid(ctx, string(raw))
}
func (m textMatcher) findValid(ctx context.Context, content string) (int, string, error) {
	if len(m.literal) > 0 && !strings.Contains(content, string(m.literal)) {
		return 0, "", ctx.Err()
	}
	for n, rem := 1, content; len(rem) > 0; n++ {
		if n&63 == 0 && ctx.Err() != nil {
			return 0, "", ctx.Err()
		}
		row, rest, _ := strings.Cut(rem, "\n")
		if snip, ok := m.matchRow(strings.TrimSuffix(row, "\r")); ok {
			return n, snip, nil
		}
		rem = rest
	}
	return 0, "", ctx.Err()
}
func validForGrep(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	for rem := raw; len(rem) > 0; {
		nl := bytes.IndexByte(rem, '\n')
		if nl < 0 || nl > 1<<20 {
			return nl < 0 && len(rem) <= 1<<20
		}
		rem = rem[nl+1:]
	}
	return true
}
func appendByteTrigrams(dst []uint32, s string) []uint32 {
	for i := 2; i < len(s); i++ {
		dst = append(dst, uint32(asciiLower(s[i-2]))<<16|uint32(asciiLower(s[i-1]))<<8|uint32(asciiLower(s[i])))
	}
	return dst
}
func (s *Store) getGrepVault(absRoot string) *grepVault {
	s.grepMu.Lock()
	defer s.grepMu.Unlock()
	if s.greps == nil {
		s.greps = map[string]*grepVault{}
	}
	if s.greps[absRoot] == nil {
		s.greps[absRoot] = &grepVault{absRoot: absRoot, dirs: map[string]*grepDir{}}
	}
	return s.greps[absRoot]
}
func (gv *grepVault) ensureDir(rel string) *grepDir {
	if gv.dirs[rel] == nil {
		gv.dirs[rel] = &grepDir{rel: rel, absPath: iff(rel == "", gv.absRoot, filepath.Join(gv.absRoot, filepath.FromSlash(rel))), files: map[string]*grepFile{}}
	}
	return gv.dirs[rel]
}
func newGrepFile(rel, name string, v fileVersion, raw []byte) *grepFile {
	valid := validForGrep(raw)
	return &grepFile{path: rel, name: name, title: stem(name), content: iff(valid, string(raw), ""), fileVersion: v, valid: valid}
}
func (s *Store) seedGrepVault(root string, rules *Schema, dirs []string, files []scannedFile) {
	abs, _, _, err := openVaultFast(root)
	if err != nil {
		return
	}
	gv := s.getGrepVault(abs)
	gv.mu.Lock()
	defer gv.mu.Unlock()
	gv.schemaHash, gv.dirs = rules.digest, make(map[string]*grepDir, len(dirs)+1)
	gv.ensureDir("")
	for _, d := range dirs {
		gv.ensureDir(d)
	}
	for _, sf := range files {
		if sf.raw != nil {
			gd, gf := gv.ensureDir(iff(path.Dir(sf.path) == ".", "", path.Dir(sf.path))), newGrepFile(sf.path, path.Base(sf.path), sf.fileVersion, sf.raw)
			gd.files[gf.name] = gf
		}
	}
	gv.rebuildTrigrams()
}
func (gd *grepDir) loadOrKeep(name, rel string, v fileVersion) (*grepFile, bool, error) {
	cur := gd.files[name]
	if cur != nil && cur.fileVersion.matches(v) {
		return cur, false, nil
	}
	raw, err := os.ReadFile(filepath.Join(gd.absPath, name))
	if errors.Is(err, fs.ErrNotExist) {
		_, had := gd.files[name]
		delete(gd.files, name)
		return nil, had, nil
	}
	if err != nil {
		return nil, false, err
	}
	if cur != nil && cur.valid && cur.content == string(raw) {
		cur.fileVersion = v
		return cur, false, nil
	}
	gf := newGrepFile(rel, name, v, raw)
	gd.files[name] = gf
	return gf, true, nil
}
func (f *grepFile) trigrams(buf []uint32) []uint32 {
	buf = appendByteTrigrams(buf[:0], f.content)
	slices.Sort(buf)
	return slices.Compact(buf)
}

func (gv *grepVault) rebuildTrigrams() {
	prev := gv.ordered
	ordered := make([]*grepFile, 0, len(prev))
	for _, gd := range gv.dirs {
		for _, gf := range gd.files {
			ordered = append(ordered, gf)
		}
	}
	slices.SortFunc(ordered, func(a, b *grepFile) int { return strings.Compare(a.path, b.path) })
	gv.ordered, gv.dirtyIndex = ordered, false
	stable := len(prev) == len(ordered) && gv.trigrams != nil
	var changed []int
	if stable {
		for i, file := range ordered {
			if prev[i] == file {
				continue
			}
			if file.path != prev[i].path || len(changed) >= 32 {
				stable = false
				break
			}
			changed = append(changed, i)
		}
	}
	if stable {
		var before, after []uint32
		for _, j := range changed {
			before = prev[j].trigrams(before)
			after = ordered[j].trigrams(after)
			updatePostings(gv.trigrams, uint32(j), before, after, false)
		}
		return
	}
	idx, buf := make(map[uint32][]uint32, min(65536, len(ordered)*32)), []uint32(nil)
	for i, f := range ordered {
		buf = f.trigrams(buf)
		for _, t := range buf {
			idx[t] = append(idx[t], uint32(i))
		}
	}
	gv.trigrams = idx
}

// Start at the root even if the last search stopped at its result limit.
// Only descend into directories observed during this scan.
func (gv *grepVault) refreshAll(ctx context.Context, rules *Schema, rootEntries []fastDirent) (err error) {
	if gv.schemaHash != rules.digest {
		gv.schemaHash, gv.dirs, gv.dirtyIndex = rules.digest, map[string]*grepDir{}, true
	}
	// Entries may have changed before an error interrupted the walk.
	defer func() {
		if err != nil {
			gv.dirtyIndex = true
		}
	}()
	gv.gen++
	gen, rootFD := gv.gen, openRootFD(gv.absRoot)
	defer closeRootFD(rootFD)
	type scanResult struct {
		subdirs []string
		changed bool
		err     error
	}
	batch := []*grepDir{gv.ensureDir("")}
	for len(batch) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		results := make([]scanResult, len(batch))
		runGrepParallel(len(batch), func(i int) {
			gd, res := batch[i], &results[i]
			seen := 0
			handle := func(nb []byte, v fileVersion, kind uint8) {
				if res.err != nil {
					return
				}
				if kind == 2 {
					if string(nb) == ".wuwei" {
						return
					}
					child := joinRel(gd.rel, string(nb))
					if !rules.IsIgnored(child) {
						res.subdirs = append(res.subdirs, child)
					}
					return
				}
				if kind != 1 || !isMarkdownBytes(nb) {
					return
				}
				gf := gd.files[string(nb)]
				if gf == nil || !gf.fileVersion.matches(v) {
					name := string(nb)
					rel := joinRel(gd.rel, name)
					if gf == nil && rules.IsIgnored(rel) {
						return
					}
					var changed bool
					gf, changed, res.err = gd.loadOrKeep(name, rel, v)
					res.changed = res.changed || changed
				}
				if gf != nil {
					gf.seen = gen
					seen++
				}
			}
			if gd.rel == "" && rootEntries != nil {
				for _, e := range rootEntries {
					handle(unsafe.Slice(unsafe.StringData(e.name), len(e.name)), e.fileVersion, e.kind)
				}
			} else {
				rel := gd.absPath
				if rootFD >= 0 && gd.rel != "" {
					rel = gd.rel
				}
				if err := scanDirFastAt(rootFD, rel, gd.absPath, handle); err != nil {
					if !errors.Is(err, fs.ErrNotExist) {
						res.err = err
					}
					return
				}
			}
			if res.err != nil {
				return
			}
			gd.seen = gen
			if seen != len(gd.files) {
				for name, gf := range gd.files {
					if gf.seen != gen {
						delete(gd.files, name)
						res.changed = true
					}
				}
			}
		})
		var next []*grepDir
		for _, res := range results {
			if res.err != nil {
				return res.err
			}
			gv.dirtyIndex = gv.dirtyIndex || res.changed
			for _, rel := range res.subdirs {
				next = append(next, gv.ensureDir(rel))
			}
		}
		batch = next
	}
	for rel, gd := range gv.dirs {
		if gd.seen != gen {
			gv.dirtyIndex = gv.dirtyIndex || len(gd.files) > 0
			delete(gv.dirs, rel)
		}
	}
	if gv.dirtyIndex {
		gv.rebuildTrigrams()
	}
	return nil
}
func (gv *grepVault) grepEarlyCutoff(ctx context.Context, rules *Schema, rootEntries []fastDirent, m textMatcher, excluded map[string]bool, limit int) ([]Hit, error) {
	if gv.schemaHash != rules.digest {
		gv.schemaHash, gv.dirs, gv.dirtyIndex = rules.digest, map[string]*grepDir{}, true
	}
	best, scratch := make([]Hit, 0, limit), []fastDirent(nil)
	cutoff := func(p string) bool { return len(best) == limit && p >= best[limit-1].Path }
	var walk func(string, []fastDirent) error
	walk = func(relDir string, entries []fastDirent) (err error) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		gd := gv.ensureDir(relDir)
		if entries == nil {
			if entries, err = readDirFast(gd.absPath, scratch); err != nil {
				return iff(errors.Is(err, fs.ErrNotExist), nil, err)
			}
		}
		var subs []string
		for _, e := range entries {
			rel := joinRel(relDir, e.name)
			if e.kind == 2 && e.name != ".wuwei" && !cutoff(rel+"/") && !rules.IsIgnored(rel) {
				subs = append(subs, rel)
			} else if e.kind == 1 && markdownPath(e.name) && !excluded[rel] && !cutoff(rel) && !rules.IsIgnored(rel) {
				gf, chg, err := gd.loadOrKeep(e.name, rel, e.fileVersion)
				gv.dirtyIndex = gv.dirtyIndex || chg
				if err != nil {
					return err
				}
				if gf != nil && gf.valid {
					if line, snip, err := m.findValid(ctx, gf.content); err != nil {
						return err
					} else if line > 0 {
						if pos, _ := slices.BinarySearchFunc(best, gf.path, func(h Hit, p string) int { return strings.Compare(h.Path, p) }); pos < limit {
							best = slices.Insert(best[:min(len(best), limit-1)], pos, Hit{Path: gf.path, Title: gf.title, Snippet: snip, Line: line})
						}
					}
				}
			}
		}
		scratch = entries[:0]
		for _, sub := range subs {
			if !cutoff(sub + "/") {
				if err := walk(sub, nil); err != nil {
					return err
				}
			}
		}
		return nil
	}
	err := walk("", rootEntries)
	return best, err
}
func (s *Store) grep(ctx context.Context, g *graphSnap, root string, m textMatcher, allowed, excluded map[string]bool, limit int) ([]Hit, error) {
	absRoot, rules, rootEntries, err := openVaultFast(root)
	if err != nil {
		return nil, err
	}
	var hits []Hit
	addHit := func(p, title, content string) (bool, error) {
		line, snip, err := m.findValid(ctx, content)
		if err == nil && line > 0 {
			hits = append(hits, Hit{Path: p, Title: title, Snippet: snip, Line: line})
		}
		return err != nil || len(hits) == limit, err
	}
	if rules.Lint.Enforce {
		for i := range g.docs {
			if d := &g.docs[i]; !excluded[d.Path] && (allowed == nil || allowed[d.Path]) {
				if stop, err := addHit(d.Path, d.Title, d.content); stop {
					return hits, cmp.Or(err, ctx.Err())
				}
			}
		}
		return hits, ctx.Err()
	}
	if allowed != nil {
		dir, err := os.OpenRoot(absRoot)
		if err != nil {
			return nil, err
		}
		defer dir.Close()
		for _, p := range slices.Sorted(maps.Keys(allowed)) {
			if !excluded[p] && allowed[p] && !rules.IsIgnored(p) {
				if ok, err := regularNote(dir, p); err != nil {
					return nil, err
				} else if ok {
					raw, err := dir.ReadFile(filepath.FromSlash(p))
					if err != nil && !errors.Is(err, fs.ErrNotExist) {
						return nil, err
					}
					if err == nil && validForGrep(raw) {
						if stop, err := addHit(p, stem(path.Base(p)), string(raw)); stop {
							return hits, cmp.Or(err, ctx.Err())
						}
					}
				}
			}
		}
		return hits, ctx.Err()
	}
	gv := s.getGrepVault(absRoot)
	gv.mu.Lock()
	defer gv.mu.Unlock()
	qTris := appendByteTrigrams(make([]uint32, 0, 32), string(m.literal))
	slices.Sort(qTris)
	qTris, minLen := slices.Compact(qTris), len(gv.ordered)
	for _, t := range qTris {
		minLen = min(minLen, len(gv.trigrams[t]))
	}
	if len(qTris) == 0 || (!gv.dirtyIndex && len(gv.ordered) >= 256 && minLen >= len(gv.ordered)/4) {
		return gv.grepEarlyCutoff(ctx, rules, rootEntries, m, excluded, limit)
	}
	if err := gv.refreshAll(ctx, rules, rootEntries); err != nil {
		return nil, err
	}
	var lists [][]uint32
	for _, t := range qTris {
		if len(gv.trigrams[t]) == 0 {
			return []Hit{}, ctx.Err()
		}
		if len(gv.trigrams[t]) < len(gv.ordered) {
			lists = append(lists, gv.trigrams[t])
		}
	}
	var checkErr error
	check := func(id uint32, _ bool) bool {
		if gf := gv.ordered[id]; gf.valid && !excluded[gf.path] && !rules.IsIgnored(gf.path) {
			stop, err := addHit(gf.path, gf.title, gf.content)
			checkErr = err
			return !stop
		}
		return true
	}
	if len(lists) == 0 {
		for i := range gv.ordered {
			if !check(uint32(i), false) {
				break
			}
		}
	} else {
		intersectPostings(lists, check)
	}
	return hits, cmp.Or(checkErr, ctx.Err())
}
