package leaf

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"leaf.local/app/internal/index"
	"leaf.local/app/internal/mcptools"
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

type relatedNoteInput struct {
	Path         string            `json:"path" jsonschema:"New vault-relative Markdown path"`
	Source       string            `json:"source" jsonschema:"Existing note path from read_note"`
	ExpectedHash string            `json:"expected_hash" jsonschema:"Current content_hash of source from read_note"`
	Relation     string            `json:"relation" jsonschema:"Use links_to for a body link or a declared relation name"`
	Reverse      bool              `json:"reverse" jsonschema:"True links the new note to source without changing source. False appends a link to source."`
	Entity       string            `json:"entity,omitempty" jsonschema:"Entity template for the new note"`
	Properties   map[string]string `json:"properties,omitempty" jsonschema:"Frontmatter values for the new note"`
	Body         string            `json:"body,omitempty" jsonschema:"Markdown to append after the generated heading and template"`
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
	instructions := "Call describe_schema before your first query or write. Leaf binds schema.yaml to each note's Markdown AST (frontmatter properties, headings, nested outline lists, inline relations, wikilinks, and protected blocks). Use scaffold_note for entity notes, create_related_note for linked notes, edit_note/move_note for guarded updates, and lint_vault to validate drafts."
	if summary, err := index.SchemaSummary(a.root); err == nil {
		instructions += "\n\n" + summary
	}
	server := mcp.NewServer(&mcp.Implementation{Name: mcptools.Server, Version: "0.1.0"}, &mcp.ServerOptions{Instructions: instructions})
	read := toolSet{a, server, &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}, nil}
	indexed := read
	indexed.ready = a.awaitIndex
	create := toolSet{a, server, &mcp.ToolAnnotations{DestructiveHint: new(false), IdempotentHint: true, OpenWorldHint: new(false)}, nil}
	edit := toolSet{a, server, &mcp.ToolAnnotations{DestructiveHint: new(true), IdempotentHint: true, OpenWorldHint: new(false)}, func(ctx context.Context) error {
		_, err := a.awaitSnapshot(ctx)
		return err
	}}

	addTool(indexed, "query_vault", "Search by text, vector similarity, graph scope, or a shared view. Call describe_schema with no filters to discover saved view names. Pass view with optional scope, limit and enrich to run one.", query)
	addTool(indexed, "pack_context", "Pack ranked notes, hierarchy and link evidence within a Unicode character budget.", packContext)
	addTool(indexed, "diagnose_vault", "Report link problems, hierarchy cycles, cycles in acyclic relations, isolated notes and references to superseded notes.",
		func(a *application, ctx context.Context, req index.DiagnoseRequest) (index.Diagnosis, error) {
			return a.store.DiagnoseVault(ctx, a.root, req)
		})
	addTool(read, "read_note", "Read an indexed note and its content_hash for guarded edits. An index_warning marks the last accepted snapshot after lint rejection.",
		func(a *application, ctx context.Context, req noteInput) (indexedNote, error) {
			warning, err := a.awaitSnapshot(ctx)
			if err != nil {
				return indexedNote{}, err
			}
			note, err := a.store.Note(ctx, req.Path)
			return indexedNote{Note: note, IndexWarning: warning}, err
		})
	addTool(read, "inspect_graph", "Return a bounded subgraph around a note.",
		func(a *application, ctx context.Context, req graphInput) (index.Graph, error) {
			hops, limit := *cmp.Or(req.Hops, new(2)), cmp.Or(req.Limit, 500)
			if req.Center == "" || hops < 0 || hops > 6 || limit < 1 || limit > 5000 {
				return index.Graph{}, errors.New("center is required, hops must be 0–6 and limit 1–5000")
			}
			if err := a.awaitIndex(ctx); err != nil {
				return index.Graph{}, err
			}
			return a.store.InspectGraph(ctx, index.GraphRequest{Center: req.Center, Hops: hops, Limit: limit, EdgeFilter: req.EdgeFilter})
		})
	addTool(read, "describe_schema", "Read the vault's schema.yaml contract (entities, typed properties, relations, hierarchies, protected blocks, guidelines). With no filters, also list the live folder structure and saved views for query_vault.",
		func(a *application, _ context.Context, req schemaInput) (schemaResult, error) {
			prompt, err := index.SchemaPrompt(a.root, req.Entity, req.Relations)
			return schemaResult{Prompt: prompt}, err
		})
	addTool(read, "lint_vault", "Validate Markdown AST and schema.yaml constraints on disk or preview a draft without writing it. Returns diagnostics with paths and lines.",
		func(a *application, ctx context.Context, req index.LintRequest) (lintResult, error) {
			issues, err := index.LintVault(ctx, a.root, req)
			if issues == nil {
				issues = []index.LintIssue{}
			}
			return lintResult{Issues: issues}, err
		})
	addTool(create, "create_note", "Create a UTF-8 Markdown note at an unused vault path. Call describe_schema before your first write. With lint.enforce enabled, lint errors reject the draft before writing.", writeNote((*index.Store).CreateNote))
	addTool(create, "scaffold_note", "Validate and create a note using schema.yaml, including entity metadata and protected blocks.", writeNote((*index.Store).Scaffold))
	addTool(edit, "create_related_note", "Create a linked note with a guarded source hash. Set reverse=true to leave the source unchanged, or false to update both files together.",
		func(a *application, ctx context.Context, req relatedNoteInput) (index.EditResult, error) {
			if req.Source == "" || req.Relation == "" {
				return index.EditResult{}, index.ErrInvalidEdit
			}
			return createCanvasNote(a, ctx, index.CanvasNoteRequest{
				Path: req.Path, Source: req.Source, ExpectedHash: req.ExpectedHash, Relation: req.Relation,
				Reverse: req.Reverse, Entity: req.Entity, Properties: req.Properties, Body: req.Body,
			})
		})
	addTool(edit, "edit_note", "Edit an existing note with content or a unique old_text/new_text patch guarded by expected_hash. Call describe_schema before your first write. With lint.enforce enabled, lint errors reject the draft before writing.", writeNote((*index.Store).EditNote))
	addTool(edit, "move_note", "Rename or move a note if expected_hash matches, automatically updating wikilinks, relation properties, and relative Markdown links across the vault.", moveNote)
	addTool(edit, "archive_note", "Move a note if expected_hash matches without rewriting incoming links. Strict vaults reject moves that would violate lint, including broken wikilinks.", archiveNote)
	return server
}

