package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRulesCommand(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, agentExecutables["codex"][0], agentExecutables["claude-code"][0], agentExecutables["grok"][0])
	central := filepath.Join(home, "AGENTS.md")
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	codex := filepath.Join(home, ".codex", "AGENTS.md")
	grok := filepath.Join(home, ".grok", "AGENTS.md")
	do := func(want int, args ...string) {
		t.Helper()
		trashRun.started = false
		if code := run(append([]string{"rules"}, args...)); code != want {
			t.Fatalf("rules %v: exit code %d, want %d", args, code, want)
		}
	}
	do(1, "link") // no central file
	writeFile(t, central, "v1")
	writeFile(t, codex, "my own")
	do(1, "link")
	if present(claude) || readFile(codex) != "my own" {
		t.Fatal("a conflict did not stop the whole command")
	}
	do(0, "link", "--force", "--dry-run")
	if present(claude) {
		t.Fatal("dry run changed files")
	}
	do(0, "link", "--force")
	if !isSymlink(claude) || !isSymlink(codex) || readFile(codex) != "v1" || present(grok) {
		t.Fatal("not linked as expected")
	}
	if readFile(filepath.Join(trashDir(), "items", "001-AGENTS.md")) != "my own" {
		t.Error("the replaced file is not in the trash")
	}

	do(0, "copy")
	if isSymlink(claude) || isSymlink(codex) || readFile(claude) != "v1" || readFile(central) != "v1" {
		t.Fatal("links were not replaced with copies")
	}
	writeFile(t, central, "v2")
	do(0, "copy")
	if readFile(claude) != "v2" {
		t.Error("an unedited copy was not refreshed")
	}
	writeFile(t, claude, "edited here")
	writeFile(t, central, "v3")
	do(1, "copy")
	if readFile(claude) != "edited here" || readFile(codex) != "v2" {
		t.Error("an edited copy was replaced without --force")
	}

	// another name the agent accepts, and another central file
	os.Remove(claude)
	other := filepath.Join(home, "rules.md")
	writeFile(t, other, "other")
	alt := filepath.Join(home, ".claude", "AGENTS.md")
	os.Symlink(other, alt)
	do(0, "link", other, "-p", "claude-code")
	if present(claude) || loadConfig().RulesFile != other {
		t.Error("an existing link under another name was not recognized")
	}
	do(0, "unlink", "-p", "claude-code,codex")
	if present(alt) || readFile(codex) != "v2" || readFile(other) != "other" {
		t.Error("unlink must remove only links to the central file")
	}
	os.Symlink(other, alt)
	os.Remove(other)
	do(0, "unlink")
	if present(alt) {
		t.Error("a link to a missing central file was not removed")
	}
	do(1, "nonsense")
	do(0)
}
