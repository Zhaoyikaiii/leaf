package index

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func prepareFullScan(t *testing.T, ctx context.Context, s *Store, root string) (string, *scanPlan) {
	t.Helper()
	abs, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(abs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	plan, err := s.prepareScan(ctx, abs, dir, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	return abs, plan
}

func TestPreparedScanChecksConcurrentFileChangesBeforeWriting(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "Edit.md", "# Indexed edit")
	write(t, root, "Restore.md", "# Indexed restore")
	syncNow(t, s, root)
	initialRevision := s.GraphRevision()
	const staged = "# Prepared edit"
	write(t, root, "Edit.md", staged)
	if err := os.Remove(filepath.Join(root, "Restore.md")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	writer, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	// Taking a second writer while preparing would exhaust the deadline.
	abs, plan := prepareFullScan(t, ctx, s, root)
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := plan.changes["Edit.md"].hash; got != digest([]byte(staged)) {
		t.Fatalf("prepared edit hash = %q", got)
	}
	if removal, ok := plan.changes["Restore.md"]; !ok || removal.hash != "" {
		t.Fatalf("expected staged deletion, got %+v", removal)
	}

	finalEdit, finalRestore := "# Latest edit", "# Latest restore"
	edit, err := s.EditNote(ctx, root, EditRequest{Path: "Edit.md", ExpectedHash: digest([]byte(staged)), Content: &finalEdit})
	if err != nil || !edit.Updated {
		t.Fatal(edit, err)
	}
	if _, err := s.CreateNote(ctx, root, CreateRequest{Path: "Restore.md", Content: &finalRestore}); err != nil {
		t.Fatal(err)
	}
	_, stale, err := s.commitScan(ctx, abs, plan, s.db.BeginTx)
	slices.Sort(stale)
	if err != nil || !slices.Equal(stale, []string{"Edit.md", "Restore.md"}) || s.GraphRevision() != initialRevision {
		t.Fatalf("stale paths = %v, revision = %d, error = %v", stale, s.GraphRevision(), err)
	}
	for name, content := range map[string]string{"Edit.md": "# Indexed edit", "Restore.md": "# Indexed restore"} {
		note, err := s.Note(ctx, name)
		if err != nil || note.Content != content {
			t.Fatalf("%s was committed before validation: %+v, %v", name, note, err)
		}
	}
	result, stale, err := s.commitWithRetry(ctx, abs, plan)
	if err != nil || len(stale) != 0 || result.GraphRevision != initialRevision+1 || !slices.Equal(result.Paths, []string{"Edit.md", "Restore.md"}) {
		t.Fatalf("result = %+v, stale = %v, error = %v", result, stale, err)
	}
	for name, content := range map[string]string{"Edit.md": finalEdit, "Restore.md": finalRestore} {
		note, err := s.Note(ctx, name)
		if err != nil || note.Content != content {
			t.Fatalf("%s index = %+v, error = %v", name, note, err)
		}
	}
}

func TestPreparedScanRejectsNewSharedCacheRevision(t *testing.T) {
	root, database := t.TempDir(), filepath.Join(t.TempDir(), "shared.sqlite")
	first, err := Open(database)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	peer, err := Open(database)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	write(t, root, "Note.md", "# Initially indexed")
	syncNow(t, first, root)
	write(t, root, "Note.md", "# Prepared by first store")
	abs, plan := prepareFullScan(t, t.Context(), first, root)
	write(t, root, "Note.md", "# Committed by peer")
	syncNow(t, peer, root)
	if _, _, err := first.commitScan(t.Context(), abs, plan, first.db.BeginTx); !errors.Is(err, errScanBaselineChanged) {
		t.Fatalf("expected the stale database revision to be rejected: %v", err)
	}
	result, err := first.Reconcile(t.Context(), root, nil)
	if err != nil || !result.ExternalChanges || result.GraphRevision != peer.GraphRevision() {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
	note, err := first.Note(t.Context(), "Note.md")
	if err != nil || note.Title != "Committed by peer" {
		t.Fatal(note, err)
	}
}

func TestPreparedScanRejectsChangedSchema(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "Note.md", "# Initial")
	syncNow(t, s, root)
	write(t, root, "Note.md", "# Updated")
	abs, plan := prepareFullScan(t, t.Context(), s, root)
	write(t, root, schemaFilename, "entities:\n  - entity: example\n    match: {path: Note.md}\n")
	if _, _, err := s.commitScan(t.Context(), abs, plan, s.db.BeginTx); !errors.Is(err, errScanBaselineChanged) {
		t.Fatalf("expected the stale schema to be rejected: %v", err)
	}
	result, err := s.Reconcile(t.Context(), root, []string{"Note.md"})
	if err != nil || !slices.Equal(result.Paths, []string{"Note.md"}) {
		t.Fatal(result, err)
	}
	note, err := s.Note(t.Context(), "Note.md")
	if err != nil || note.Title != "Updated" || note.Entity != "example" {
		t.Fatal(note, err)
	}
}

func TestFullScanRemovesOldDirectorySpelling(t *testing.T) {
	s, root := fixture(t)
	write(t, root, "Folder/Note.md", "# Note")
	syncNow(t, s, root)
	for _, rename := range [][2]string{{"Folder", "intermediate"}, {"intermediate", "folder"}} {
		if err := os.Rename(filepath.Join(root, rename[0]), filepath.Join(root, rename[1])); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Sync(ctx, root); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Note(ctx, "Folder/Note.md"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("obsolete path remained in the index: %v", err)
	}
	if note, err := s.Note(ctx, "folder/Note.md"); err != nil || note.Title != "Note" {
		t.Fatal(note, err)
	}
}