type toolSet struct {
	app         *application
	server      *mcp.Server
	annotations *mcp.ToolAnnotations
	ready       func(context.Context) error
}

func addTool[Req, Res any](set toolSet, name, description string, run operation[Req, Res]) {
	tool := &mcp.Tool{Name: name, Description: description, Annotations: set.annotations}
	mcp.AddTool(set.server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, req Req) (*mcp.CallToolResult, Res, error) {
		var zero Res
		if set.ready != nil {
			if err := set.ready(ctx); err != nil {
				return nil, zero, err
			}
		}
		result, err := run(set.app, ctx, req)
		if err == nil || set.annotations.ReadOnlyHint {
			return nil, result, err
		}
		if _, reply := noteProblem(err); reply != nil {
			body, err := json.Marshal(reply)
			if err != nil {
				return nil, zero, err
			}
			return &mcp.CallToolResult{
				IsError: true, StructuredContent: reply, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}},
			}, zero, nil
		}
		return nil, result, err
	})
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
	if a.indexing {
		done := a.indexDone
		a.mu.RUnlock()
		select {
		case <-done:
		case <-ctx.Done():
			return "", ctx.Err()
		case <-a.ctx.Done():
			return "", a.ctx.Err()
		}
		a.mu.RLock()
	}
	defer a.mu.RUnlock()
	if a.indexErr != "" {
		if a.lintRejected {
			return a.indexErr, nil
		}
		return "", errors.New(a.indexErr)
	}
	return "", ctx.Err()
}
