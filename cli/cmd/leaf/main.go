// Command leaf manages a Markdown vault and its local SQLite index.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"theforest/cli/internal/config"
	"theforest/cli/internal/gitops"
	"theforest/cli/internal/kanban"
	"theforest/cli/internal/mcpserver"
	"theforest/cli/internal/model"
	"theforest/cli/internal/store"
	"theforest/cli/internal/vaultlock"
	"theforest/cli/internal/workflow"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := newRootCommand().ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type options struct {
	vaultRoot  string
	boundVault bool
	json       bool
}

func newRootCommand() *cobra.Command {
	var opts options
	root := &cobra.Command{
		Use:           "leaf",
		Short:         "Manage a Markdown vault, its index, and task workflows",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if !opts.boundVault {
				return nil
			}
			if cmd.Flags().Changed("vault-root") {
				return errors.New("--vault-root and --bound-vault cannot be used together")
			}
			var err error
			opts.vaultRoot, err = readMCPVaultBinding()
			return err
		},
	}
	root.PersistentFlags().StringVar(&opts.vaultRoot, "vault-root", "", "Vault directory (discovered from the working directory by default)")
	root.PersistentFlags().BoolVar(&opts.boundVault, "bound-vault", false, "Use the vault saved by leaf mcp bind")
	root.PersistentFlags().BoolVar(&opts.json, "json", false, "Print compact JSON")
	root.AddCommand(opts.initCommand(), opts.syncCommand(), opts.indexCommand(), opts.listCommand(false),
		opts.readCommand(), opts.graphCommand(), opts.queryCommand(), opts.taskCommand(), opts.kanbanCommand(), opts.mcpCommand())
	return root
}

func (o *options) output(cmd *cobra.Command, value any) error {
	out := cmd.OutOrStdout()
	enc := json.NewEncoder(out)
	if !o.json {
		switch v := value.(type) {
		case model.IndexStats:
			var report strings.Builder
			fmt.Fprintf(&report, "Notes (%d)\n", v.TotalNotes)
			for _, kind := range slices.Sorted(maps.Keys(v.ByKind)) {
				fmt.Fprintf(&report, "  %s\t%d\n", kind, v.ByKind[kind])
			}
			fmt.Fprintf(&report, "Edges (%d)\n", v.TotalEdges)
			for _, relation := range slices.Sorted(maps.Keys(v.ByEdge)) {
				fmt.Fprintf(&report, "  %s\t%d\n", relation, v.ByEdge[relation])
			}
			_, err := io.WriteString(out, report.String())
			return err
		case workflow.TaskContextBundle:
			_, err := io.WriteString(out, formatTaskContext(v))
			return err
		case workflow.NoteContentResult:
			_, err := io.WriteString(out, v.Content)
			return err
		case string:
			_, err := io.WriteString(out, v)
			return err
		}
		enc.SetIndent("", "  ")
	}
	return enc.Encode(value)
}

