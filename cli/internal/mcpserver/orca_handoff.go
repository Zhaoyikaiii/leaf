package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"theforest/cli/internal/model"
	"theforest/cli/internal/workflow"
)

type orcaHandoffInput struct {
	handoffInput
	Target *string `json:"orca_target,omitempty" jsonschema:"Optional address of one open Orca agent on this host. Copy its address from list_handoff_targets. Omit to only save the handoff."`
}

type handoffNotification struct {
	Target    string   `json:"target"`
	Status    string   `json:"status" jsonschema:"queued with an Orca receipt, needs_sender_shell when you must run the returned command, unconfirmed for an uncertain send, or not_sent."`
	MessageID string   `json:"message_id,omitempty"`
	From      string   `json:"from,omitempty"`
	Command   []string `json:"command,omitempty" jsonschema:"Executable and individual arguments. Run once in your own Orca agent shell when status is needs_sender_shell."`
	Detail    string   `json:"detail,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
}

type orcaHandoffResult struct {
	workflow.MutationResult
	Notification *handoffNotification `json:"notification,omitempty"`
}

// The SDK replaces the ordinary tool under the same name before the stdio session connects.
func (s *Server) registerOrcaHandoff() {
	mcp.AddTool(s.server, &mcp.Tool{
		Name: "list_handoff_targets", Description: "List open Orca agents on this host that can receive a Leaf handoff. Choose the intended workspace and address for create_handoff.orca_target.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, listHandoffTargets)
	mcp.AddTool(s.server, &mcp.Tool{
		Name: "create_handoff",
		Description: "Write a Leaf handoff. To pass it to an open Orca agent, also set orca_target. " +
			"Orca mail asks the recipient to call task_context and read this exact handoff. " +
			"If the result is needs_sender_shell, immediately run notification.command exactly once in your own agent shell to finish sending. " +
			"A queued notification is a mailbox receipt. If delivery is unconfirmed, check the mailbox before retrying.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
	}, s.createOrcaHandoff)
}

func (s *Server) createOrcaHandoff(ctx context.Context, _ *mcp.CallToolRequest, in orcaHandoffInput) (*mcp.CallToolResult, orcaHandoffResult, error) {
	if in.Target != nil {
		if err := checkOrcaTarget(ctx, *in.Target); err != nil {
			return nil, orcaHandoffResult{}, err
		}
	}
	saved, err := withMutation(ctx, s, "create_handoff", func(ctx context.Context) (workflow.MutationResult, error) {
		return s.writeHandoff(ctx, in.handoffInput)
	})
	result := orcaHandoffResult{MutationResult: saved}
	if in.Target == nil || saved.NoteID == "" {
		return nil, result, err
	}
	// Save and release the vault lock before waking a recipient that may immediately read it.
	notice := &handoffNotification{Target: *in.Target}
	result.Notification = notice
	if err != nil {
		// Leaf can commit the note and text index even if a later embedding update fails.
		notice.Status, notice.Detail = "not_sent", err.Error()
		return nil, result, nil
	}
	if !orcaSenderAvailable(ctx) {
		program, err := os.Executable()
		if err != nil {
			notice.Status, notice.Detail = "not_sent", err.Error()
			return nil, result, nil
		}
		notice.Status = "needs_sender_shell"
		notice.Detail = "Handoff saved. Run the supplied executable and arguments once now in your own Orca agent shell. A queued receipt from that command completes delivery."
		notice.Command = []string{program, "--vault-root", s.vaultRoot, "--json", "task", "notify-handoff", "--to", *in.Target, "--", saved.RelPath}
		return nil, result, nil
	}
	if err := sendOrcaHandoffOnce(ctx, s.vaultRoot, notice, in.TaskID, saved); err != nil {
		// The note already exists, and a lost reply can mean the mailbox accepted the send.
		notice.Status = "unconfirmed"
		notice.Detail = fmt.Sprintf("%v. The handoff is saved. Check Orca's mailbox before retrying only the notification.", err)
	}
	return nil, result, nil
}

func checkOrcaTarget(ctx context.Context, target string) error {
	const sessionPrefix = "orca_session_id:"
	if strings.ContainsFunc(target, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return errors.New("orca_target must be one Orca address without whitespace or control characters")
	}
	switch {
	case strings.HasPrefix(target, "term_") && len(target) > len("term_"):
		var result struct {
			Terminal orcaTerminal
		}
		if err := callOrca(ctx, &result, "terminal", "show", "--terminal", target); err != nil {
			return err
		}
		t := result.Terminal
		if t.Handle != target || !t.openAgent() {
			return fmt.Errorf("Orca did not identify %q as an open agent terminal; choose its current handle from orca terminal list --json", target)
		}
	case strings.HasPrefix(target, sessionPrefix) && len(target) > len(sessionPrefix):
		var result struct {
			OrcaSessionID string
			Kind          string
			Places        []orcaChat
		}
		if err := callOrca(ctx, &result, "agent", "show", target); err != nil {
			return err
		}
		if sessionPrefix+result.OrcaSessionID != target || result.Kind != "chat" || len(result.Places) == 0 {
			return fmt.Errorf("%q is not an open Orca chat; for a terminal agent use its term_ handle", target)
		}
		ids, err := openOrcaChatIDs(ctx)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(result.Places, func(c orcaChat) bool { return c.OrcaSessionID == result.OrcaSessionID && c.open(ids) }) {
			return fmt.Errorf("Orca chat %q is closed or has no verified local tab or background session", target)
		}
	default:
		return errors.New("orca_target must be a term_ terminal handle or an orca_session_id:<id> chat address")
	}
	return nil
}

// The native CLI resolves these host-injected identities. Without one, it can
// silently choose an unrelated terminal from the current workspace.
func orcaSenderAvailable(ctx context.Context) bool {
	if os.Getenv("ORCA_AGENT_SESSION_ID") != "" || os.Getenv("ORCA_AGENT_SESSION_TOOL_TOKEN") != "" ||
		os.Getenv("ORCA_SHARED_TOOL_PROCESS_PROVIDER") == "antigravity" {
		return true
	}
	handle := os.Getenv("ORCA_TERMINAL_HANDLE")
	return strings.HasPrefix(handle, "term_") && checkOrcaTarget(ctx, handle) == nil
}

// NotifyOrcaHandoff finishes an already-saved handoff from its owning agent shell.
func NotifyOrcaHandoff(ctx context.Context, root, target string, note model.NoteSummary) (*handoffNotification, error) {
	if note.Kind != model.NodeKindHandoff || note.Task == nil || *note.Task == "" {
		return nil, errors.New("expected a saved Leaf handoff linked to a task")
	}
	if !orcaSenderAvailable(ctx) {
		return nil, errors.New("this process has no Orca agent sender identity; run the command in the sending agent's own Orca shell")
	}
	if err := checkOrcaTarget(ctx, target); err != nil {
		return nil, err
	}
	notice := &handoffNotification{Target: target}
	if err := sendOrcaHandoffOnce(ctx, root, notice, *note.Task, workflow.MutationResult{NoteID: note.NoteID, RelPath: note.RelPath}); err != nil {
		return nil, fmt.Errorf("delivery unconfirmed; check the recipient mailbox before retrying: %w", err)
	}
	return notice, nil
}

// Reserve the saved note/recipient pair before the external effect. A completed
// retry gets the original receipt; a crash in the send/reply gap never sends twice.
func sendOrcaHandoffOnce(ctx context.Context, root string, notice *handoffNotification, task string, saved workflow.MutationResult) error {
	dir := filepath.Join(root, ".forest", "tmp", "orca-handoffs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := json.Marshal([]string{saved.RelPath, saved.NoteID, notice.Target})
	if err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256(key)))
	marker, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var previous handoffNotification
		if json.Unmarshal(raw, &previous) != nil || previous.Target != notice.Target || previous.Status != "queued" || previous.MessageID == "" {
			return errors.New("delivery already started but has no confirmed local receipt")
		}
		*notice = previous
		return nil
	}
	if err != nil {
		return err
	}
	defer marker.Close()
	if err := sendOrcaHandoff(ctx, notice, task, saved); err != nil {
		return err
	}
	if err := json.NewEncoder(marker).Encode(notice); err != nil {
		notice.Warnings = append(notice.Warnings, "Orca queued the message, but its local receipt could not be saved: "+err.Error())
	}
	return nil
}

func sendOrcaHandoff(ctx context.Context, notice *handoffNotification, task string, saved workflow.MutationResult) error {
	// Serialize the identifiers as tool arguments, including paths and IDs with quotes.
	taskArgs, _ := json.Marshal(contextInput{Identifier: task})
	noteArgs, _ := json.Marshal(getNoteInput{Identifier: saved.RelPath})
	body := fmt.Sprintf("You have a Leaf task handoff. First call the Leaf MCP tool task_context with %s. "+
		"Then call get_note with %s to read this specific handoff (note ID %q), and continue from its next steps.",
		taskArgs, noteArgs, saved.NoteID)
	var receipt struct {
		Message struct {
			ID   string
			From string `json:"from_handle"`
		}
		Warnings []struct{ Message string }
	}
	if err := callOrca(ctx, &receipt, "orchestration", "send", "--to", notice.Target,
		"--type", "handoff", "--subject", "Leaf task handoff", "--body", body, "--full"); err != nil {
		return err
	}
	if receipt.Message.ID == "" {
		return errors.New("Orca returned no message ID")
	}
	if receipt.Message.From == "" {
		notice.MessageID = receipt.Message.ID
		return errors.New("Orca returned a message ID without a sender")
	}
	notice.Status, notice.MessageID, notice.From = "queued", receipt.Message.ID, receipt.Message.From
	for _, warning := range receipt.Warnings {
		notice.Warnings = append(notice.Warnings, warning.Message)
	}
	return nil
}

// Invoke the native CLI with argv and inherit Orca's caller context from the agent.
func callOrca(ctx context.Context, result any, args ...string) error {
	program := orcaExecutable()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, append(args, "--json")...)
	cmd.WaitDelay = 2 * time.Second
	raw, runErr := cmd.Output()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("Orca %s %s: %w", args[0], args[1], err)
	}
	var response struct {
		OK     bool
		Result json.RawMessage
		Error  struct{ Code, Message string }
	}
	decodeErr := json.Unmarshal(raw, &response)
	if runErr == nil && decodeErr != nil {
		return fmt.Errorf("Orca %s %s returned invalid JSON: %w", args[0], args[1], decodeErr)
	}
	if runErr != nil || !response.OK {
		if response.Error.Message != "" {
			return fmt.Errorf("Orca %s %s: %s %s", args[0], args[1], response.Error.Code, response.Error.Message)
		}
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && len(exitErr.Stderr) > 0 {
			return fmt.Errorf("Orca %s %s: %s", args[0], args[1], strings.TrimSpace(string(exitErr.Stderr)))
		}
		if runErr != nil {
			return fmt.Errorf("Orca %s %s: %w", args[0], args[1], runErr)
		}
		return fmt.Errorf("Orca %s %s returned no success receipt", args[0], args[1])
	}
	if len(response.Result) == 0 {
		return fmt.Errorf("Orca %s %s returned an invalid JSON receipt", args[0], args[1])
	}
	return json.Unmarshal(response.Result, result)
}

func orcaExecutable() string {
	name := os.Getenv("ORCA_CLI_COMMAND")
	devRoot := os.Getenv("ORCA_DEV_REPO_ROOT")
	if name == "" {
		switch {
		case devRoot != "":
			name = "orca-dev"
		case runtime.GOOS == "linux" && os.Getenv("ORCA_TERMINAL_HANDLE") == "":
			name = "orca-ide" // Outside Orca terminals, "orca" can be the GNOME screen reader.
		default:
			name = "orca"
		}
	}
	if runtime.GOOS != "windows" {
		return name
	}
	// The Windows .cmd launcher refuses mail. Its native sibling accepts argv directly.
	switch strings.ToLower(filepath.Ext(name)) {
	case "":
		name += ".exe"
	case ".cmd":
		name = strings.TrimSuffix(name, filepath.Ext(name)) + ".exe"
	}
	// Orca's packaged MCP bridge explicitly sets ORCA_CLI_COMMAND to one of
	// these names, even when its installation directory is absent from PATH.
	if devRoot == "" && (strings.EqualFold(name, "orca.exe") || strings.EqualFold(name, "orca-ide.exe")) {
		if _, err := exec.LookPath(name); errors.Is(err, exec.ErrNotFound) {
			if dir := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(dir) {
				bundled := filepath.Join(dir, "Programs", "orca", "resources", "bin", "orca.exe")
				if file, err := os.Stat(bundled); err == nil && file.Mode().IsRegular() {
					return bundled
				}
			}
		}
	}
	return name
}
