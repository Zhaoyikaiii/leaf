package hostclient_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wuwei.local/app/internal/hostclient"
	hostv1 "wuwei.local/app/internal/hostpb/wuwei/host/v1"
)

// TestLiveRustHostd exercises the compiled Rust wuwei-hostd binary end-to-end
// over real Protobuf/gRPC when WUWEI_HOSTD_LIVE=1 is set.
func TestLiveRustHostd(t *testing.T) {
	if os.Getenv("WUWEI_HOSTD_LIVE") != "1" {
		t.Skip("set WUWEI_HOSTD_LIVE=1 to run against compiled wuwei-hostd binary")
	}
	bin := os.Getenv("WUWEI_HOSTD_BIN")
	if bin == "" {
		bin = filepath.Join("..", "..", "bin", "wuwei-hostd.exe")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("wuwei-hostd binary not found at %s: %v", bin, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	client, err := hostclient.Dial(ctx, hostclient.Options{
		Binary:      bin,
		DialTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Dial live wuwei-hostd: %v", err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	info, err := client.GetHostInfo(ctx)
	if err != nil {
		t.Fatalf("GetHostInfo: %v", err)
	}
	if !info.HerdrEmbedded || info.MachineId == "" || info.HookEndpoint == "" {
		t.Fatalf("unexpected HostInfo: %+v", info)
	}
	t.Logf("HostInfo: machine=%s host=%s herdr_embedded=%v herdr=%s/%s clis=%d hook=%s",
		info.MachineId, info.Hostname, info.HerdrEmbedded, info.HerdrCoreName, info.HerdrVersion, len(info.InstalledClis), info.HookEndpoint)

	agents, err := client.ListAgents(ctx, &hostv1.ListAgentsRequest{IncludeUnmanaged: true})
	if err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	t.Logf("Discovered agents=%d machines=%d", len(agents.Agents), len(agents.Machines))

	caps, err := client.DiscoverCapabilities(ctx, &hostv1.DiscoverCapabilitiesRequest{
		Kind: hostv1.CapabilityKind_CAPABILITY_KIND_ALL,
		Root: filepath.Join("..", ".."),
	})
	if err != nil {
		t.Fatalf("DiscoverCapabilities: %v", err)
	}
	if len(caps.Catalogs) < 3 {
		t.Fatalf("expected codex/claude/agy catalogs, got %+v", caps.Catalogs)
	}
	for k, v := range caps.Catalogs {
		t.Logf("Capability catalog[%s]: servers=%v skills=%v", k, v.Servers, v.Skills)
	}

	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()
	stream, err := client.SubscribeEvents(streamCtx, &hostv1.SubscribeEventsRequest{IncludeUnmanaged: true})
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}

	if err := client.ReportHookEvent(ctx, &hostv1.ReportHookEventRequest{
		AgentId:   "codex-live-check",
		AgentKind: "codex",
		HookName:  "PreToolUse",
		ToolName:  "read_note",
		InputJson: `{"path":"README.md"}`,
	}); err != nil {
		t.Fatalf("ReportHookEvent: %v", err)
	}

	evCh := make(chan *hostv1.HostEvent, 4)
	go func() {
		for {
			resp, err := stream.Recv()
			if err != nil {
				return
			}
			if resp.GetEvent() != nil {
				evCh <- resp.GetEvent()
			}
		}
	}()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-evCh:
			if tool := ev.GetTool(); tool != nil && tool.ToolName == "read_note" && tool.Phase == "started" {
				t.Logf("Received live Hook ToolActivityEvent over gRPC stream: seq=%d agent=%s tool=%s", ev.Seq, ev.AgentId, tool.ToolName)
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for live Hook event over gRPC SubscribeEvents")
		}
	}
}
