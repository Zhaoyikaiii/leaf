package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"leaf.local/app/internal/index"
)

func serveMCP(ctx context.Context, a *application) error {
	err := newMCPServer(a).Run(ctx, &mcp.StdioTransport{})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

type noteInput struct {
	Path string `json:"path" jsonschema:"Vault-relative Markdown path"`
}

type graphInput struct {
	Center string `json:"center" jsonschema:"Vault-relative path of the center note"`
	Hops   *int   `json:"hops,omitempty" jsonschema:"Number of graph hops, 0 to 6 (default 2)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum number of nodes, 1 to 5000 (default 500)"`
	index.EdgeFilter
}

func newMCPServer(a *application) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "leaf", Version: "0.1.0"}, nil)
	local := false
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local}
	mcp.AddTool(server, &mcp.Tool{
		Name: "query_vault", Description: "Search the vault by text, vector similarity, or graph scope.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req index.QueryRequest) (*mcp.CallToolResult, index.QueryResult, error) {
		if err := a.awaitIndex(ctx); err != nil {
			return nil, index.QueryResult{}, err
		}
		result, err := a.store.Query(ctx, a.root, req, a.vectors)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "read_note", Description: "Read an indexed note and its content_hash for guarded edits.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req noteInput) (*mcp.CallToolResult, index.Note, error) {
		if err := a.awaitIndex(ctx); err != nil {
			return nil, index.Note{}, err
		}
		note, err := a.store.Note(ctx, req.Path)
		return nil, note, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "inspect_graph", Description: "Return a bounded subgraph around a note.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req graphInput) (*mcp.CallToolResult, index.Graph, error) {
		hops, limit := 2, req.Limit
		if req.Hops != nil {
			hops = *req.Hops
		}
		if limit == 0 {
			limit = 500
		}
		if req.Center == "" || hops < 0 || hops > 6 || limit < 1 || limit > 5000 {
			return nil, index.Graph{}, errors.New("center is required, hops must be 0–6 and limit 1–5000")
		}
		if err := a.awaitIndex(ctx); err != nil {
			return nil, index.Graph{}, err
		}
		graph, err := a.store.InspectGraph(ctx, index.GraphRequest{Center: req.Center, Hops: hops, Limit: limit, EdgeFilter: req.EdgeFilter})
		return nil, graph, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "pack_context", Description: "Pack ranked notes, hierarchy and link evidence within a Unicode character budget.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req index.ContextRequest) (*mcp.CallToolResult, index.PackedContext, error) {
		if err := a.awaitIndex(ctx); err != nil {
			return nil, index.PackedContext{}, err
		}
		result, err := a.store.PackContext(ctx, a.root, req, a.vectors)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "diagnose_vault", Description: "Report link problems, hierarchy cycles, isolated notes and references to superseded notes.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req index.DiagnoseRequest) (*mcp.CallToolResult, index.Diagnosis, error) {
		if err := a.awaitIndex(ctx); err != nil {
			return nil, index.Diagnosis{}, err
		}
		result, err := a.store.DiagnoseVault(ctx, req)
		return nil, result, err
	})
	destructive := true
	mutation := &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true, OpenWorldHint: &local}
	mcp.AddTool(server, &mcp.Tool{
		Name: "create_note", Description: "Create a UTF-8 Markdown note at an unused vault path.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &local, IdempotentHint: true, OpenWorldHint: &local},
	}, mcpNoteMutation(a, (*application).createNote, false))
	mcp.AddTool(server, &mcp.Tool{
		Name: "edit_note", Description: "Edit an existing note with content or a unique old_text/new_text patch guarded by expected_hash.",
		Annotations: mutation,
	}, mcpNoteMutation(a, (*application).saveNote, true))
	mcp.AddTool(server, &mcp.Tool{
		Name: "archive_note", Description: "Move a note to an unused destination inside the vault if expected_hash matches.",
		Annotations: mutation,
	}, mcpNoteMutation(a, (*application).archiveNote, true))
	return server
}

func mcpNoteMutation[Req, Res any](a *application, write func(*application, context.Context, Req) (Res, error), waitForIndex bool) func(context.Context, *mcp.CallToolRequest, Req) (*mcp.CallToolResult, Res, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, req Req) (*mcp.CallToolResult, Res, error) {
		var zero Res
		if waitForIndex {
			if err := a.awaitIndex(ctx); err != nil {
				return nil, zero, err
			}
		}
		result, err := write(a, ctx, req)
		if reply, ok := noteConflict(err); ok {
			body, err := json.Marshal(reply)
			if err != nil {
				return nil, zero, err
			}
			return &mcp.CallToolResult{
				IsError: true, StructuredContent: reply, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}},
			}, zero, nil
		}
		return nil, result, err
	}
}

func (a *application) awaitIndex(ctx context.Context) error {
	a.mu.RLock()
	done := a.indexDone
	a.mu.RUnlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		case <-a.ctx.Done():
			return a.ctx.Err()
		}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.indexErr != "" {
		return errors.New(a.indexErr)
	}
	return ctx.Err()
}
