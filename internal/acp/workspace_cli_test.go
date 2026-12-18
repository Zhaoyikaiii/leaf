package acp

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWorkspaceWindowsLaunchers(t *testing.T) {
	dir, err := installWindowsCLI(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "claude", "agy"} {
		data, err := os.ReadFile(filepath.Join(dir, name+".cmd"))
		if err != nil || !strings.Contains(string(data), `"%~dp0leaf_cli.py" `+name+` "" %*`) {
			t.Fatalf("invalid %s shim: %q", name, data)
		}
	}
	if runtime.GOOS != "windows" || os.Getenv("LEAF_TEST_WORKSPACE_SHELL") != "1" {
		return
	}
	home := t.TempDir()
	codex := filepath.Join(home, ".codex")
	if err := os.Mkdir(codex, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codex, "config.toml"), []byte("[mcp_servers.leaf]\ncommand='other'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+";"+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("LEAF_WORKSPACE_ID", "test-group")
	t.Setenv("LEAF_MCP_TOKEN", "test-only")
	t.Setenv("LEAF_MCP_URL", "http://127.0.0.1:12345/mcp/workspace")
	for _, tc := range []struct{ cmd, check string }{
		{"codex mcp get leaf_workspace --json", "LEAF_MCP_TOKEN"},
		{"claude --version", "Claude Code"},
		{"agy mcp list", "leaf_workspace"},
	} {
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", tc.cmd+";exit $LASTEXITCODE")
		cmd.Dir = home
		data, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(data), tc.check) || strings.Contains(string(data), "test-only") {
			t.Fatalf("%s: %v %s", tc.cmd, err, data)
		}
	}
}

func TestWorkspaceUnixLaunchers(t *testing.T) {
	shell := "sh"
	if runtime.GOOS == "windows" {
		shell = `C:\Program Files\Git\bin\sh.exe`
		if _, err := os.Stat(shell); err != nil {
			t.Skip("no POSIX shell")
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "python3"), []byte("#!/bin/sh\nprintf '%s\\n' \"$3\" \"$5\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SHELL", "/bin/sh")
	for _, name := range []string{"codex", "claude", "agy"} {
		for _, params := range []map[string]any{
			{"argv": []string{name, "two words"}},
			{"line": name + " 'two words'"},
			{"argv": []string{"sh", "-c", name + " 'two words'"}},
		} {
			env := map[string]string{}
			if err := configureWorkspaceCLI(params, env, false); err != nil {
				t.Fatal(err)
			}
			args := params["argv"].([]string)
			cmd := exec.Command(shell, args[1:]...)
			cmd.Env = append(os.Environ(), "LEAF_CLI_SOURCE="+env["LEAF_CLI_SOURCE"])
			data, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(data)) != name+"\ntwo words" {
				t.Fatalf("launcher %s: %s %v", name, data, err)
			}
		}
	}
}
