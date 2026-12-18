package index

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"wuwei.local/app/internal/dbsql"
)

// The watcher can coalesce several validated transitions into a single scan.
// Only trust a continuous chain starting at the indexed hash, for this schema.
type checkedWrite struct{ schema, from, to string }

func (s *Store) recordCheckedWrite(rules *Schema, name, from, to string) {
	if !rules.Lint.Enforce {
		return
	}
	s.checkedMu.Lock()
	defer s.checkedMu.Unlock()
	if s.checked == nil {
		s.checked = make(map[string]checkedWrite)
	}
	if prev, ok := s.checked[name]; ok && prev.schema == rules.digest && prev.to == from {
		from = prev.from
	}
	s.checked[name] = checkedWrite{rules.digest, from, to}
	s.checkedVersion++
}

// Compare drafts and live diagnostics to accepted states. A rejected change on
// disk must not become the starting state for an attempted repair.
func (s *Store) transitionBase(ctx context.Context, rules *Schema, notes map[string]parsed) (map[string]parsed, error) {
	if s == nil || !rules.hasTransitions || !rules.Lint.Enforce {
		return nil, nil
	}
	snap, err := s.ensureFresh(ctx)
	if err != nil {
		return nil, err
	}
	s.checkedMu.Lock()
	checked := maps.Clone(s.checked)
	s.checkedMu.Unlock()
	base := make(map[string]parsed)
	for name, n := range notes {
		id, ok := snap.pathToID[name]
		if !ok {
			continue
		}
		raw := snap.docs[id].content
		if raw == n.note.Content {
			continue
		}
		if w, ok := checked[name]; ok && w.schema == rules.digest && w.from == digest([]byte(raw)) && w.to == digest([]byte(n.note.Content)) {
			continue
		}
		base[name] = rules.parseNote(name, []byte(raw), false)
	}
	return base, nil
}

// When disk errors will block a full sync, a draft must also work against
// the accepted files. For example it cannot link to a heading that exists
// only in a rejected external edit.
func (s *Store) checkSnapshotDraft(ctx context.Context, rules *Schema, notes map[string]parsed, modified map[string]bool) ([]LintIssue, error) {
	bound, err := dbsql.New(s.readDB).BoundVault(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if bound.SchemaHash != rules.digest {
		return nil, nil
	}
	snap, err := s.ensureFresh(ctx)
	if err != nil {
		return nil, err
	}
	s.checkedMu.Lock()
	checked := maps.Clone(s.checked)
	s.checkedMu.Unlock()
	candidate := make(map[string]parsed, len(snap.docs)+len(modified))
	for name, n := range notes {
		w, ok := checked[name]
		if modified[name] || (ok && w.schema == rules.digest && w.to == digest([]byte(n.note.Content))) {
			candidate[name] = n
		}
	}
	for i := range snap.docs {
		doc := &snap.docs[i]
		if _, ok := candidate[doc.Path]; ok {
			continue
		}
		if n, ok := notes[doc.Path]; ok && n.note.Content == doc.content {
			candidate[doc.Path] = n
		} else {
			candidate[doc.Path] = rules.parseNote(doc.Path, []byte(doc.content), false)
		}
	}
	issues, err := rules.lintNotes(ctx, candidate)
	if err != nil {
		return nil, err
	}
	var blocked []LintIssue
	for _, issue := range issues {
		if !issue.Warning {
			blocked = append(blocked, issue)
		}
	}
	return blocked, nil
}

// validatedScan runs against the verified SQLite baseline under the writer lock.
// A rejected disk scan may still publish checked edits into the last good snapshot.
// Return the disk diagnostics separately so callers keep reporting rejected files.
func (s *Store) validatedScan(ctx context.Context, tx *sql.Tx, p *scanPlan) (*scanPlan, error) {
	checked := make(map[string]noteChange)
	previous := make(map[string]parsed)
	// The graph normally holds this exact revision. Another Wuwei process may
	// have advanced SQLite, in which case read from the verified transaction.
	snap := s.snap.Load()
	loadPrevious := func(name string) error {
		if _, ok := previous[name]; ok {
			return nil
		}
		var raw []byte
		if id, ok := snap.pathToID[name]; ok && snap.revision == p.baseline.GraphRevision {
			raw = []byte(snap.docs[id].content)
		} else if err := tx.QueryRowContext(ctx, "SELECT content FROM notes WHERE path = ?", name).Scan(&raw); err != nil {
			return err
		}
		previous[name] = p.rules.parseNote(name, raw, false)
		return nil
	}
	for name, ch := range p.changes {
		w, ok := s.checked[name]
		if ok && w.schema == p.schemaHash && w.to == ch.hash {
			checked[name] = ch
			if w.from == ch.previous {
				continue
			}
		}
		if !p.rules.hasTransitions || ch.previous == "" || ch.hash == "" || ch.previous == ch.hash {
			continue
		}
		if err := loadPrevious(name); err != nil {
			return nil, err
		}
	}
	issues := append(p.lintIssues, p.rules.lintTransitions(previous, p.lintNotes)...)
	rejected := lintErrors(issues)
	if rejected == nil {
		return p, nil
	}
	if len(checked) == 0 || p.baseline.Root == "" || p.baseline.SchemaHash != p.schemaHash {
		return nil, rejected
	}
	// Restore every unverified change, including deleted targets. Re-lint the
	// complete candidate graph, since errors may be attributed to another file.
	candidate := maps.Clone(p.lintNotes)
	for name, ch := range p.changes {
		if _, ok := checked[name]; ok {
			continue
		}
		if ch.previous == "" {
			delete(candidate, name)
			continue
		}
		if err := loadPrevious(name); err != nil {
			return nil, err
		}
		candidate[name] = previous[name]
	}
	issues, err := p.rules.lintNotes(ctx, candidate)
	if err != nil {
		return nil, err
	}
	if lintErrors(append(issues, p.rules.lintTransitions(previous, candidate)...)) != nil {
		return nil, rejected
	}
	partial := *p
	partial.changes, partial.lintNotes, partial.lintIssues = checked, candidate, issues
	return &partial, rejected
}
