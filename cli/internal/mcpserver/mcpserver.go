// Package mcpserver exposes one vault and its index through typed MCP tools.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"theforest/cli/internal/config"
	"theforest/cli/internal/kanban"
	"theforest/cli/internal/model"
	"theforest/cli/internal/store"
	"theforest/cli/internal/vaultlock"
	"theforest/cli/internal/workflow"
)

type Server struct {
	vaultRoot string
	cfg       model.VaultConfig
	st        *store.Store
	mu        sync.RWMutex
	snapshot  fileSnapshot
	cfgStat   fileStat
	server    *mcp.Server
}

// Open indexes the working copy before making tools available to clients.
func Open(ctx context.Context, vaultRoot string) (*Server, error) {
	root, err := config.ResolveVaultRoot(vaultRoot)
	if err != nil {
		return nil, err
	}
	ctx, unlock, err := vaultlock.Acquire(ctx, root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	version := "devel"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		version = info.Main.Version
	}
	s := &Server{
		vaultRoot: root, cfg: config.Default(),
		server: mcp.NewServer(&mcp.Implementation{Name: "leaf", Version: version}, nil),
	}
	if err := s.refreshLocked(ctx, false); err != nil {
		if s.st != nil {
			err = errors.Join(err, s.st.Close())
		}
		return nil, err
	}
	s.registerTools()
	return s, nil
}

func (s *Server) MCP() *mcp.Server { return s.server }

// Close waits for active handlers before releasing the index.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Close()
}

// ServeStdio serves a single MCP session until EOF or context cancellation.
func ServeStdio(ctx context.Context, vaultRoot string, orcaHandoffs bool) (err error) {
	s, err := Open(ctx, vaultRoot)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	if orcaHandoffs {
		s.registerOrcaHandoff()
	}
	return s.MCP().Run(ctx, &mcp.StdioTransport{})
}

type configResult struct {
	VaultRoot string            `json:"vault_root"`
	Config    model.VaultConfig `json:"config"`
}

type syncInput struct {
	Pull        bool  `json:"pull,omitempty" jsonschema:"Pull the configured upstream before indexing (default false)."`
	FullRebuild bool  `json:"full_rebuild,omitempty" jsonschema:"Rebuild all indexed notes and links (default false)."`
	SyncKanban  *bool `json:"sync_kanban,omitempty" jsonschema:"Refresh the default board after indexing. Defaults to the vault's auto_kanban setting."`
}

type searchResult struct {
	Notes []model.NoteSummary `json:"notes"`
}

type getNoteInput struct {
	Identifier string `json:"identifier" jsonschema:"Note ID, vault-relative path, or record key."`
	Section    string `json:"section,omitempty" jsonschema:"Return only the Markdown section with this heading."`
}

type graphInput struct {
	Identifier string `json:"identifier" jsonschema:"Note ID, vault-relative path, or record key."`
	Depth      *int   `json:"depth,omitempty" jsonschema:"Traversal depth in hops, from 1 (default) to 3."`
}

type sqlInput struct {
	Query string `json:"query" jsonschema:"One read-only SQLite statement."`
}

type sqlResult struct {
	Rows []map[string]any `json:"rows"`
}

type contextInput struct {
	Identifier string `json:"identifier" jsonschema:"Task, sprint, or kanban ID, vault-relative path, or record key."`
}

// The MCP schemas distinguish optional fields from required fields. The
// workflow inputs have the same underlying types, so conversion is lossless.
type evidenceInput struct {
	TaskID    string   `json:"task_id"`
	ID        string   `json:"id,omitempty" jsonschema:"Optional new evidence ID. Generated when omitted."`
	Title     string   `json:"title"`
	Producer  string   `json:"producer,omitempty"`
	Command   string   `json:"command,omitempty" jsonschema:"Command already executed to produce the evidence."`
	Result    string   `json:"result,omitempty"`
	Summary   string   `json:"summary"`
	Output    string   `json:"output,omitempty"`
	Artifacts []string `json:"artifacts,omitempty"`
}

type handoffInput struct {
	TaskID      string   `json:"task_id"`
	ID          string   `json:"id,omitempty" jsonschema:"Optional new handoff ID. Generated when omitted."`
	Title       string   `json:"title,omitempty"`
	FromAgent   string   `json:"from_agent"`
	ToAgent     string   `json:"to_agent"`
	Completed   []string `json:"completed,omitempty"`
	Blockers    []string `json:"blockers,omitempty"`
	NextSteps   []string `json:"next_steps,omitempty"`
	NextFiles   []string `json:"next_files,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty" jsonschema:"Evidence references. Defaults to evidence linked to this task."`
}

