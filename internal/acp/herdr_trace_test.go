package acp

import "testing"

func TestStripTerminalANSI(t *testing.T) {
	raw := "\x1b]0;title\x07\x1b[32m✓\x1b[0m step 1\r\nloading...\rready!\r\n\x1b[1;34mPR #1670\x1b[0m OK\n"
	got := StripTerminalANSI(raw)
	want := "✓ step 1\nready!\nPR #1670 OK"
	if got != want {
		t.Fatalf("StripTerminalANSI mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestCleanTraceOutput(t *testing.T) {
	raw := "\n\n  step 1   \n\n\n\n────────────────────────────────────────────────────\n  done  \n\n"
	got := CleanTraceOutput(raw)
	want := "  step 1\n\n────────────────────────\n  done"
	if got != want {
		t.Fatalf("CleanTraceOutput mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}