func formatTaskContext(bundle workflow.TaskContextBundle) string {
	var out strings.Builder
	writeNote := func(n model.NoteSummary) {
		fmt.Fprintf(&out, "  %s %s  %s  (%s)", n.Kind, n.NoteID, n.Title, n.RelPath)
		if n.Status != nil {
			fmt.Fprintf(&out, "  status=%s", *n.Status)
		}
		if n.Decision != nil {
			fmt.Fprintf(&out, "  decision=%s", *n.Decision)
		}
		if n.RuleScope != nil {
			fmt.Fprintf(&out, "  scope=%s", *n.RuleScope)
		}
		out.WriteByte('\n')
	}
	fmt.Fprintln(&out, "Target")
	writeNote(bundle.Target)
	for _, h := range bundle.TargetHeadings {
		fmt.Fprintf(&out, "    %s (line %d)\n", h.Text, h.Line)
	}
	if bundle.Project != nil || bundle.Kanban != nil || bundle.Sprint != nil {
		fmt.Fprintln(&out, "Scope")
		for _, n := range []*model.NoteSummary{bundle.Project, bundle.Kanban, bundle.Sprint} {
			if n != nil {
				writeNote(*n)
			}
		}
	}
	for _, group := range []struct {
		label string
		notes []model.NoteSummary
	}{
		{"Sprints in kanban", bundle.SprintsInKanban}, {"Tasks in sprint", bundle.TasksInSprint},
		{"Rules", bundle.Rules}, {"Dependencies", bundle.Dependencies}, {"Evidence", bundle.Evidence},
		{"Approvals", bundle.Approvals}, {"Handoffs", bundle.Handoffs}, {"Related notes", bundle.RelatedNotes},
	} {
		if len(group.notes) > 0 {
			fmt.Fprintln(&out, group.label)
			for _, n := range group.notes {
				writeNote(n)
			}
		}
	}
	if len(bundle.RecommendedNotes) > 0 {
		fmt.Fprintln(&out, "Recommended notes")
		for _, rec := range bundle.RecommendedNotes {
			writeNote(rec.Note)
			fmt.Fprintf(&out, "    %.3f  %s\n", rec.Score, rec.MatchedHeading)
		}
	}
	if h := bundle.LatestHandoff; h != nil {
		fmt.Fprintln(&out, "Latest handoff")
		writeNote(h.NoteSummary)
		fmt.Fprintln(&out, strings.TrimRight(h.Content, "\r\n"))
	}
	if len(bundle.SuggestedNextFiles) > 0 {
		fmt.Fprintln(&out, "Suggested next files")
		for _, path := range bundle.SuggestedNextFiles {
			fmt.Fprintf(&out, "  %s\n", path)
		}
	}
	return out.String()
}

type vault struct {
	root string
	cfg  model.VaultConfig
	st   *store.Store
}

type indexedAction func(context.Context, vault, []string) (any, error)

func (o *options) indexed(use, short string, args cobra.PositionalArgs, run indexedAction) *cobra.Command {
	return &cobra.Command{
		Use: use, Short: short, Args: args,
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := config.ResolveVaultRoot(o.vaultRoot)
			if err != nil {
				return err
			}
			return o.runIndexed(cmd, root, args, run)
		},
	}
}

// Opening SQLite sets WAL mode and migrates the schema, even for a read
// command. Serialize this initialization before handing the store to callers.
func openIndex(ctx context.Context, root string) (vault, error) {
	ctx, unlock, err := vaultlock.Acquire(ctx, root)
	if err != nil {
		return vault{}, err
	}
	defer unlock()
	cfg, err := config.Load(root)
	if err != nil {
		return vault{}, err
	}
	st, err := store.OpenVault(ctx, root, cfg)
	return vault{root, cfg, st}, err
}

func (o *options) runIndexed(cmd *cobra.Command, root string, args []string, run indexedAction) (err error) {
	v, err := openIndex(cmd.Context(), root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, v.st.Close()) }()
	result, err := run(cmd.Context(), v, args)
	if err != nil {
		return err
	}
	return o.output(cmd, result)
}

