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
	destructive := true
	mcp.AddTool(server, &mcp.Tool{
		Name: "edit_note", Description: "Replace an existing note with UTF-8 Markdown if its live hash matches expected_hash.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true, OpenWorldHint: &local},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req index.EditRequest) (*mcp.CallToolResult, index.EditResult, error) {
		if err := a.awaitIndex(ctx); err != nil {
			return nil, index.EditResult{}, err
		}
		result, err := a.saveNote(ctx, req)
		var conflict *index.EditConflict
		if errors.As(err, &conflict) {
			reply := editConflictResponse{Error: conflict.Error(), EditConflict: conflict}
			body, err := json.Marshal(reply)
			if err != nil {
				return nil, index.EditResult{}, err
			}
			return &mcp.CallToolResult{
				IsError: true, StructuredContent: reply, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}},
			}, index.EditResult{}, nil
		}
		return nil, result, err
	})
	return server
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
