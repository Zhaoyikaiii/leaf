package acp

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseAgyUsageJSON(t *testing.T) {
	sample := []byte(`{
	  "status":"SUCCESS",
	  "response":"Gemini Models\tWeekly Limit Remaining\t10%\t2026-12-19T06:53:31Z\n",
	  "command":{
	    "name":"usage",
	    "data":{
	      "groups":[
	        {
	          "name":"Gemini Models",
	          "description":"Gemini models group",
	          "buckets":[
	            {"id":"gemini-weekly","name":"Weekly Limit Remaining","description":"Refreshes in 33m","window":"weekly","remaining_fraction":0.1048,"reset_time":"2026-12-19T06:53:31Z"},
	            {"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.9076,"reset_time":"2026-12-19T10:00:17Z"}
	          ]
	        },
	        {
	          "name":"Claude and GPT models",
	          "buckets":[
	            {"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":1}
	          ]
	        }
	      ]
	    }
	  }
	}`)

	buckets, err := parseAgyUsageJSON(sample)
	if err != nil {
		t.Fatalf("parseAgyUsageJSON failed: %v", err)
	}
	if len(buckets) != 3 {
		t.Fatalf("expected 3 buckets, got %d", len(buckets))
	}
	if buckets[0].Group != "Gemini Models" || buckets[0].RemainingPercent == nil || *buckets[0].RemainingPercent != 10.5 {
		t.Fatalf("unexpected first bucket: %+v", buckets[0])
	}
	if buckets[1].RemainingPercent == nil || *buckets[1].RemainingPercent != 90.8 {
		t.Fatalf("unexpected second bucket: %+v", buckets[1])
	}
	if buckets[2].RemainingPercent == nil || *buckets[2].RemainingPercent != 100 {
		t.Fatalf("unexpected third bucket: %+v", buckets[2])
	}
}

func TestParseCodexSessionsDir(t *testing.T) {
	dir := t.TempDir()
	dayDir := filepath.Join(dir, "2026", "12", "19")
	if err := os.MkdirAll(dayDir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"timestamp":"2026-12-19T05:58:12.176Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":106075},"model_context_window":258400},"rate_limits":{"limit_id":"codex","plan_type":"pro","primary":{"used_percent":93.0,"window_minutes":10080,"resets_at":1797901363},"secondary":{"used_percent":20.0,"window_minutes":300,"resets_at":1797665000},"credits":{"has_credits":true,"unlimited":false,"balance":"47778.3504"}}}}`
	rollout := filepath.Join(dayDir, "rollout-test.jsonl")
	if err := os.WriteFile(rollout, []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	summary := parseCodexSessionsDir(dir, now)
	if !summary.found {
		t.Fatalf("expected codex session summary to be found")
	}
	if summary.plan != "pro" {
		t.Fatalf("expected plan pro, got %q", summary.plan)
	}
	if summary.credits != "47778.35" {
		t.Fatalf("expected formatted credits 47778.35, got %q", summary.credits)
	}
	if len(summary.buckets) != 2 {
		t.Fatalf("expected 2 rate limit buckets, got %d", len(summary.buckets))
	}
	if summary.buckets[0].Window != "weekly" || summary.buckets[0].RemainingPercent == nil || *summary.buckets[0].RemainingPercent != 7 {
		t.Fatalf("unexpected primary bucket: %+v", summary.buckets[0])
	}
	if summary.buckets[1].Window != "5h" || summary.buckets[1].RemainingPercent == nil || *summary.buckets[1].RemainingPercent != 80 {
		t.Fatalf("unexpected secondary bucket: %+v", summary.buckets[1])
	}
	if summary.tokensTotal != 106075 || summary.contextWindow != 258400 {
		t.Fatalf("unexpected token metrics: total=%d ctx=%d", summary.tokensTotal, summary.contextWindow)
	}
}