type approvalInput struct {
	TaskID      string   `json:"task_id"`
	Reviewer    string   `json:"reviewer,omitempty"`
	Summary     string   `json:"summary"`
	EvidenceIDs []string `json:"evidence_ids,omitempty" jsonschema:"Existing evidence references. Omit to use the task's linked evidence."`
	Checklist   []string `json:"checklist,omitempty"`
}

type kanbanInput struct {
	Project string `json:"project,omitempty"`
	Sprint  string `json:"sprint,omitempty"`
	Output  string `json:"output,omitempty" jsonschema:"Vault-relative Markdown output path. Defaults to the configured board."`
}

type kanbanApplyInput struct {
	Board string `json:"board" jsonschema:"Vault-relative Markdown board path. An empty string selects the configured board."`
}

func addTool[In, Out any](s *Server, name, description string, readOnly bool, run func(context.Context, In) (Out, error)) {
	tool := &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}}
	mcp.AddTool(s.server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var zero Out
		if readOnly {
			if err := s.ensureFresh(ctx); err != nil {
				return nil, zero, err
			}
			s.mu.RLock()
			defer s.mu.RUnlock()
			out, err := run(ctx, in)
			return nil, out, err
		}
		out, err := withMutation(ctx, s, name, func(ctx context.Context) (Out, error) {
			return run(ctx, in)
		})
		return nil, out, err
	})
}

