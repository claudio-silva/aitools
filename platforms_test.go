package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeAgents makes exactly the given agents detectable: a PATH holding only
// their executables, and a HOME with no agent directories.
func fakeAgents(t *testing.T, names ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, n := range names {
		writeFile(t, filepath.Join(bin, n), "#!/bin/sh\n")
		chmodX(t, filepath.Join(bin, n))
	}
	t.Setenv("PATH", bin)
	agentCache = map[string]bool{}
	oldDirs, oldApps := agentSystemDirs, agentApps
	agentSystemDirs, agentApps = nil, nil
	t.Cleanup(func() {
		agentCache = map[string]bool{}
		agentSystemDirs, agentApps = oldDirs, oldApps
	})
}

func TestAgyAndGrokPaths(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "grok")
	cases := []struct{ platform, scope, skills, config string }{
		{"agy", "global", ".gemini/config/skills", ".gemini/config/mcp_config.json"},
		{"grok", "global", ".grok/skills", ".grok/config.toml"},
		{"agy", "local", "proj/.agents/skills", "proj/.agents/mcp_config.json"},
		{"grok", "local", "proj/.grok/skills", "proj/.grok/config.toml"},
	}
	project := filepath.Join(home, "proj")
	for _, c := range cases {
		skills, _ := platformPaths(c.platform, c.scope, project)
		if skills != filepath.Join(home, c.skills) {
			t.Errorf("%s %s skills = %s", c.platform, c.scope, skills)
		}
		if got := mcpConfigPath(c.platform, c.scope, project); got != filepath.Join(home, c.config) {
			t.Errorf("%s %s config = %s", c.platform, c.scope, got)
		}
	}
}

func TestGrokHomeAndCodexHome(t *testing.T) {
	home := isolate(t)
	custom := filepath.Join(home, "elsewhere")
	t.Setenv("GROK_HOME", custom)
	t.Setenv("CODEX_HOME", filepath.Join(home, "cx"))
	if skills, _ := platformPaths("grok", "global", ""); skills != filepath.Join(custom, "skills") {
		t.Errorf("grok skills = %s", skills)
	}
	if got := mcpConfigPath("codex", "global", ""); got != filepath.Join(home, "cx", "config.toml") {
		t.Errorf("codex config = %s", got)
	}
	target := makeTarget("grok", "global", "", "s")
	if got := expandVars("$GROK_HOME/agents/x.md", variablesFor(target), "test"); got != filepath.Join(custom, "agents", "x.md") {
		t.Errorf("$GROK_HOME = %s", got)
	}
}

func TestGrokMcpWritesToml(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "grok")
	cfg := mcpConfigPath("grok", "global", "")
	writeFile(t, cfg, "[cli]\nchannel = \"stable\"\n")
	writeServer("claude-code", cfg, "srv", map[string]any{"command": "/bin/srv", "env": map[string]any{"K": "v"}})
	if tomlCommand(readFile(cfg), "srv") != "/bin/srv" || !strings.Contains(readFile(cfg), "[cli]") {
		t.Errorf("config:\n%s", readFile(cfg))
	}
	_ = home
}

func TestAgyMcpWritesIntoEmptyFile(t *testing.T) {
	isolate(t)
	cfg := mcpConfigPath("agy", "global", "")
	writeFile(t, cfg, "")
	writeServer("claude-code", cfg, "srv", map[string]any{"command": "/bin/srv"})
	if configCommand(cfg, "srv") != "/bin/srv" {
		t.Errorf("config:\n%s", readFile(cfg))
	}
}

func TestAgentDetection(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "codex", "cursor-agent")
	if !agentInstalled("codex") || !agentInstalled("grok") || !grokDesktop() || grokTerminal() {
		t.Errorf("installed = %v", installedAgents())
	}
	fakeAgents(t, "agent")
	if agentInstalled("grok") {
		t.Error("grok detected through `agent`")
	}
	// the terminal agent's installer adds cursor-agent as a link to itself
	fakeAgents(t, "grok", "agent-host-2.0.21-macos-aarch64")
	os.Symlink("agent-host-2.0.21-macos-aarch64", filepath.Join(os.Getenv("PATH"), "cursor-agent"))
	if !grokTerminal() || grokDesktop() {
		t.Error("the terminal agent's cursor-agent counts as the desktop app")
	}
	// executables outside PATH, in ~/.local/bin, are found
	fakeAgents(t)
	writeFile(t, filepath.Join(home, ".local", "bin", "agy"), "")
	chmodX(t, filepath.Join(home, ".local", "bin", "agy"))
	agentCache = map[string]bool{}
	if !agentInstalled("agy") {
		t.Error("agy in ~/.local/bin not found")
	}
}

func TestDefaultPlatformsSkipAbsentNewAgents(t *testing.T) {
	isolate(t)
	fakeAgents(t, "grok")
	got := strings.Join(defaultPlatforms(platformOrder), ",")
	if got != "codex,claude-code,devin,grok" {
		t.Errorf("defaults = %s", got)
	}
	// an explicit --platform still targets an absent agent
	skill := Skill{Name: "s", Platforms: platformOrder}
	if p := platformsForSkill(skill, []string{"agy"}, true); len(p) != 1 || p[0] != "agy" {
		t.Errorf("explicit = %v", p)
	}
}

func TestSharedSkillDirAndAbsentAgent(t *testing.T) {
	isolate(t)
	dir := resolve(filepath.Join(t.TempDir(), ".agents", "skills", "s"))
	data := &stateData{Installs: []installEntry{
		{Kind: "skill", Skill: "s", Platform: "codex", Scope: "local", Project: "/p", SkillDir: dir},
		{Kind: "skill", Skill: "s", Platform: "agy", Scope: "local", Project: "/p", SkillDir: dir},
	}}
	removing := map[entryKey]bool{data.Installs[0].key(): true}
	fakeAgents(t, "codex", "agy")
	if !stillNeeded(data.Installs, dir, removing) {
		t.Error("shared dir removed while agy still uses it")
	}
	fakeAgents(t, "codex")
	if stillNeeded(data.Installs, dir, removing) {
		t.Error("shared dir kept for an agent that is not installed")
	}
	dropInstall(data, "s", Target{Platform: "codex", Scope: "local", Project: "/p"}, "skill")
	if dropped := dropOrphanedShares(data, dir); len(dropped) != 1 || dropped[0] != "agy" || len(data.Installs) != 0 {
		t.Errorf("dropped = %v, left = %v", dropped, data.Installs)
	}
}