func (o *options) initCommand() *cobra.Command {
	var upstream, remote, branch string
	var installHook bool
	cmd := &cobra.Command{
		Use: "init", Short: "Initialize a vault and configure its Git upstream", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := config.ResolveVaultRoot(o.vaultRoot)
			if err != nil && o.vaultRoot == "" {
				// A new vault has no marker for ancestor discovery yet.
				root, err = config.ResolveVaultRoot(".")
			}
			if err != nil {
				return err
			}
			_, unlock, err := vaultlock.Acquire(cmd.Context(), root)
			if err != nil {
				return err
			}
			defer unlock()
			cfg, err := config.Load(root)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("remote") {
				cfg.Sync.Remote = remote
			}
			if cmd.Flags().Changed("branch") {
				cfg.Sync.Branch = branch
			}
			if strings.TrimSpace(cfg.Sync.Branch) == "" || strings.TrimSpace(cfg.Sync.Remote) == "" {
				return errors.New("Git branch and remote names must be nonempty")
			}
			created, err := gitops.EnsureRepo(root, cfg.Sync.Branch)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("upstream") {
				if err := gitops.ConfigureRemote(root, cfg.Sync.Remote, upstream); err != nil {
					return err
				}
			}
			configPath := config.ConfigPath(root)
			if _, err := os.Stat(configPath); os.IsNotExist(err) || cmd.Flags().Changed("remote") || cmd.Flags().Changed("branch") {
				if err := config.Save(root, cfg); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			result := map[string]any{"vault_root": root, "config_path": configPath, "repo_created": created}
			if installHook {
				hook, err := gitops.InstallPostMergeHook(root)
				if err != nil {
					return err
				}
				result["hook_path"] = hook
			}
			return o.output(cmd, result)
		},
	}
	cmd.Flags().StringVar(&upstream, "upstream", "", "Git URL for the configured remote")
	cmd.Flags().StringVar(&remote, "remote", "", "Git remote name (defaults to vault config)")
	cmd.Flags().StringVar(&branch, "branch", "", "Git branch to pull (defaults to vault config)")
	cmd.Flags().BoolVar(&installHook, "install-hook", false, "Install a post-merge hook to refresh the local index")
	return cmd
}

func (o *options) syncCommand() *cobra.Command {
	var noPull, noKanban bool
	opts := workflow.SyncOptions{SuggestLinks: true}
	cmd := &cobra.Command{
		Use: "sync", Short: "Pull upstream changes, sync the index, and refresh the board", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := config.ResolveVaultRoot(o.vaultRoot)
			if err != nil {
				return err
			}
			if noPull && !opts.FullRebuild && gitops.InSyncPull(root) {
				return o.output(cmd, workflow.VaultSyncResult{})
			}
			return o.runIndexed(cmd, root, args, func(ctx context.Context, v vault, _ []string) (any, error) {
				opts.Pull = v.cfg.Sync.AutoPull && !noPull
				opts.SyncKanban = v.cfg.Sync.AutoKanban && !noKanban
				return workflow.SyncVault(ctx, v.root, v.cfg, v.st, opts)
			})
		},
	}
	cmd.Flags().BoolVar(&noPull, "no-pull", false, "Skip the configured Git pull")
	cmd.Flags().BoolVar(&opts.FullRebuild, "full", false, "Rebuild every index entry")
	cmd.Flags().BoolVar(&noKanban, "no-kanban", false, "Skip the kanban board update")
	cmd.Flags().BoolVar(&opts.AutoStash, "autostash", false, "Use Git autostash during pull --rebase")
	return cmd
}

func (o *options) indexCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "index", Short: "Inspect or rebuild the SQLite index"}
	cmd.AddCommand(o.indexed("status", "Show indexed note and edge counts", cobra.NoArgs,
		func(ctx context.Context, v vault, _ []string) (any, error) { return v.st.Stats(ctx) }))
	cmd.AddCommand(o.indexed("rebuild", "Rebuild the index from vault Markdown", cobra.NoArgs,
		func(ctx context.Context, v vault, _ []string) (any, error) {
			return v.st.SyncVault(ctx, v.root, v.cfg, true)
		}))
	return cmd
}

