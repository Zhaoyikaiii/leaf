package mcpserver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"theforest/cli/internal/config"
	"theforest/cli/internal/testutil"
)

func TestRefreshBoundsRetriesAndRecovers(t *testing.T) {
	root := t.TempDir()
	s, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	name := filepath.Join(root, "editing.md")
	body := "# Editing\n"
	write := func() {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write()
	// Change this single-section file after the index captures its bytes
	// on each pass. Changing its size also works on coarse timestamp clocks.
	edits := 0
	changing := true
	fake := &testutil.StubEmbedder{ID: "test", Vector: func(string) []float32 {
		if changing && edits <= maxRefreshAttempts {
			edits++
			body += "x"
			write()
		}
		return []float32{1}
	}}
	if err := s.st.SetEmbedder(fake); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureFresh(t.Context()); !errors.Is(err, ErrVaultUnstable) || edits != maxRefreshAttempts {
		t.Fatalf("refresh during edits: %v (%d sync attempts)", err, edits)
	}
	changing = false
	if err := s.ensureFresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	n, err := s.st.GetNote(t.Context(), "editing.md")
	if err != nil || n == nil || n.Content != body {
		t.Fatalf("recovered index: %+v, %v; want %q", n, err, body)
	}
}

func BenchmarkScanMarkdownMetadata(b *testing.B) {
	for _, count := range []int{100, 3000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			s := &Server{vaultRoot: b.TempDir(), cfg: config.Default()}
			for i := range count {
				dir := filepath.Join(s.vaultRoot, fmt.Sprint(i/100))
				if i%100 == 0 {
					if err := os.Mkdir(dir, 0o755); err != nil {
						b.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.md", i)), nil, 0o644); err != nil {
					b.Fatal(err)
				}
			}
			for b.Loop() {
				if files, err := s.scan(b.Context()); err != nil || len(files) != count+1 {
					b.Fatalf("scan found %d entries: %v", len(files), err)
				}
			}
		})
	}
}
