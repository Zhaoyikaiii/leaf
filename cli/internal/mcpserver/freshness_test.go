package mcpserver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"theforest/cli/internal/config"
	"theforest/cli/internal/store"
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

func TestAutoApprovalRefreshWithFailingEmbeddings(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.Embedding.ModelDir = t.TempDir()
	if err := config.Save(root, cfg); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	fake := &testutil.StubEmbedder{ID: "test", Err: errors.New("inference failed"), Vector: func(string) []float32 { return []float32{1} }}
	if err := s.st.SetEmbedder(fake); err != nil {
		t.Fatal(err)
	}
	cfg.Workflow.AutoApprove.Enabled = true
	cfg.Workflow.AutoApprove.AllowedTags = []string{"docs"}
	if err := config.Save(root, cfg); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"task.md":  "---\nkind: task\nid: T\ntags: [docs]\nstatus: todo\n---\n# Review",
		"proof.md": "---\nkind: evidence\nid: E\ntask: T\nresult: passed\n---\n# Checked",
		"other.md": "---\nkind: task\nid: O\nstatus: pending_approval\n---\n# Other",
		"prior.md": "---\nkind: approval\nid: A\ntask: O\ndecision: approved\n---\n# Prior approval",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	server, client := mcp.NewInMemoryTransports()
	ss, err := s.MCP().Connect(t.Context(), server, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), client, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	request := &mcp.CallToolParams{Name: "request_approval", Arguments: map[string]any{"task_id": "T", "summary": "review"}}
	res, err := session.CallTool(t.Context(), request)
	if err != nil || !res.IsError || len(res.Content) == 0 {
		t.Fatalf("approval result: %+v, %v", res, err)
	}
	if msg, ok := res.Content[0].(*mcp.TextContent); !ok || !strings.Contains(msg.Text, store.ErrIndexCommitted.Error()) {
		t.Fatalf("approval did not report the post-commit error: %+v", res.Content)
	}
	for _, id := range []string{"T", "O"} {
		n, err := s.st.GetNote(t.Context(), id)
		if err != nil || n == nil || n.Status == nil || *n.Status != "done" {
			t.Fatalf("approval or reconciliation missing for %s: %+v, %v", id, n, err)
		}
	}
	fake.Err = nil
	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_note", Arguments: map[string]any{"identifier": "T"}})
	if err != nil || res.IsError || len(fake.Texts) == 0 {
		t.Fatalf("read after model recovery did not backfill: %+v, %v, vectors %d", res, err, len(fake.Texts))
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