func (o *options) listCommand(tasksOnly bool) *cobra.Command {
	var f model.SearchFilter
	use, short := "search", "Search note metadata and Markdown text"
	limit := 20
	if tasksOnly {
		use, short = "list", "List indexed tasks"
		f.Kind, limit = model.NodeKindTask, math.MaxInt
	}
	cmd := o.indexed(use, short, cobra.NoArgs,
		func(ctx context.Context, v vault, _ []string) (any, error) {
			return v.st.ListNotes(ctx, f, v.cfg)
		})
	flags := cmd.Flags()
	flags.BoolVar(&f.ReadyOnly, "ready", false, "Only list todo tasks whose dependencies are all complete")
	flags.StringVar(&f.Project, "project", "", "Filter by project")
	flags.StringVar(&f.Kanban, "kanban", "", "Filter by kanban")
	flags.StringVar(&f.Sprint, "sprint", "", "Filter by sprint")
	flags.StringVar(&f.Status, "status", "", "Filter by status")
	flags.StringVar(&f.Query, "query", "", "Text to search for")
	flags.StringVar(&f.Tag, "tag", "", "Filter by tag")
	flags.IntVar(&f.Limit, "limit", limit, "Maximum notes to return")
	if !tasksOnly {
		flags.Func("kind", "Filter by note `kind` ("+strings.Join(model.NodeKind("").Values(), ", ")+")", func(raw string) error {
			if raw == "" {
				f.Kind = ""
				return nil
			}
			kind, err := model.ParseNodeKind(raw)
			if err != nil {
				return err
			}
			f.Kind = kind
			return nil
		})
		flags.StringVar(&f.Task, "task", "", "Filter by linked task")
	}
	return cmd
}

func (o *options) readCommand() *cobra.Command {
	var section string
	cmd := o.indexed("read <IDENTIFIER>", "Read a Markdown note or one heading from disk", cobra.ExactArgs(1),
		func(ctx context.Context, v vault, args []string) (any, error) {
			return workflow.ReadNoteContent(ctx, v.root, v.st, args[0], section)
		})
	cmd.Flags().StringVar(&section, "section", "", "Heading to read")
	return cmd
}

func (o *options) graphCommand() *cobra.Command {
	var depth int
	cmd := o.indexed("graph <IDENTIFIER>", "Show graph neighbors of an indexed note", cobra.ExactArgs(1),
		func(ctx context.Context, v vault, args []string) (any, error) {
			if depth < 1 || depth > 3 {
				return nil, errors.New("--depth must be between 1 and 3")
			}
			return v.st.GraphNeighbors(ctx, args[0], depth)
		})
	cmd.Flags().IntVar(&depth, "depth", 1, "Number of hops (1 to 3)")
	return cmd
}

func (o *options) queryCommand() *cobra.Command {
	return o.indexed("query <SQL>", "Run a read-only SQLite query", cobra.ExactArgs(1),
		func(ctx context.Context, v vault, args []string) (any, error) {
			return v.st.QueryReadOnly(ctx, args[0])
		})
}

func (o *options) taskCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "task", Short: "Manage task context, evidence, handoffs, and approvals"}
	cmd.AddCommand(o.listCommand(true), o.evidenceCommand(), o.handoffCommand(), o.requestApprovalCommand(), o.approveCommand())
	cmd.AddCommand(o.indexed("review [APPROVAL]", "Read an approval, its task evidence, the pending queue and ready tasks", cobra.MaximumNArgs(1),
		func(ctx context.Context, v vault, args []string) (any, error) {
			var identifier string
			if len(args) > 0 {
				identifier = args[0]
			}
			return workflow.ReviewApprovals(ctx, v.root, v.cfg, v.st, identifier)
		}))
	var target string
	notify := o.indexed("notify-handoff <HANDOFF>", "Deliver a saved Leaf handoff from the current Orca agent shell", cobra.ExactArgs(1),
		func(ctx context.Context, v vault, args []string) (any, error) {
			note, err := workflow.ReadNoteContent(ctx, v.root, v.st, args[0], "")
			if err != nil {
				return nil, err
			}
			return mcpserver.NotifyOrcaHandoff(ctx, v.root, target, note.Note)
		})
	notify.Flags().StringVar(&target, "to", "", "Recipient address from list_handoff_targets")
	required(notify, "to")
	cmd.AddCommand(notify)
	cmd.AddCommand(o.indexed("context <IDENTIFIER>", "Read the scope, rules, and related work for a task, sprint, or kanban", cobra.ExactArgs(1),
		func(ctx context.Context, v vault, args []string) (any, error) {
			return workflow.BuildTaskContext(ctx, v.st, args[0])
		}))
	return cmd
}

