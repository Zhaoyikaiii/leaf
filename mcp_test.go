package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"leaf.local/app/internal/index"
)

func TestMCPStdioChild(t *testing.T) {
	if os.Getenv("LEAF_TEST_MCP_CHILD") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			if err := run(os.Args[i+1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	os.Exit(2)
}

func TestMCPStdioTools(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) { testMCPStdioTools(t, version) })
	}
}

func testMCPStdioTools(t *testing.T, version string) {
	root, data := t.TempDir(), t.TempDir()
	writeLibraryFile(t, root, "a.md", "# Ocean\n\n[[B]]\nWhales swim in the ocean.")
	writeLibraryFile(t, root, "b.md", "# B")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMCPStdioChild$", "--", "mcp", "-root", root, "-data", data, "-model", filepath.Join(data, "absent"))
	cmd.Env = append(os.Environ(), "LEAF_TEST_MCP_CHILD=1")
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "leaf-tests", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"archive_note", "create_note", "diagnose_vault", "edit_note", "inspect_graph", "pack_context", "query_vault", "read_note"}) {
		t.Fatal(names)
	}
	call := func(name string, args any, wantError bool, out any) {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError != wantError {
			details, _ := json.Marshal(res.Content)
			t.Fatalf("%s: isError=%v: %s", name, res.IsError, details)
		}
		if out == nil {
			return
		}
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: %s: %v", name, raw, err)
		}
	}
	var query index.QueryResult
	call("query_vault", map[string]any{"q": "whales", "mode": "keyword"}, false, &query)
	if len(query.Items) != 1 || query.Items[0].Path != "a.md" {
		t.Fatal(query)
	}
	var packed index.PackedContext
	call("pack_context", map[string]any{"query": map[string]any{"q": "whales", "mode": "keyword"}, "max_chars": 500}, false, &packed)
	if packed.Characters > 500 || !strings.Contains(packed.Context, "Whales") || !strings.Contains(packed.Context, "a.md → b.md") {
		t.Fatal(packed)
	}
	var graph index.Graph
	call("inspect_graph", map[string]any{"center": "a.md", "hops": 1}, false, &graph)
	if len(graph.Nodes) != 2 || len(graph.Edges) != 1 {
		t.Fatal(graph)
	}
	call("inspect_graph", map[string]any{"center": "a.md", "exclude_relations": []string{"links_to"}}, false, &graph)
	if len(graph.Nodes) != 1 || len(graph.Edges) != 0 {
		t.Fatal(graph)
	}
	call("query_vault", map[string]any{"mode": "graph_only", "scope": map[string]any{
		"anchors": []string{"a.md"}, "direction": "neighbors", "include_hierarchies": []string{"moc_outline"},
	}}, false, &query)
	if len(query.Items) != 0 {
		t.Fatal(query)
	}
	var note index.Note
	call("read_note", noteInput{Path: "a.md"}, false, &note)
	if note.Title != "Ocean" || note.ContentHash == "" {
		t.Fatal(note)
	}
	content := "# Revised\nObservation."
	edit := index.EditRequest{Path: note.Path, ExpectedHash: note.ContentHash, Content: &content}
	var saved index.EditResult
	call("edit_note", edit, false, &saved)
	if !saved.Updated || saved.ContentHash == note.ContentHash {
		t.Fatal(saved)
	}
	var conflict index.EditConflict
	call("edit_note", edit, true, &conflict)
	if conflict.CurrentContent != content || conflict.ContentHash != saved.ContentHash {
		t.Fatal(conflict)
	}
	call("read_note", noteInput{Path: "a.md"}, false, &note)
	if note.Content != content || note.ContentHash != saved.ContentHash {
		t.Fatal(note)
	}
	body := "# 草稿\n\n待处理"
	var created index.EditResult
	call("create_note", index.CreateRequest{Path: "inbox/draft.md", Content: &body}, false, &created)
	call("create_note", index.CreateRequest{Path: "inbox/draft.md", Content: &body}, true, nil)
	old, replacement := "待处理", "已完成"
	patch := index.EditRequest{Path: created.Path, ExpectedHash: created.ContentHash, OldText: &old, NewText: &replacement}
	call("edit_note", patch, false, &saved)
	var stale index.HashConflict
	call("edit_note", patch, true, &stale)
	if stale.ContentHash != saved.ContentHash {
		t.Fatal(stale)
	}
	var archived index.ArchiveResult
	call("archive_note", index.ArchiveRequest{Path: saved.Path, Destination: "archive/draft.md", ExpectedHash: saved.ContentHash}, false, &archived)
	call("read_note", noteInput{Path: archived.Path}, false, &note)
	if note.Content != "# 草稿\n\n已完成" || note.ContentHash != archived.ContentHash {
		t.Fatal(note)
	}
	call("read_note", noteInput{Path: archived.SourcePath}, true, nil)
	var diagnosis index.Diagnosis
	call("diagnose_vault", map[string]any{"limit": 1}, false, &diagnosis)
	if diagnosis.IsolatedNotes.Total != 3 || len(diagnosis.IsolatedNotes.Items) != 1 {
		t.Fatal(diagnosis)
	}
}
