package wuwei

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"wuwei.local/app/internal/index"
)

func TestMCPBatchEditAndDiagnosticSubscription(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	h := testLibrary(t, map[string]string{
		"schema.yaml": "lint: {enforce: true}\n",
		"Plan.md":     "# Plan\n\n## Scope\n",
		"Reader.md":   "# Reader\n\nSee [[Plan#Scope]].\n",
	}, "", false)
	a := h.current
	root := a.root
	if err := a.awaitIndex(ctx); err != nil {
		t.Fatal(err)
	}

	updates := make(chan string, 8)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := newMCPServer(a).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "diag-test", Version: "1"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) {
			select {
			case updates <- req.Params.URI:
			default:
			}
		},
	})
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	// 1. Read wuwei://diagnostics resource when vault is clean
	res, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: diagnosticsResourceURI})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Contents) != 1 {
		t.Fatalf("expected 1 resource content, got %+v", res.Contents)
	}
	var diag DiagnosticsEvent
	if err := json.Unmarshal([]byte(res.Contents[0].Text), &diag); err != nil {
		t.Fatal(err)
	}
	if len(diag.Issues) != 0 {
		t.Fatalf("expected clean diagnostics, got %+v", diag.Issues)
	}

	// 2. Call batch_edit via MCP to atomically rename heading & update reference
	call := func(name string, args any, out any) {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.IsError {
			t.Fatalf("%s returned error: %+v", name, r.Content)
		}
		if out != nil {
			raw, _ := json.Marshal(r.StructuredContent)
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatalf("%s unmarshal: %v", name, err)
			}
		}
	}
	var planNote, readerNote indexedNote
	call("read_note", noteInput{Path: "Plan.md"}, &planNote)
	call("read_note", noteInput{Path: "Reader.md"}, &readerNote)

	oldScope, newBoundaries := "## Scope", "## Boundaries"
	oldRef, newRef := "[[Plan#Scope]]", "[[Plan#Boundaries]]"
	var batchRes index.BatchEditResult
	call("batch_edit", index.BatchEditRequest{
		Operations: []index.BatchEditOp{
			{Action: "edit", Path: "Plan.md", ExpectedHash: planNote.ContentHash, OldText: &oldScope, NewText: &newBoundaries},
			{Action: "edit", Path: "Reader.md", ExpectedHash: readerNote.ContentHash, OldText: &oldRef, NewText: &newRef},
		},
	}, &batchRes)
	if len(batchRes.Results) != 2 || !batchRes.Results[0].Updated || !batchRes.Results[1].Updated {
		t.Fatalf("unexpected batch_edit result: %+v", batchRes)
	}
	if err := a.awaitIndex(ctx); err != nil {
		t.Fatal(err)
	}

	// 3. Subscribe to wuwei://diagnostics and simulate an external edit that introduces a broken link
	if err := session.Subscribe(ctx, &mcp.SubscribeParams{URI: diagnosticsResourceURI}); err != nil {
		t.Fatal(err)
	}
	writeLibraryFile(t, root, "Reader.md", "# Reader\n\nSee [[Plan#MissingHeading]].\n")
	a.scheduleIndex([]string{"Reader.md"})

	select {
	case uri := <-updates:
		if uri != diagnosticsResourceURI {
			t.Fatalf("unexpected updated URI: %q", uri)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for MCP diagnostics update notification")
	}

	// 4. Read wuwei://diagnostics/Reader.md to inspect the structured issue
	noteRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: diagnosticsResourceURI + "/Reader.md"})
	if err != nil {
		t.Fatal(err)
	}
	var noteDiag DiagnosticsEvent
	if err := json.Unmarshal([]byte(noteRes.Contents[0].Text), &noteDiag); err != nil {
		t.Fatal(err)
	}
	if len(noteDiag.Issues) != 1 || noteDiag.Issues[0].Code != "fragment" || noteDiag.Issues[0].Actual != "MissingHeading" {
		t.Fatalf("unexpected note diagnostics: %+v", noteDiag)
	}
}