func required(cmd *cobra.Command, names ...string) {
	for _, name := range names {
		// All names refer to flags registered on this command.
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		for _, name := range names {
			flag := cmd.Flags().Lookup(name)
			if flag.Changed && strings.TrimSpace(flag.Value.String()) == "" {
				return fmt.Errorf("--%s must be nonempty", name)
			}
		}
		return nil
	}
}

func (o *options) evidenceCommand() *cobra.Command {
	var in workflow.RecordEvidenceInput
	cmd := o.indexed("evidence", "Record verification evidence for a task", cobra.NoArgs,
		func(ctx context.Context, v vault, _ []string) (any, error) {
			return workflow.RecordEvidence(ctx, v.root, v.cfg, v.st, in)
		})
	flags := cmd.Flags()
	flags.StringVar(&in.TaskID, "task", "", "Task identifier")
	flags.StringVar(&in.ID, "id", "", "Evidence ID (generated by default)")
	flags.StringVar(&in.Title, "title", "", "Evidence title")
	flags.StringVar(&in.Producer, "producer", "", "Who produced this evidence")
	flags.StringVar(&in.Command, "command", "", "Command used for verification")
	flags.StringVar(&in.Result, "result", "", "Verification outcome")
	flags.StringVar(&in.Summary, "summary", "", "Summary of what was verified")
	flags.StringVar(&in.Output, "output", "", "Captured command output")
	flags.StringArrayVar(&in.Artifacts, "artifact", nil, "Associated file or commit (repeatable)")
	required(cmd, "task", "title", "summary")
	return cmd
}

func (o *options) handoffCommand() *cobra.Command {
	var in workflow.CreateHandoffInput
	cmd := o.indexed("handoff", "Write a handoff for the next agent", cobra.NoArgs,
		func(ctx context.Context, v vault, _ []string) (any, error) {
			return workflow.CreateHandoff(ctx, v.root, v.cfg, v.st, in)
		})
	flags := cmd.Flags()
	flags.StringVar(&in.TaskID, "task", "", "Task identifier")
	flags.StringVar(&in.ID, "id", "", "Handoff ID (generated by default)")
	flags.StringVar(&in.Title, "title", "", "Handoff title")
	flags.StringVar(&in.FromAgent, "from", "", "Agent making the handoff")
	flags.StringVar(&in.ToAgent, "to", "", "Agent receiving the handoff")
	flags.StringArrayVar(&in.Completed, "completed", nil, "Completed item (repeatable)")
	flags.StringArrayVar(&in.Blockers, "blocker", nil, "Current blocker (repeatable)")
	flags.StringArrayVar(&in.NextSteps, "next", nil, "Next step (repeatable)")
	flags.StringArrayVar(&in.NextFiles, "next-file", nil, "File to read next (repeatable)")
	flags.StringArrayVar(&in.EvidenceIDs, "evidence", nil, "Evidence ID (repeatable)")
	required(cmd, "task", "from", "to")
	return cmd
}

func (o *options) requestApprovalCommand() *cobra.Command {
	var in workflow.RequestApprovalInput
	cmd := o.indexed("request-approval", "Request approval using task evidence and the vault's review policy", cobra.NoArgs,
		func(ctx context.Context, v vault, _ []string) (any, error) {
			return workflow.RequestApproval(ctx, v.root, v.cfg, v.st, in)
		})
	flags := cmd.Flags()
	flags.StringVar(&in.TaskID, "task", "", "Task identifier")
	flags.StringVar(&in.Summary, "summary", "", "Summary for the reviewer")
	flags.StringVar(&in.Reviewer, "reviewer", "", "Requested reviewer")
	flags.StringArrayVar(&in.EvidenceIDs, "evidence", nil, "Evidence ID (repeatable, defaults to linked evidence)")
	flags.StringArrayVar(&in.Checklist, "check", nil, "Review checklist item (repeatable)")
	required(cmd, "task", "summary")
	return cmd
}

