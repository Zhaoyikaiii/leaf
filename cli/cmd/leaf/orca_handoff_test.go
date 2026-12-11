package main_test

import (
	"context"
	"database/sql"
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

	"theforest/cli/internal/config"
	"theforest/cli/internal/workflow"
)

// Re-exec this test binary as the native Orca CLI. The two Leaf MCP processes and
// the bound files are real; the mailbox records argv without contacting a live agent.
func TestMain(m *testing.M) {
	dir := os.Getenv("LEAF_TEST_ORCA_RESPONSES")
	if dir == "" || len(os.Args) < 3 || !slices.Contains([]string{"agent", "terminal", "orchestration"}, os.Args[1]) {
		os.Exit(m.Run())
	}
	command := os.Args[1] + "-" + os.Args[2]
	response, err := os.ReadFile(filepath.Join(dir, command+".json"))
	if err == nil && command == "orchestration-send" {
		var f *os.File
		f, err = os.CreateTemp(dir, "sent-*.json")
		if err == nil {
			err = json.NewEncoder(f).Encode(os.Args[1:])
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Stdout.Write(response)
}

func testOrcaHandoff(t *testing.T, binary string) {
	root, responses := t.TempDir(), t.TempDir()
	seedVault(t, root)
	if err := config.Save(root, config.Default()); err != nil {
		t.Fatal(err)
	}
	fake, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ORCA_CLI_COMMAND", fake)
	t.Setenv("LEAF_TEST_ORCA_RESPONSES", responses)
	t.Setenv("ORCA_USER_DATA_PATH", responses)
	t.Setenv("ORCA_ENVIRONMENT", "local")
	for _, key := range []string{"ORCA_AGENT_SESSION_ID", "ORCA_AGENT_SESSION_TOOL_TOKEN", "ORCA_SHARED_TOOL_PROCESS_PROVIDER", "ORCA_TERMINAL_HANDLE"} {
		t.Setenv(key, "")
	}
	db, err := sql.Open("sqlite", filepath.Join(responses, "agent-session-domain.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE agent_session_tabs(session_id TEXT);
		CREATE TABLE agent_session_store_meta(key TEXT, value TEXT);
		INSERT INTO agent_session_tabs VALUES ('B-now');
		INSERT INTO agent_session_store_meta VALUES ('session_tabs_recorded','1'), ('background_sessions','["D"]')`); err != nil {
		t.Fatal(err)
	}
	put := func(command, result string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(responses, command+".json"), []byte(`{"ok":true,"result":`+result+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("agent-list", `{"agents":[{"kind":"chat","orcaSessionId":"closed","state":"done"},{"kind":"chat","orcaSessionId":"B","title":"reviewer","state":"done","paneKey":"structured-agent-session-B-now:pane"},{"kind":"chat","orcaSessionId":"D"}]}`)
	put("terminal-list", `{"terminals":[{"handle":"term_C","agentIdentity":"codex","connected":true},{"handle":"term_shell","connected":true},{"handle":"term_sleep","agentIdentity":"codex","connected":false}]}`)
	put("agent-show", `{"orcaSessionId":"closed","kind":"chat","places":[{"kind":"chat","orcaSessionId":"closed","state":"done"}]}`)
	put("terminal-show", `{"terminal":{"handle":"term_C","agentIdentity":"codex","connected":true,"verdict":"live"}}`)
	put("orchestration-send", `{"message":{"id":"mail-1","from_handle":"orca_session_id:A"},"warnings":[{"message":"Terminal mail is stored while the pane is open."}]}`)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cli := leafCLI{binary, root}
	receiver := connectMCP(t, ctx, cli.cmd(ctx, "mcp", "serve", "--orca-handoffs"))
	defer receiver.Close()
	identified := cli.cmd(ctx, "mcp", "serve", "--orca-handoffs")
	identified.Env = append(identified.Environ(), "ORCA_AGENT_SESSION_ID=A")
	sender := connectMCP(t, ctx, identified)
	defer sender.Close()
	call := func(session *mcp.ClientSession, name string, args any, dest any) {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if dest == nil {
			if !r.IsError {
				t.Fatalf("%s unexpectedly succeeded: %+v", name, r.StructuredContent)
			}
			return
		}
		if r.IsError {
			t.Fatalf("%s: %v", name, r.Content[0].(*mcp.TextContent).Text)
		}
		raw, err := json.Marshal(r.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, dest); err != nil {
			t.Fatal(err)
		}
	}
	mail := func(want int) []string {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(responses, "sent-*.json"))
		if err != nil || len(files) != want {
			t.Fatalf("mail files: got %d, want %d, err %v", len(files), want, err)
		}
		return files
	}
	var targets struct{ Targets []struct{ Address string } }
	call(sender, "list_handoff_targets", struct{}{}, &targets)
	if len(targets.Targets) != 3 || targets.Targets[0].Address != "orca_session_id:B" || targets.Targets[1].Address != "orca_session_id:D" || targets.Targets[2].Address != "term_C" {
		t.Fatalf("targets: %+v", targets)
	}

	input := map[string]any{"task_id": "DEMO-01", "from_agent": "codex", "to_agent": "reviewer", "id": "HO-live", "orca_target": "orca_session_id:closed"}
	call(sender, "create_handoff", input, nil) // Closed chat: same handoff ID must still be available.
	input["orca_target"] = "@all"
	call(sender, "create_handoff", input, nil)
	mail(0)

	put("agent-show", `{"orcaSessionId":"B","kind":"chat","places":[{"kind":"chat","orcaSessionId":"B","paneKey":"structured-agent-session-B-now:pane"}]}`)
	input["orca_target"] = targets.Targets[0].Address
	type result struct {
		workflow.MutationResult
		Notification struct {
			Status, Detail, From string
			Command              []string
			MessageID            string `json:"message_id"`
			Warnings             []string
		}
	}
	var saved result
	call(sender, "create_handoff", input, &saved)
	if saved.NoteID != "HO-live" || saved.Notification.Status != "queued" || saved.Notification.MessageID != "mail-1" || saved.Notification.From != "orca_session_id:A" || len(saved.Notification.Warnings) != 1 {
		t.Fatalf("send receipt: %+v", saved)
	}
	data, err := os.ReadFile(mail(1)[0])
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err := json.Unmarshal(data, &argv); err != nil {
		t.Fatal(err)
	}
	arg := func(key string) string {
		t.Helper()
		i := slices.Index(argv, key)
		if i < 0 || i+1 >= len(argv) {
			t.Fatalf("missing %s in %q", key, argv)
		}
		return argv[i+1]
	}
	if arg("--to") != "orca_session_id:B" || arg("--type") != "handoff" {
		t.Fatalf("wrong envelope: %q", argv)
	}
	receivedArgs := func(tool string) map[string]string {
		t.Helper()
		_, tail, ok := strings.Cut(arg("--body"), tool+" with ")
		var args map[string]string
		if !ok || json.NewDecoder(strings.NewReader(tail)).Decode(&args) != nil {
			t.Fatalf("missing %s arguments in %q", tool, argv)
		}
		return args
	}
	var bundle workflow.TaskContextBundle
	call(receiver, "task_context", receivedArgs("task_context"), &bundle)
	if bundle.LatestHandoff == nil || bundle.LatestHandoff.NoteID != saved.NoteID {
		t.Fatalf("receiver loaded wrong task: %+v", bundle.LatestHandoff)
	}
	call(sender, "create_handoff", input, nil) // Retrying the same explicit ID cannot post twice.
	mail(1)

	put("orchestration-send", `{}`) // The sender lost a usable receipt after saving the second handoff.
	input["id"], input["orca_target"] = "HO-next", "term_C"
	var uncertain result
	call(sender, "create_handoff", input, &uncertain)
	if uncertain.NoteID != "HO-next" || uncertain.Notification.Status != "unconfirmed" || uncertain.Notification.MessageID != "" {
		t.Fatalf("lost receipt: %+v", uncertain)
	}
	mail(2)
	var note workflow.NoteContentResult
	call(receiver, "get_note", receivedArgs("get_note"), &note)
	if note.Note.NoteID != saved.NoteID {
		t.Fatalf("first mail read the wrong handoff after a second was saved: %+v", note.Note)
	}
	input["id"], input["orca_target"] = "HO-shell", targets.Targets[0].Address
	var pending result
	call(receiver, "create_handoff", input, &pending)
	argv = pending.Notification.Command
	if pending.Notification.Status != "needs_sender_shell" || len(argv) < 2 || argv[0] != binary || pending.Notification.MessageID != "" {
		t.Fatalf("missing shell continuation: %+v", pending)
	}
	mail(2)
	if _, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output(); err == nil {
		t.Fatal("unidentified shell sent mail")
	}
	mail(2)
	put("orchestration-send", `{"message":{"id":"mail-3","from_handle":"orca_session_id:B"}}`)
	finish := exec.CommandContext(ctx, argv[0], argv[1:]...)
	finish.Env = append(finish.Environ(), "ORCA_AGENT_SESSION_ID=B")
	raw, err := finish.CombinedOutput()
	var receipt struct{ Status, From string }
	if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Status != "queued" || receipt.From != "orca_session_id:B" {
		t.Fatalf("sender shell: %s (%v)", raw, err)
	}
	mail(3)
	retry := exec.CommandContext(ctx, argv[0], argv[1:]...)
	retry.Env = finish.Env
	data, err = retry.CombinedOutput()
	if err != nil || !strings.Contains(string(data), "mail-3") {
		t.Fatalf("retry did not return the original receipt: %s (%v)", data, err)
	}
	mail(3)
}
