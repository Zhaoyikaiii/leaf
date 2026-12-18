package acp

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLiveHerdrIntegration(t *testing.T) {
	if os.Getenv("WUWEI_TEST_LIVE_HERDR") != "1" {
		t.Skip("set WUWEI_TEST_LIVE_HERDR=1 to run against live local hc")
	}
	vault := t.TempDir()
	mgr := NewManager(Options{
		MCPTarget: func() (string, string, string, error) { return "wuwei", vault, "", nil },
		MCPInfo:   func() *MCPInfo { return &MCPInfo{URL: "http://127.0.0.1:4318/mcp", Port: 4318, VaultRoot: vault} },
	})
	defer mgr.CloseAll()

	st := mgr.Herdr(vault, "live-group")
	t.Logf("Herdr status: available=%v core=%s version=%s machines=%d scoped_terminals=%d templates=%d",
		st.Available, st.CoreName, st.Version, len(st.Machines), len(st.Terminals), len(st.Templates))
	if !st.Available || len(st.Machines) == 0 || len(st.Terminals) != 0 {
		t.Fatalf("expected live Herdr with 0 terminals in fresh vault group, got %+v", st)
	}
	ext, err := mgr.ExternalHerdr(vault, "live-group")
	if err != nil {
		t.Fatalf("ExternalHerdr failed: %v", err)
	}
	t.Logf("External terminals available to bind: %d", len(ext))

	// Test spawning a real local shell terminal in live-group, verifying it appears ONLY in live-group,
	// attaching interactively over framed OpenRPC, sending input bytes, resizing, and cleaning up.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	spawned, err := mgr.SpawnHerdr(ctx, SpawnHerdrRequest{VaultRoot: vault, GroupID: "live-group"})
	if err != nil {
		t.Fatalf("SpawnHerdr failed: %v", err)
	}
	t.Logf("Spawned local shell: %+v", spawned)
	defer func() { _ = mgr.KillHerdr(context.Background(), spawned.Address) }()

	if scoped := mgr.Herdr(vault, "live-group"); len(scoped.Terminals) != 1 || scoped.Terminals[0].Address != spawned.Address {
		t.Fatalf("expected spawned terminal in live-group, got %+v", scoped.Terminals)
	}
	if other := mgr.Herdr(vault, "other-group"); len(other.Terminals) != 0 {
		t.Fatalf("expected 0 terminals in other-group, got %+v", other.Terminals)
	}

	info, err := mgr.Start(ctx, StartRequest{CardID: "live-card", Terminal: spawned.Address, Provider: "herdr:shell"})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	frame, err := mgr.WatchHerdr(ctx, HerdrWatchRequest{
		CardID: info.CardID, Generation: info.Generation, WatchID: "w-live", Action: "open", Control: true, Cols: 90, Rows: 26,
	})
	if err != nil || frame.Cols != 90 || frame.Rows != 26 || !frame.CanControl {
		t.Fatalf("interactive open failed: frame=%+v err=%v", frame, err)
	}
	if _, err := mgr.WatchHerdr(ctx, HerdrWatchRequest{
		CardID: info.CardID, Generation: info.Generation, WatchID: "w-live", Action: "resize", Cols: 100, Rows: 30,
	}); err != nil {
		t.Fatalf("resize failed: %v", err)
	}
	if _, err := mgr.WatchHerdr(ctx, HerdrWatchRequest{
		CardID: info.CardID, Generation: info.Generation, WatchID: "w-live", Action: "input",
		Data: base64.StdEncoding.EncodeToString([]byte("echo WUWEI_LIVE_OK\r")),
	}); err != nil {
		t.Fatalf("input failed: %v", err)
	}

	var buf strings.Builder
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), "WUWEI_LIVE_OK") {
		f, err := mgr.WatchHerdr(ctx, HerdrWatchRequest{
			CardID: info.CardID, Generation: info.Generation, WatchID: "w-live", Action: "read",
		})
		if err != nil || f.Ended {
			t.Fatalf("read failed before output: frame=%+v err=%v buf=%q", f, err, buf.String())
		}
		if f.Data != "" {
			b, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil {
				t.Fatal(err)
			}
			buf.Write(b)
		}
	}
	if !strings.Contains(buf.String(), "WUWEI_LIVE_OK") {
		t.Fatalf("did not observe echoed output from live Windows terminal; got %q", buf.String())
	}
	t.Logf("Interactive Windows terminal roundtrip verified! Received %d bytes", buf.Len())

	// Also verify read-only observation on a remote machine terminal if present (e.g. workspace/*).
	for _, term := range ext {
		if term.Machine == "" {
			continue
		}
		rinfo, err := mgr.Start(ctx, StartRequest{CardID: "live-remote", Terminal: term.Address, Provider: "herdr:terminal"})
		if err != nil {
			t.Fatalf("attach remote %s failed: %v", term.Address, err)
		}
		rf, err := mgr.WatchHerdr(ctx, HerdrWatchRequest{
			CardID: rinfo.CardID, Generation: rinfo.Generation, WatchID: "w-remote", Action: "open",
		})
		if err != nil || rf.Cols <= 0 || rf.Rows <= 0 {
			t.Fatalf("observe remote %s failed: frame=%+v err=%v", term.Address, rf, err)
		}
		t.Logf("Remote Linux terminal %s (%s) observed live: %dx%d can_control=%v", term.Address, term.Machine, rf.Cols, rf.Rows, rf.CanControl)
		_, _ = mgr.WatchHerdr(ctx, HerdrWatchRequest{CardID: rinfo.CardID, Generation: rinfo.Generation, WatchID: "w-remote", Action: "close"})
		break
	}
}
