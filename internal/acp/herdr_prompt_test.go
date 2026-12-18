package acp

import (
	"strings"
	"testing"
)

func TestHerdrPromptExcludesBearerToken(t *testing.T) {
	const sentinel = "review-only-placeholder-not-a-real-secret"
	manager := NewManager(Options{MCPInfo: func() *MCPInfo {
		return &MCPInfo{URL: "http://127.0.0.1:4318/mcp", Token: sentinel}
	}})
	defer manager.CloseAll()
	s := &cardSession{mcpCmd: "wuwei", vaultRoot: t.TempDir()}
	hint := manager.herdrMCPHintFor(s)
	prompt := buildPromptText("Summarize the open note", s.vaultRoot, hint, true, false, "", nil)
	if !strings.Contains(prompt, "WUWEI_MCP_TOKEN") || !strings.Contains(prompt, "http://127.0.0.1:4318/mcp") {
		t.Fatal("missing MCP connection instructions")
	}
	if strings.Contains(prompt, sentinel) {
		t.Error("Herdr first-turn prompt includes raw MCP credential even with sendContext disabled")
	}
}