func (o *options) approveCommand() *cobra.Command {
	var in workflow.ApprovalDecisionInput
	var noUpdate bool
	cmd := o.indexed("approve <TASK_OR_APPROVAL_ID>", "Record a review decision and update the task", cobra.ExactArgs(1),
		func(ctx context.Context, v vault, args []string) (any, error) {
			in.TaskOrApprovalID, in.UpdateTaskStatus = args[0], !noUpdate
			return workflow.SetApprovalDecision(ctx, v.root, v.cfg, v.st, in)
		})
	flags := cmd.Flags()
	flags.StringVar(&in.Decision, "decision", "", "Review decision (approved or changes_requested)")
	flags.StringVar(&in.Reviewer, "reviewer", "", "Reviewer making this decision")
	flags.StringVar(&in.Comment, "comment", "", "Review comment")
	flags.StringVar(&in.ReviewRevision, "review-revision", "", "Require the pending approval, task and evidence from this task review revision")
	flags.BoolVar(&noUpdate, "no-update-task", false, "Keep the task's current status")
	required(cmd, "decision")
	return cmd
}

func (o *options) kanbanCommand() *cobra.Command {
	var project, sprint, output, board string
	sync := o.indexed("sync", "Render the kanban board from indexed tasks", cobra.NoArgs,
		func(ctx context.Context, v vault, _ []string) (any, error) {
			return kanban.Sync(ctx, v.root, v.cfg, v.st, project, sprint, output)
		})
	sync.Flags().StringVar(&project, "project", "", "Filter by project")
	sync.Flags().StringVar(&sprint, "sprint", "", "Filter by sprint")
	sync.Flags().StringVar(&output, "output", "", "Vault-relative Markdown output path")
	apply := o.indexed("apply", "Apply board lane changes to task files and refresh the index", cobra.NoArgs,
		func(ctx context.Context, v vault, _ []string) (any, error) {
			return kanban.ApplyBoard(ctx, v.root, v.cfg, v.st, board)
		})
	apply.Flags().StringVar(&board, "board", "", "Vault-relative Markdown board path (defaults to the configured board)")
	cmd := &cobra.Command{Use: "kanban", Short: "Manage the task board"}
	cmd.AddCommand(sync, apply)
	return cmd
}

func (o *options) mcpCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "mcp", Short: "Connect MCP clients to this vault"}
	var orcaHandoffs bool
	serve := &cobra.Command{
		Use: "serve", Short: "Serve MCP over standard input and output", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := config.ResolveVaultRoot(o.vaultRoot)
			if err != nil {
				return err
			}
			return mcpserver.ServeStdio(cmd.Context(), root, orcaHandoffs)
		},
	}
	serve.Flags().BoolVar(&orcaHandoffs, "orca-handoffs", false, "Let create_handoff notify a named, open Orca agent")
	cmd.AddCommand(serve, &cobra.Command{
		Use: "bind", Short: "Save this vault for MCP clients launched from other directories", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := config.ResolveVaultRoot(o.vaultRoot)
			if err != nil {
				return err
			}
			binding := mcpVaultBinding{VaultRoot: root}
			if err := binding.save(); err != nil {
				return err
			}
			return o.output(cmd, binding)
		},
	}, &cobra.Command{
		Use: "config", Short: "Print MCP client configuration snippets", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := config.ResolveVaultRoot(o.vaultRoot)
			if err != nil {
				return err
			}
			binary, err := clientBinary()
			if err != nil {
				return err
			}
			return o.output(cmd, mcpserver.RenderClientConfigs(root, binary))
		},
	})
	return cmd
}

func clientBinary() (string, error) {
	binary, err := os.Executable()
	if err != nil {
		return "", err
	}
	// The justfile runs this command via go run. Its go-build*/bNNN/exe
	// directory is removed on exit, so clients must launch the installed leaf.
	dir := filepath.Dir(binary)
	if filepath.Base(dir) == "exe" && strings.HasPrefix(filepath.Base(filepath.Dir(filepath.Dir(dir))), "go-build") {
		if installed, err := exec.LookPath("leaf"); err == nil {
			return installed, nil
		}
		return "leaf", nil
	}
	return binary, nil
}
