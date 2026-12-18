package acp

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceHostdLaunchers(t *testing.T) {
	cache := t.TempDir()
	hostdBin := filepath.Join(t.TempDir(), "Wuwei Hostd.exe")
	dir, err := installWindowsHostdCLI(cache, hostdBin)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(dir) != filepath.Join(cache, "Wuwei", "workspace-hostd") || len(filepath.Base(dir)) != 10 {
		t.Fatalf("unexpected launcher directory %q", dir)
	}
	for _, name := range []string{"codex", "claude", "agy"} {
		data, err := os.ReadFile(filepath.Join(dir, name+".cmd"))
		want := "@echo off\r\n\"" + hostdBin + "\" launch --agent " + name + " -- %*\r\n"
		if err != nil || string(data) != want {
			t.Fatalf("%s shim = %q, %v, want %q", name, data, err, want)
		}
	}
	if runtime.GOOS != "windows" {
		return
	}
	if err := os.WriteFile(hostdBin, nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WUWEI_HOSTD_BIN", hostdBin)
	t.Setenv("WUWEI_HOSTD_DISABLE", "")
	t.Setenv("LOCALAPPDATA", cache)
	t.Run("native", func(t *testing.T) {
		target := filepath.Join("Program Files", "Claude.cmd")
		for _, tc := range []struct{ argv, want []string }{
			{[]string{"codex", "hello"}, []string{hostdBin, "launch", "--agent", "codex", "--target", "codex", "--", "hello"}},
			{[]string{target, "--", "two words"}, []string{hostdBin, "launch", "--agent", "claude", "--target", target, "--", "--", "two words"}},
			{[]string{"cmd.exe"}, []string{"cmd.exe"}},
		} {
			params := map[string]any{"argv": tc.argv}
			env := map[string]string{}
			if err := configureWorkspaceCLI(params, env, true); err != nil {
				t.Fatal(err)
			}
			if got := params["argv"].([]string); !slices.Equal(got, tc.want) {
				t.Fatalf("argv = %q, want %q", got, tc.want)
			}
			if got, want := env["PATH"], dir+";"+os.Getenv("PATH"); got != want {
				t.Fatalf("PATH = %q, want %q", got, want)
			}
		}
	})

	// Keep the process-wide Python cache from retaining a test-only directory.
	original := windowsCLIDir
	t.Cleanup(func() { windowsCLIDir = original })
	windowsCLIDir = func() (string, error) { return installWindowsCLI(cache) }
	for _, tc := range []struct{ name, bin, disable string }{
		{"disabled", hostdBin, "1"},
		{"missing", filepath.Join(cache, "missing.exe"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WUWEI_HOSTD_BIN", tc.bin)
			t.Setenv("WUWEI_HOSTD_DISABLE", tc.disable)
			params := map[string]any{"argv": []string{"codex", "hello"}}
			env := map[string]string{}
			if err := configureWorkspaceCLI(params, env, true); err != nil {
				t.Fatal(err)
			}
			pythonDir, _, _ := strings.Cut(env["PATH"], ";")
			want := []string{"python.exe", "-I", filepath.Join(pythonDir, "wuwei_cli.py"), "codex", "codex", "hello"}
			if got := params["argv"].([]string); !slices.Equal(got, want) {
				t.Fatalf("argv = %q, want %q", got, want)
			}
		})
	}
}

func TestWindowsHostdCLICache(t *testing.T) {
	cache := t.TempDir()
	install := func(root, bin string) string {
		t.Helper()
		dir, err := installWindowsHostdCLI(root, bin)
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dir := install(cache, "bin/wuwei-hostd.exe")
	if install(cache, "bin/./wuwei-hostd.exe") != dir {
		t.Fatal("equivalent binary paths generated different shims")
	}
	if install(cache, "other/wuwei-hostd.exe") == dir {
		t.Fatal("reused shims for a different binary")
	}
	other := t.TempDir()
	if got := install(other, "bin/wuwei-hostd.exe"); got != filepath.Join(other, "Wuwei", "workspace-hostd", filepath.Base(dir)) {
		t.Fatalf("unexpected launcher directory for second cache %q", got)
	}
}

func TestWindowsHostdCLIRejectsUnsafePaths(t *testing.T) {
	cache := t.TempDir()
	for _, ch := range "\r\n\"%&|<>^!" {
		if _, err := installWindowsHostdCLI(cache, "wuwei"+string(ch)+"hostd.exe"); err == nil {
			t.Errorf("accepted %q in binary path", ch)
		}
	}
}

func TestWorkspaceWindowsLaunchers(t *testing.T) {
	dir, err := installWindowsCLI(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "claude", "agy"} {
		data, err := os.ReadFile(filepath.Join(dir, name+".cmd"))
		if err != nil || !strings.Contains(string(data), `"%~dp0wuwei_cli.py" `+name+` "" %*`) {
			t.Fatalf("invalid %s shim: %q", name, data)
		}
	}
	if runtime.GOOS != "windows" || os.Getenv("WUWEI_TEST_WORKSPACE_SHELL") != "1" {
		return
	}
	home := t.TempDir()
	codex := filepath.Join(home, ".codex")
	if err := os.Mkdir(codex, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codex, "config.toml"), []byte("[mcp_servers.wuwei]\ncommand='other'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+";"+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WUWEI_WORKSPACE_ID", "test-group")
	t.Setenv("WUWEI_MCP_TOKEN", "test-only")
	t.Setenv("WUWEI_MCP_URL", "http://127.0.0.1:12345/mcp/workspace")
	for _, tc := range []struct{ cmd, check string }{
		{"codex mcp get wuwei_workspace --json", "WUWEI_MCP_TOKEN"},
		{"claude --version", "Claude Code"},
		{"agy mcp list", "wuwei_workspace"},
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
	testWorkspaceUnixLaunchers(t, false, false)
}

func TestWorkspaceUnixLaunchersHostd(t *testing.T) {
	t.Run("enabled", func(t *testing.T) { testWorkspaceUnixLaunchers(t, true, false) })
	t.Run("disabled", func(t *testing.T) { testWorkspaceUnixLaunchers(t, true, true) })
}

func testWorkspaceUnixLaunchers(t *testing.T, installed, disabled bool) {
	t.Helper()
	shell := "sh"
	if runtime.GOOS == "windows" {
		shell = `C:\Program Files\Git\bin\sh.exe`
		if _, err := os.Stat(shell); err != nil {
			t.Skip("no POSIX shell")
		}
	}
	dir := t.TempDir()
	t.Setenv("HOME", filepath.ToSlash(dir))
	t.Setenv("WUWEI_HOSTD_DISABLE", "")
	if disabled {
		t.Setenv("WUWEI_HOSTD_DISABLE", "1")
	}
	if installed {
		bin := filepath.Join(dir, ".local", "bin")
		if err := os.MkdirAll(bin, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "wuwei-hostd"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "python3"), []byte("#!/bin/sh\nprintf '%s\\n' \"$3\" \"$5\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SHELL", "/bin/sh")
	for _, name := range []string{"codex", "claude", "agy"} {
		want := name + "\ntwo words"
		if installed && !disabled {
			want = "launch\n--agent\n" + name + "\n--\ntwo words"
		}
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
			cmd.Env = append(os.Environ(), "WUWEI_CLI_SOURCE="+env["WUWEI_CLI_SOURCE"], "WUWEI_HOSTD_DISABLE="+env["WUWEI_HOSTD_DISABLE"])
			data, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(data)) != want {
				t.Fatalf("launcher %s: got %q %v, want %q", name, data, err, want)
			}
		}
	}
}
