package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateReportsRetiredTools(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "claude")
	repo := overlapRepo(t)
	writeFile(t, filepath.Join(repo, "skills", "keep", "SKILL.md"), skillMD("keep"))
	code, out := output(t, "install", repo, "--all", "-p", "claude-code")
	check(t, code, out)
	skills := filepath.Join(home, ".claude", "skills")

	if _, out = output(t, "update"); strings.Contains(out, "no longer") {
		t.Errorf("nothing was retired:\n%s", out)
	}
	os.Rename(filepath.Join(repo, "skills", "s"), filepath.Join(repo, "skills", "renamed"))
	writeFile(t, filepath.Join(repo, "skills", "renamed", "SKILL.md"), skillMD("renamed"))
	os.RemoveAll(filepath.Join(repo, "mcp"))

	// without a terminal, update only says what to do
	for _, argv := range [][]string{{"update"}, {"update", "s", "m"}} {
		code, out = output(t, argv...)
		check(t, code, out, "no longer in the repository they were installed from:", "  s  claude-code  ", "  m (mcp)  claude-code  ",
			"aitools uninstall")
		has(t, true, filepath.Join(skills, "s", "SKILL.md"))
	}
	if _, out = output(t, "update", "keep"); strings.Contains(out, "no longer") {
		t.Errorf("update of another tool reports retired ones:\n%s", out)
	}
	if _, out = output(t, "update", "-p", "codex"); strings.Contains(out, "no longer") {
		t.Errorf("update of another platform reports retired tools:\n%s", out)
	}
	code, out = output(t, "update", "--yes", "-n")
	check(t, code, out, "no longer")
	has(t, true, filepath.Join(skills, "s", "SKILL.md"))
	code, out = output(t, "update", "--yes")
	check(t, code, out, "uninstalled s", "uninstalled m")
	has(t, false, filepath.Join(skills, "s"))
	has(t, true, filepath.Join(skills, "keep", "SKILL.md"))
	if n := len(loadState().Installs); n != 1 {
		t.Errorf("%d records left", n)
	}
}

func TestUnreadableToolsAreNotRetired(t *testing.T) {
	isolate(t)
	fakeAgents(t, "claude")
	repo := overlapRepo(t)
	writeFile(t, filepath.Join(repo, "skills", "keep", "SKILL.md"), skillMD("keep"))
	code, out := output(t, "install", repo, "s", "keep", "-p", "claude-code")
	check(t, code, out)
	// the skill is there, but broken
	writeFile(t, filepath.Join(repo, "skills", "s", "SKILL.md"), "---\nname: s\n---\n")
	if _, out = output(t, "update"); strings.Contains(out, "no longer") {
		t.Errorf("a broken skill is reported as retired:\n%s", out)
	}
	// the repository is not there
	os.Rename(repo, repo+"-moved")
	if _, out = output(t, "update", "--yes"); strings.Contains(out, "no longer") || strings.Contains(out, "uninstalled") {
		t.Errorf("tools of a missing repository are reported as retired:\n%s", out)
	}
	// another repository offers the tool
	os.Rename(repo+"-moved", repo)
	os.RemoveAll(filepath.Join(repo, "skills", "s"))
	code, out = output(t, "use", overlapRepo(t))
	check(t, code, out)
	if _, out = output(t, "update"); strings.Contains(out, "no longer") {
		t.Errorf("a tool of the default repository is reported as retired:\n%s", out)
	}
}
