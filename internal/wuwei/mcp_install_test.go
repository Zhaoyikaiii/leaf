package wuwei

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func testMCPDirs(base, goos string) mcpConfigDirs {
	return mcpConfigDirs{
		goos:      goos,
		homeDir:   func() (string, error) { return base, nil },
		configDir: func() (string, error) { return filepath.Join(base, "AppData", "Roaming"), nil },
	}
}

func readMCPFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestInstallMCPClientFresh(t *testing.T) {
	const cli, root, model = `C:\Program Files\Wuwei.exe`, `D:\My "Notes"\课程`, "/models/BGE small"
	for _, tc := range []struct{ client, goos, path string }{
		{"claude-code", "windows", ".claude.json"},
		{"cursor", "linux", ".cursor/mcp.json"},
		{"claude-desktop", "darwin", "Library/Application Support/Claude/claude_desktop_config.json"},
		{"claude-desktop", "windows", "AppData/Roaming/Claude/claude_desktop_config.json"},
		{"claude-desktop", "linux", ".config/Claude/claude_desktop_config.json"},
		{"codex", "darwin", ".codex/config.toml"},
	} {
		t.Run(tc.client+"/"+tc.goos, func(t *testing.T) {
			base := t.TempDir()
			got, err := testMCPDirs(base, tc.goos).install(tc.client, " "+cli+" ", root+" ", model)
			path := filepath.Join(base, tc.path)
			if err != nil || got != (MCPInstallResult{Client: tc.client, ConfigPath: path}) {
				t.Fatalf("install = %+v, %v, want %s", got, err, path)
			}
			if _, err := os.Stat(path + ".wuwei.bak"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected backup: %v", err)
			}
			raw := readMCPFile(t, path)
			if !strings.HasSuffix(raw, "\n") {
				t.Fatalf("missing final newline: %q", raw)
			}
			var config map[string]any
			key := "mcpServers"
			if tc.client == "codex" {
				key = "mcp_servers"
				if err := toml.Unmarshal([]byte(raw), &config); err != nil {
					t.Fatal(err)
				}
			} else {
				if !strings.HasPrefix(raw, "{\n  \"mcpServers\": {\n") {
					t.Fatalf("expected indented JSON, got %q", raw)
				}
				if err := json.Unmarshal([]byte(raw), &config); err != nil {
					t.Fatal(err)
				}
			}
			server := map[string]any{"command": cli, "args": []any{"mcp", "-root", root, "-model", model}}
			if !reflect.DeepEqual(config, map[string]any{key: map[string]any{"wuwei": server}}) {
				t.Fatalf("unexpected config: %s", raw)
			}
		})
	}
}

func TestInstallMCPClientJSONUpdate(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, ".claude.json")
	const before = `{"id":9007199254740993,"prefs":{"auto":true},"mcpServers":{"other":{"env":{"LANG":"zh"}},"wuwei":{"url":"old"}}}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	dirs := testMCPDirs(base, "linux")
	got, err := dirs.install("claude-code", "wuwei", "/vault", "")
	if err != nil || got.BackupPath != path+".wuwei.bak" || readMCPFile(t, got.BackupPath) != before {
		t.Fatalf("backup = %+v, %v", got, err)
	}
	raw := readMCPFile(t, path)
	var cfg map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&cfg); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"id":    json.Number("9007199254740993"),
		"prefs": map[string]any{"auto": true},
		"mcpServers": map[string]any{
			"other": map[string]any{"env": map[string]any{"LANG": "zh"}},
			"wuwei": map[string]any{"command": "wuwei", "args": []any{"mcp", "-root", "/vault"}},
		},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("unexpected config: %s", raw)
	}
	if _, err := dirs.install("claude-code", "wuwei", "/next", ""); err != nil || readMCPFile(t, got.BackupPath) != raw {
		t.Fatalf("backup did not rotate: %v", err)
	}
}

func TestInstallMCPClientInvalidJSON(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, ".claude.json")
	for _, before := range []string{"", "{", "null", "[]", "{} {}", "{} garbage", `{"mcpServers":[]}`, `{"mcpServers":null}`} {
		if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := testMCPDirs(base, "linux").install("claude-code", "cli", "/vault", "")
		if err == nil || !strings.Contains(err.Error(), "JSON") || readMCPFile(t, path) != before {
			t.Fatalf("expected unchanged invalid JSON %q, got %v", before, err)
		}
		if _, err := os.Stat(path + ".wuwei.bak"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected backup for %q: %v", before, err)
		}
	}
}

func TestInstallMCPClientBackupFailure(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, ".claude.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".wuwei.bak", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := testMCPDirs(base, "linux").install("claude-code", "cli", "/vault", ""); err == nil || readMCPFile(t, path) != "{}" {
		t.Fatalf("expected failed backup to leave config unchanged, got %v", err)
	}
	if files, err := os.ReadDir(base); err != nil || len(files) != 2 {
		t.Fatalf("unexpected temporary files: %v, %v", files, err)
	}
}

func TestInstallMCPClientCodex(t *testing.T) {
	const prefix = "# User preferences\nmodel = 'local'\nnotes = '''\n[mcp_servers.wuwei]\n'''\n\n[mcp_servers.other]\ncommand = 'keep' # comment\n"
	const header = "[mcp_servers.wuwei]\n"
	const body = "command = \"cli\"\nargs = [\"mcp\",\"-root\",\"/vault\"]\n"
	const suffix = "\n# User skills\n[[skills.config]]\npath = 'skills'\n[features]\nflag = true"
	for _, tc := range []struct{ name, before, after string }{
		{"append", prefix, prefix + "\n" + header + body},
		{"no newline", "# keep", "# keep\n\n" + header + body},
		{"middle", prefix + header + "command = 'old'\nargs = [\n 'something',\n]\nenabled = false\n" + suffix, prefix + header + body + suffix},
		{"last", prefix + header + "url = 'old'", prefix + header + body},
		{"header only", header[:len(header)-1], header + body},
		{"quoted", "[mcp_servers.'wuwei'] # keep\nurl = 'old'\n[other]\n", "[mcp_servers.'wuwei'] # keep\n" + body + "[other]\n"},
		{"CRLF", strings.ReplaceAll(header+"command = 'old'\n"+suffix, "\n", "\r\n"), strings.ReplaceAll(header+body+suffix, "\n", "\r\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			path := filepath.Join(base, ".codex", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.before), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := testMCPDirs(base, "linux").install("codex", "cli", "/vault", "")
			if err != nil || got.BackupPath != path+".wuwei.bak" || readMCPFile(t, got.BackupPath) != tc.before {
				t.Fatalf("backup = %+v, %v", got, err)
			}
			if raw := readMCPFile(t, path); raw != tc.after {
				t.Fatalf("got %q, want %q", raw, tc.after)
			}
		})
	}
}

func TestInstallMCPClientValidation(t *testing.T) {
	base := t.TempDir()
	for _, tc := range []struct{ client, cli, root string }{
		{"generic", "cli", "/vault"}, {"cursor", "  ", "/vault"}, {"codex", "cli", "\t"},
	} {
		if _, err := testMCPDirs(base, "linux").install(tc.client, tc.cli, tc.root, ""); err == nil {
			t.Fatalf("accepted invalid input: %+v", tc)
		}
	}
	if files, err := os.ReadDir(base); err != nil || len(files) != 0 {
		t.Fatalf("unexpected files: %v, %v", files, err)
	}
}