func withMutation[Out any](ctx context.Context, s *Server, name string, run func(context.Context) (Out, error)) (Out, error) {
	var zero Out
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, unlock, err := vaultlock.Acquire(ctx, s.vaultRoot)
	if err != nil {
		return zero, err
	}
	defer unlock()
	// Explicit sync/apply need their pre-edit index. Other mutations
	// resolve task IDs and render boards from the current file set.
	if err := s.reloadConfig(ctx); err != nil {
		return zero, err
	}
	if name != "vault_sync" && (name != "kanban_apply" || s.snapshot == nil) {
		if err := s.refreshLocked(ctx, name == "request_approval"); err != nil {
			return zero, err
		}
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	ctx, publish := s.trackIndex(ctx, &s.snapshot)
	out, err := run(ctx)
	if err == nil {
		publish()
	} else if errors.Is(err, store.ErrIndexCommitted) {
		s.snapshot = nil // retry unfinished embeddings even when file stats match
	}
	return out, err
}

func (s *Server) writeHandoff(ctx context.Context, in handoffInput) (workflow.MutationResult, error) {
	return workflow.CreateHandoff(ctx, s.vaultRoot, s.cfg, s.st, workflow.CreateHandoffInput(in))
}

func (s *Server) registerTools() {
	addTool(s, "vault_config", "Read the vault root, configured paths, frontmatter field mappings, and sync settings.", true,
		func(context.Context, struct{}) (configResult, error) {
			return configResult{VaultRoot: s.vaultRoot, Config: s.cfg}, nil
		})
	addTool(s, "vault_sync", "Refresh the SQLite index from Markdown, with optional upstream pull, full rebuild, and board refresh. Local embeddings can suggest links between similar notes.", false,
		func(ctx context.Context, in syncInput) (workflow.VaultSyncResult, error) {
			board := s.cfg.Sync.AutoKanban
			if in.SyncKanban != nil {
				board = *in.SyncKanban
			}
			return workflow.SyncVault(ctx, s.vaultRoot, s.cfg, s.st, workflow.SyncOptions{
				Pull: in.Pull, FullRebuild: in.FullRebuild, SyncKanban: board, SuggestLinks: true,
			})
		})
	addTool(s, "search_notes", "Find notes by full text or metadata, with hybrid semantic search when local vectors are available. Set ready_only to find todo tasks whose declared dependencies all resolve to completed tasks. Returns summaries and headings, with a default limit of 20.", true,
		func(ctx context.Context, in model.SearchFilter) (searchResult, error) {
			if in.Kind != "" {
				kind, err := model.ParseNodeKind(string(in.Kind))
				if err != nil {
					return searchResult{}, err
				}
				in.Kind = kind
			}
			notes, err := s.st.ListNotes(ctx, in, s.cfg)
			return searchResult{Notes: notes}, err
		})
	addTool(s, "get_note", "Read a note from the working copy, optionally selecting a single heading and its subsections.", true,
		func(ctx context.Context, in getNoteInput) (workflow.NoteContentResult, error) {
			return workflow.ReadNoteContent(ctx, s.vaultRoot, s.st, in.Identifier, in.Section)
		})
	addTool(s, "query_graph", "Traverse incoming and outgoing links from a note and return their nodes and labeled edges.", true,
		func(ctx context.Context, in graphInput) (model.GraphResult, error) {
			depth := 1
			if in.Depth != nil {
				depth = *in.Depth
			}
			if depth < 1 || depth > 3 {
				return model.GraphResult{}, fmt.Errorf("depth must be between 1 and 3, got %d", depth)
			}
			return s.st.GraphNeighbors(ctx, in.Identifier, depth)
		})
	addTool(s, "query_sql", "Run a single read-only SQL query against the local vault index and return rows keyed by column name.", true,
		func(ctx context.Context, in sqlInput) (sqlResult, error) {
			rows, err := s.st.QueryReadOnly(ctx, in.Query)
			return sqlResult{Rows: rows}, err
		})
	addTool(s, "task_context", "Get the context of a task, sprint, or kanban board, including its project, kanban, sprint, applicable rules, handoffs, evidence, approvals, dependencies, and related notes one hop away. Tasks may also receive semantic recommendations.", true,
		func(ctx context.Context, in contextInput) (workflow.TaskContextBundle, error) {
			return workflow.BuildTaskContext(ctx, s.st, in.Identifier)
		})
	addTool(s, "record_evidence", "Record a task's verification source, command, result, output, and artifacts in a linked evidence note.", false,
		func(ctx context.Context, in evidenceInput) (workflow.MutationResult, error) {
			return workflow.RecordEvidence(ctx, s.vaultRoot, s.cfg, s.st, workflow.RecordEvidenceInput(in))
		})
	addTool(s, "create_handoff", "Write a task handoff with completed work, blockers, next steps, suggested files, and evidence.", false, s.writeHandoff)
	addTool(s, "request_approval", "Submit a task with existing evidence for review. If the vault's auto-approve policy matches, record the approval, advance the task, and return auto_approved.", false,
		func(ctx context.Context, in approvalInput) (workflow.MutationResult, error) {
			return workflow.RequestApproval(ctx, s.vaultRoot, s.cfg, s.st, workflow.RequestApprovalInput(in))
		})
	addTool(s, "kanban_sync", "Render and index the Obsidian Kanban board, optionally filtered by project or sprint.", false,
		func(ctx context.Context, in kanbanInput) (kanban.SyncReport, error) {
			return kanban.Sync(ctx, s.vaultRoot, s.cfg, s.st, in.Project, in.Sprint, in.Output)
		})
	addTool(s, "kanban_apply", "Update task statuses from the board's lanes and refresh the index.", false,
		func(ctx context.Context, in kanbanApplyInput) (kanban.ApplyReport, error) {
			return kanban.ApplyBoard(ctx, s.vaultRoot, s.cfg, s.st, in.Board)
		})
}

// RenderClientConfigs renders independent snippets that retain path spelling
// and pass each argument directly, including paths containing spaces.
func RenderClientConfigs(vaultRoot string, binaryPath string) string {
	type command struct {
		Command string   `toml:"command" json:"command"`
		Args    []string `toml:"args" json:"args"`
	}
	leaf := command{Command: binaryPath, Args: []string{"--vault-root", vaultRoot, "mcp", "serve"}}
	var out strings.Builder
	out.WriteString("Codex (~/.codex/config.toml)\n\n```toml\n[mcp_servers.leaf]\n")
	// These fields contain only strings, and the builder cannot fail to write.
	_ = toml.NewEncoder(&out).Encode(leaf)
	out.WriteString("```\n")
	for _, client := range []struct{ label, key string }{
		{"Claude Code / Antigravity / Cursor", "mcpServers"},
		{"Zed", "context_servers"},
	} {
		data, _ := json.MarshalIndent(map[string]map[string]command{client.key: {"leaf": leaf}}, "", "  ")
		fmt.Fprintf(&out, "\n%s\n\n```json\n%s\n```\n", client.label, data)
	}
	return out.String()
}
