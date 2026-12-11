package mcpserver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPackagedOrcaLauncherFromMCP(t *testing.T) {
	profile, pathDir := t.TempDir(), t.TempDir()
	bundled := filepath.Join(profile, "Programs", "orca", "resources", "bin", "orca.exe")
	if err := os.MkdirAll(filepath.Dir(bundled), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundled, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", profile)
	t.Setenv("PATH", pathDir)
	t.Setenv("ORCA_DEV_REPO_ROOT", "")
	// The native Windows launcher sets this in the environment of its MCP bridge.
	t.Setenv("ORCA_CLI_COMMAND", "orca")
	if got := orcaExecutable(); got != bundled {
		t.Fatalf("host-launched MCP resolved %q, want %q", got, bundled)
	}
	t.Setenv("ORCA_CLI_COMMAND", "orca-ide")
	if got := orcaExecutable(); got != bundled {
		t.Fatalf("packaged alias resolved %q, want %q", got, bundled)
	}
	custom := filepath.Join(t.TempDir(), "orca.exe")
	t.Setenv("ORCA_CLI_COMMAND", custom)
	if got := orcaExecutable(); got != custom {
		t.Fatalf("explicit path resolved %q, want %q", got, custom)
	}
	t.Setenv("ORCA_CLI_COMMAND", "orca")
	if err := os.WriteFile(filepath.Join(pathDir, "orca.exe"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := orcaExecutable(); got != "orca.exe" {
		t.Fatalf("expected to use orca.exe on PATH, got %q", got)
	}
}
