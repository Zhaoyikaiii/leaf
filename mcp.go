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

type indexedNote struct {
	index.Note
	IndexWarning string `json:"index_warning,omitempty"`
}

type graphInput struct {
	Center string `json:"center" jsonschema:"Vault-relative path of the center note"`
	Hops   *int   `json:"hops,omitempty" jsonschema:"Number of graph hops, 0 to 6 (default 2)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum number of nodes, 1 to 5000 (default 500)"`
	index.EdgeFilter
}

type schemaInput struct {
	Entity    string   `json:"entity,omitempty" jsonschema:"Show match rules for this entity"`
	Relations []string `json:"relations,omitempty" jsonschema:"Show only these relation names"`
}

type schemaResult struct {
	Prompt string `json:"prompt"`
}

func newMCPServer(a *application) *mcp.Server {
	instructions := "Call describe_schema before your first query or write. It reads the current vault contract, including authoring examples. Use lint_vault to preview a draft."
	if summary, err := index.SchemaSummary(a.root); err == nil {
		instructions += "\n\n" + summary
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "leaf", Version: "0.1.0"}, &mcp.ServerOptions{Instructions: instructions})
	local := false
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local}
	mcp.AddTool(server, &mcp.Tool{
		Name: "query_vault", Description: "Search the vault by text, vector similarity, or graph scope. Call describe_schema before your first query. Use include_entities to narrow results and scope.max_depth to bound graph traversal.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req index.QueryRequest) (*mcp.CallToolResult, index.QueryResult, error) {
		if err := a.awaitIndex(ctx); err != nil {
			return nil, index.QueryResult{}, err
		}
		result, err := a.store.Query(ctx, a.root, req, a.vectors)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "read_note", Description: "Read an indexed note and its content_hash for guarded edits. An index_warning marks the last accepted snapshot after lint rejection.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req noteInput) (*mcp.CallToolResult, indexedNote, error) {
		warning, err := a.awaitSnapshot(ctx)
		if err != nil {
			return nil, indexedNote{}, err
		}
		note, err := a.store.Note(ctx, req.Path)
		return nil, indexedNote{Note: note, IndexWarning: warning}, err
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
		Name: "diagnose_vault", Description: "Report link problems, hierarchy cycles, cycles in acyclic relations, isolated notes and references to superseded notes.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req index.DiagnoseRequest) (*mcp.CallToolResult, index.Diagnosis, error) {
		if err := a.awaitIndex(ctx); err != nil {
			return nil, index.Diagnosis{}, err
		}
		result, err := a.store.DiagnoseVault(ctx, a.root, req)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "describe_schema", Description: "Read the vault's entity rules, allowed properties and relation constraints for editing notes.", Annotations: readOnly,
	}, func(_ context.Context, _ *mcp.CallToolRequest, req schemaInput) (*mcp.CallToolResult, schemaResult, error) {
		prompt, err := index.SchemaPrompt(a.root, req.Entity, req.Relations)
		return nil, schemaResult{Prompt: prompt}, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "lint_vault", Description: "Check Markdown on disk or preview a draft without writing it. Returns schema diagnostics with paths and lines.", Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, req index.LintRequest) (*mcp.CallToolResult, lintResult, error) {
		issues, err := index.LintVault(ctx, a.root, req)
		if err != nil {
			return nil, lintResult{}, err
		}
		if issues == nil {
			issues = []index.LintIssue{}
		}
		return nil, lintResult{Issues: issues}, nil
	})
	destructive := true
	mutation := &mcp.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true, OpenWorldHint: &local}
	create := &mcp.ToolAnnotations{DestructiveHint: &local, IdempotentHint: true, OpenWorldHint: &local}
	mcp.AddTool(server, &mcp.Tool{
		Name: "create_note", Description: "Create a UTF-8 Markdown note at an unused vault path. Call describe_schema before your first write. With lint.enforce enabled, lint errors reject the draft before writing.", Annotations: create,
	}, mcpNoteMutation(a, (*application).createNote, false))
	mcp.AddTool(server, &mcp.Tool{
		Name: "scaffold_note", Description: "Validate and create a note using schema.yaml, including entity metadata and protected blocks.", Annotations: create,
	}, mcpNoteMutation(a, (*application).scaffoldNote, false))
	mcp.AddTool(server, &mcp.Tool{
		Name: "edit_note", Description: "Edit an existing note with content or a unique old_text/new_text patch guarded by expected_hash. Call describe_schema before your first write. With lint.enforce enabled, lint errors reject the draft before writing.",
		Annotations: mutation,
	}, mcpNoteMutation(a, (*application).saveNote, true))
	mcp.AddTool(server, &mcp.Tool{
		Name: "archive_note", Description: "Move a note if expected_hash matches. Strict vaults reject moves that would violate lint, including broken wikilinks.",
		Annotations: mutation,
	}, mcpNoteMutation(a, (*application).archiveNote, true))
	return server
}

func mcpNoteMutation[Req, Res any](a *application, write func(*application, context.Context, Req) (Res, error), waitForIndex bool) func(context.Context, *mcp.CallToolRequest, Req) (*mcp.CallToolResult, Res, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, req Req) (*mcp.CallToolResult, Res, error) {
		var zero Res
		if waitForIndex {
			if _, err := a.awaitSnapshot(ctx); err != nil {
				return nil, zero, err
			}
		}
		result, err := write(a, ctx, req)
		reply, conflict := noteConflict(err)
		var lintErr *index.LintError
		if errors.As(err, &lintErr) {
			reply = lintResult{Issues: lintErr.Issues}
		}
		if conflict || lintErr != nil {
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
	warning, err := a.awaitSnapshot(ctx)
	if warning != "" {
		return errors.New(warning)
	}
	return err
}

// Guarded edits can repair a rejected vault using an accepted snapshot.
// Only a lint rejection is recoverable here. Propagate all other failures.
func (a *application) awaitSnapshot(ctx context.Context) (string, error) {
	a.mu.RLock()
	done := a.indexDone
	a.mu.RUnlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return "", ctx.Err()
		case <-a.ctx.Done():
			return "", a.ctx.Err()
		}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.indexErr != "" {
		if a.lintRejected {
			return a.indexErr, nil
		}
		return "", errors.New(a.indexErr)
	}
	return "", ctx.Err()
}
