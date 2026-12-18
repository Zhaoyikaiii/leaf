package acp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCapabilityScopes(t *testing.T) {
	cfg := CleanConfig(Config{Capabilities: []CapabilityRule{
		{Root: "a", Group: "g", Agent: "codex", Skills: "off"},
		{Root: "a", Group: "g", MCP: "default"},
		{Agent: "codex", MCP: "only", Servers: []string{"docs"}, Tools: map[string][]string{"docs": {"lookup"}}},
		{Root: "b", Group: "g", Workspace: "off", Skills: "except", SkillNames: []string{"unrelated"}},
		{Workspace: "metadata", Skills: "only", SkillNames: []string{"review"}},
		{Root: "a", Workflow: "flow", Node: "step", Agent: "codex", Skills: "default"},
	}})
	rules, err := cfg.launchRules("a", "g", "", "", "")
	var resolved map[string]CapabilityRule
	if err != nil || json.Unmarshal([]byte(rules), &resolved) != nil || strings.Contains(rules, "unrelated") {
		t.Fatalf("%s %v", rules, err)
	}
	if r := resolved["codex"]; r.Workspace != "metadata" || r.Skills != "off" || r.MCP != "" || len(r.Tools) > 0 {
		t.Fatal(r)
	}
	if resolved["claude"].Skills != "only" || resolved["agy"].Skills != "" {
		t.Fatal(resolved)
	}
	rules, err = cfg.launchRules("a", "", "flow", "step", "codex.exe")
	if err != nil || !strings.Contains(rules, "lookup") || strings.Contains(rules, "skills") || strings.Contains(rules, "workspace") {
		t.Fatalf("%s %v", rules, err)
	}
	if r := cfg.capabilitiesFor("a", "", "codex", "other", "step"); r.Skills != "only" {
		t.Fatal(r)
	}
	for _, r := range []CapabilityRule{{MCP: "bad"}, {Group: "missing-root"}, {Skills: "except", SkillNames: []string{"a)"}}, {MCP: "only", Tools: map[string][]string{"docs": {"lookup"}}}} {
		if (Config{Capabilities: []CapabilityRule{r}}).ValidateCapabilities() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestCapabilityCatalogAndLaunchers(t *testing.T) {
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python.exe"
	}
	if _, err := exec.LookPath(python); err != nil {
		t.Skip("no Python")
	}
	if exec.Command(python, "-I", "-c", "import tomllib").Run() != nil {
		t.Skip("requires Python 3.11")
	}
	parent := t.TempDir()
	home := filepath.Join(parent, "vault")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WUWEI_MCP_URL", "http://127.0.0.1:12345/mcp/workspace")
	write := func(name, body string) {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".codex/config.toml", "[mcp_servers.wuwei]\ncommand='wuwei'\n[mcp_servers.docs]\ncommand='fake'\nenabled_tools=['lookup']\n[mcp_servers.extra]\ncommand='fake'\n[[skills.config]]\nname='existing'\nenabled=false\n")
	write("../.agents/skills/unrelated/SKILL.md", "outside the project")
	write(".agents/skills/folder/SKILL.md", "---\nname: deploy\n---\n")
	write(".claude/skills/review/SKILL.md", "test")
	write(".claude/.claude.json", `{"mcpServers":{"docs":{"command":"fake","env":{"TEST":"private-value"}},"wuwei":{"command":"wuwei"}}}`)
	write(".gemini/config/mcp_config.json", `{"mcpServers":{"other":{"command":"fake"}}}`)
	cat, err := DiscoverCapabilities(t.Context(), "mcp", home)
	if err != nil || strings.Join(cat["codex"].Servers, ",") != "docs,extra" || strings.Join(cat["claude"].Servers, ",") != "docs" || len(cat["agy"].Servers) != 1 {
		t.Fatalf("catalog: %+v, %v", cat, err)
	}
	skills, err := DiscoverCapabilities(t.Context(), "skill", home)
	if err != nil || strings.Join(skills["codex"].Skills, ",") != "deploy" || len(skills["claude"].Servers) > 0 || len(cat["codex"].Skills) > 0 {
		t.Fatalf("skill catalog: %v %v", skills, err)
	}
	test := `
r = {"mcp":"only","servers":["docs","wuwei"],"tools":{"docs":["lookup","write"]},"skills":"only","skill_names":["review"]}
args = codex_args(r, True)
assert 'mcp_servers.docs.enabled_tools=["lookup"]' in args
assert "mcp_servers.wuwei.enabled=false" in args and "mcp_servers.extra.enabled=false" in args
assert any("wuwei_workspace=" in a for a in args)
assert any("deploy" in a and "existing" in a for a in args)
assert not any("wuwei_workspace=" in a for a in codex_args(dict(r,workspace="off"),True))
assert not any("wuwei_workspace=" in a for a in codex_args(r,False))
with tempfile.TemporaryDirectory() as d:
    args = claude_args(dict(r,skills="except"),True,d)
    assert "--strict-mcp-config" in args and "private-value" not in str(args)
    assert "Skill(review *)" in str(args)
    assert set(json.loads((Path(d)/"mcp.json").read_text())["mcpServers"]) == {"wuwei_workspace","docs"}
    assert "--disable-slash-commands" in claude_args({"skills":"off"},False,d)
`
	cmd := exec.Command(python, "-I", "-c", "__file__='wuwei_cli.py'\n__name__='unit'\n"+workspaceCLI+test)
	cmd.Dir = home
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("launcher: %v %s", err, data)
	}
}
