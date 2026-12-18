package wuwei

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"wuwei.local/app/internal/acp"
)

// Opt-in live check. Only the new test shell touches the temporary vault.
// It exits on revocation or timeout. Never print or persist a bearer credential.
func TestLiveWorkspaceShell(t *testing.T) {
	if os.Getenv("WUWEI_TEST_WORKSPACE_SHELL") != "1" {
		t.Skip("set WUWEI_TEST_WORKSPACE_SHELL=1 with local Herdr installed")
	}
	h := testLibrary(t, map[string]string{"A.md": "# A", "B.md": "# B", "C.md": "# C"}, "", false)
	mux := http.NewServeMux()
	h.workspaceRoutes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, p, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(p)
	h.setMCPInfo(port, "unused")
	root := h.current.root
	a := WorkspaceGroupSnapshot{ID: "a", Name: "Alpha", Selected: true, ActiveNote: "A.md", Cards: []WorkspaceCardSnapshot{{Path: "A.md"}}}
	b := WorkspaceGroupSnapshot{ID: "b", Name: "Beta", ActiveNote: "B.md", Cards: []WorkspaceCardSnapshot{{Path: "B.md"}}}
	publish := func(groups ...WorkspaceGroupSnapshot) {
		if err := h.syncWorkspace(WorkspaceStateSnapshot{Root: root, Available: true, Groups: groups}); err != nil {
			t.Fatal(err)
		}
	}
	publish(a, b)
	dir := t.TempDir()
	script := filepath.Join(dir, "check.ps1")
	err = os.WriteFile(script, []byte(`
$ErrorActionPreference='Stop'
$log=Join-Path $PSScriptRoot 'result.txt'
foreach ($cli in 'codex','claude','agy') {
 $cmd=Get-Command $cli -ErrorAction Stop
 if ($cmd.Source -notlike '*\Wuwei\workspace-hostd\*' -and $cmd.Source -notlike '*\Wuwei\workspace-cli\*') { throw "missing workspace launcher" }
}
for ($i=0; $i -lt 70; $i++) {
 try {
  $view=Invoke-RestMethod -Uri $env:WUWEI_CONTEXT_URL -Headers @{Authorization="Bearer $env:WUWEI_MCP_TOKEN"} -TimeoutSec 3
  $result="$($view.group_id) $($view.active_note) $($view.cards.Count)"
 } catch {
  $result="HTTP $([int]$_.Exception.Response.StatusCode)"
 }
 Add-Content -LiteralPath $log -Value $result -Encoding ascii
 if ($result -eq "HTTP 401") {break}
 Start-Sleep -Milliseconds 200
}
`), 0600)
	if err != nil {
		t.Fatal(err)
	}
	mgr := h.ensureAgent()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	term, err := mgr.SpawnHerdr(ctx, acp.SpawnHerdrRequest{VaultRoot: root, GroupID: "a", Command: "powershell.exe", Name: "wuwei-context-test-" + strconv.Itoa(port), Args: []string{"-NoProfile", "-NonInteractive", "-File", script}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, v := range mgr.Herdr(root, "a").Terminals {
			if v.Address == term.Address && v.PID == term.PID && v.Name == term.Name {
				_ = mgr.KillHerdr(context.Background(), term.Address)
			}
		}
	}()
	wait := func(want string) {
		t.Helper()
		for {
			data, _ := os.ReadFile(filepath.Join(dir, "result.txt"))
			if strings.Contains(string(data), "B.md") {
				t.Fatal("read other workspace")
			}
			if strings.Contains(string(data), want) {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("expected %q got %q", want, data)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	wait("a A.md 1")
	a.ActiveNote = "C.md"
	a.Cards = append(a.Cards, WorkspaceCardSnapshot{Path: "C.md"})
	a.Selected, b.Selected = false, true
	publish(a, b)
	wait("a C.md 2")
	publish(b)
	wait("HTTP 401")
}
