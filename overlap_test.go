package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// output runs a command and returns its exit code and what it printed.
func output(t *testing.T, argv ...string) (int, string) {
	t.Helper()
	catalogs = map[string]*catalog{}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() {
		raw, _ := io.ReadAll(r)
		done <- string(raw)
	}()
	code := run(argv)
	os.Stdout, os.Stderr = stdout, stderr
	w.Close()
	return code, <-done
}

// overlapRepo is a repository with a skill "s" and an MCP server "m".
func overlapRepo(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "repo")
	writeFile(t, filepath.Join(root, "skills", "s", "SKILL.md"), skillMD("s"))
	writeFile(t, filepath.Join(root, "skills", "s", "ref", "a.md"), "a")
	writeFile(t, filepath.Join(root, "mcp", "m", manifestName), `{"settings": {"command": "npx", "args": ["-y", "m"]}}`)
	return root
}

func check(t *testing.T, code int, out string, want ...string) {
	t.Helper()
	if code != 0 {
		t.Errorf("exit code %d:\n%s", code, out)
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
}

func has(t *testing.T, want bool, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if present(p) != want {
			t.Errorf("present(%s) = %v", p, !want)
		}
	}
}

func TestInstallNamesOtherReaders(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "codex", "claude", "devin", "grok")
	repo := overlapRepo(t)
	code, out := output(t, "install", repo, "s", "m", "-p", "claude-code")
	check(t, code, out,
		"note: s is also available to devin and grok, because they also load skills from ~/.claude/skills",
		"note: m is also available to devin and grok, because they also load MCP servers from ~/.claude.json")
	// nothing to say when every reader was chosen, or when none is installed
	_, out = output(t, "install", repo, "s", "m", "-p", "claude-code,devin,grok")
	if strings.Contains(out, "also available") {
		t.Errorf("needless note:\n%s", out)
	}
	// Devin's setting turns the import off
	writeFile(t, filepath.Join(home, ".config", "devin", "config.json"), `{"read_config_from": {"claude": false}} // c`)
	fakeAgents(t, "claude", "devin")
	os.RemoveAll(filepath.Join(home, ".local"))
	os.RemoveAll(filepath.Join(home, ".claude"))
	code, out = output(t, "install", repo, "s", "-p", "claude-code")
	check(t, code, out)
	if strings.Contains(out, "also available") {
		t.Errorf("note about an import that is off:\n%s", out)
	}
}

func TestUninstallKeepsToolForOtherReaders(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "claude", "devin", "grok")
	repo := overlapRepo(t)
	output(t, "install", repo, "s", "m", "-p", "claude-code")

	code, out := output(t, "uninstall", "s", "m", "-p", "claude-code", "-n")
	check(t, code, out, "would keep s for devin", "would keep m for grok")
	has(t, true, filepath.Join(home, ".claude/skills/s/SKILL.md"))
	has(t, false, filepath.Join(home, ".config/devin/skills/s"), filepath.Join(home, ".grok/config.toml"))

	code, out = output(t, "uninstall", "s", "m", "-p", "claude-code")
	check(t, code, out, "kept s for devin", "kept s for grok", "kept m for devin", "kept m for grok")
	has(t, false, filepath.Join(home, ".claude/skills/s"))
	has(t, true, filepath.Join(home, ".config/devin/skills/s/ref/a.md"), filepath.Join(home, ".grok/skills/s/SKILL.md"))
	if configHasServer(filepath.Join(home, ".claude.json"), "m") {
		t.Error("m is still in Claude Code's config")
	}
	if got := readServerSettings(filepath.Join(home, ".grok", "config.toml"), "m"); got["command"] != "npx" {
		t.Errorf("grok's m = %v", got)
	}
	if strings.Contains(out, "still available") {
		t.Errorf("claude-code should not find it:\n%s", out)
	}

	// the copies are ordinary installs
	code, out = output(t, "update", repo)
	check(t, code, out, "nothing to update")
	writeFile(t, filepath.Join(repo, "skills", "s", "ref", "a.md"), "b")
	code, out = output(t, "update", repo)
	check(t, code, out, "updated s → devin", "updated s → grok")
	code, out = output(t, "uninstall", "s", "m")
	check(t, code, out)
	has(t, false, filepath.Join(home, ".config/devin/skills/s"), filepath.Join(home, ".grok/skills/s"))
	if n := len(loadState().Installs); n != 0 {
		t.Errorf("%d records left", n)
	}
}

func TestUninstallWithoutPlatformRemovesEverywhere(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "claude", "devin", "grok")
	output(t, "install", overlapRepo(t), "s", "-p", "claude-code")
	code, out := output(t, "uninstall", "s")
	check(t, code, out)
	has(t, false, filepath.Join(home, ".claude/skills/s"), filepath.Join(home, ".config/devin/skills/s"), filepath.Join(home, ".grok/skills/s"))
}

func TestUninstallSaysWhoStillFindsIt(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "claude", "devin")
	repo := overlapRepo(t)
	output(t, "install", repo, "s", "-p", "claude-code,devin")
	code, out := output(t, "uninstall", "s", "-p", "devin")
	check(t, code, out, "note: s is still available to devin, because it also loads skills from ~/.claude/skills")
	has(t, true, filepath.Join(home, ".claude/skills/s"))
	code, out = output(t, "uninstall", "s", "-p", "devin")
	check(t, code, out, "s is not installed for devin (global), which loads it from ~/.claude/skills, where it is installed for claude-code")
}

func TestUninstallAsksWhenAnAgentLosesTheTool(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "claude", "devin")
	output(t, "install", overlapRepo(t), "s", "-p", "claude-code")
	// something else has the name in Devin's own folder
	writeFile(t, filepath.Join(home, ".config/devin/skills/s/notes.txt"), "x")
	code, out := output(t, "uninstall", "s", "-p", "claude-code")
	if code == 0 || !strings.Contains(out, "uninstalling s also removes it from devin, which loads it from ~/.claude/skills") || !strings.Contains(out, "--yes") {
		t.Errorf("code %d:\n%s", code, out)
	}
	has(t, true, filepath.Join(home, ".claude/skills/s/SKILL.md"))
	code, out = output(t, "uninstall", "s", "-p", "claude-code", "--yes")
	check(t, code, out)
	has(t, false, filepath.Join(home, ".claude/skills/s"))
	if code, _ := output(t, "install", "s", "--yes"); code == 0 {
		t.Error("--yes accepted by install")
	}
}

func TestProjectInstallForCodexAlone(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "codex", "agy", "grok")
	repo := overlapRepo(t)
	project := filepath.Join(home, "p")
	os.MkdirAll(project, 0o755)
	shared, own := filepath.Join(project, ".agents/skills/s"), filepath.Join(project, ".codex/skills/s")

	// .agents/skills would give it to agy and grok as well
	code, out := output(t, "install", repo, "s", "-l", "-C", project, "-p", "codex")
	check(t, code, out)
	has(t, true, own)
	has(t, false, shared)
	if strings.Contains(out, "also available") {
		t.Errorf("unexpected note:\n%s", out)
	}
	// agy needs the shared folder; Codex would list two copies, so it joins
	code, out = output(t, "install", repo, "s", "-l", "-C", project, "-p", "agy")
	check(t, code, out)
	has(t, true, shared)
	has(t, false, own)
	// and leaves it again when agy should not find the tool
	code, out = output(t, "uninstall", "s", "-l", "-C", project, "-p", "agy")
	check(t, code, out, "kept s for codex (local)", "kept s for grok (local)")
	has(t, true, own, filepath.Join(project, ".grok/skills/s"))
	has(t, false, shared)
	code, out = output(t, "installed", "-l", "-C", project)
	check(t, code, out, "(in ")

	// with nobody else to keep it from, the documented folder is used
	fakeAgents(t, "codex")
	other := filepath.Join(home, "q")
	os.MkdirAll(other, 0o755)
	code, out = output(t, "install", repo, "s", "-l", "-C", other, "-p", "codex")
	check(t, code, out)
	has(t, true, filepath.Join(other, ".agents/skills/s"))
}

func TestUninstallFromSharedFolderWithoutAlternative(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "codex", "agy")
	project := filepath.Join(home, "p")
	os.MkdirAll(project, 0o755)
	output(t, "install", overlapRepo(t), "s", "-l", "-C", project, "-p", "codex,agy")
	code, out := output(t, "uninstall", "s", "-l", "-C", project, "-p", "codex")
	check(t, code, out, "still used by another install", "still available to codex")
	has(t, true, filepath.Join(project, ".agents/skills/s"))
}

func TestGrokMcpConfigFollowsTheDesktopApp(t *testing.T) {
	home := isolate(t)
	repo := overlapRepo(t)
	own, shared := filepath.Join(home, ".grok/config.toml"), filepath.Join(home, ".cursor/mcp.json")
	fakeAgents(t, "grok")
	output(t, "install", repo, "m", "-p", "grok")
	if !configHasServer(own, "m") || configHasServer(shared, "m") {
		t.Error("without the desktop app, m belongs in the terminal agent's config")
	}
	// the desktop app reads only the other one
	fakeAgents(t, "grok", "cursor")
	code, out := output(t, "update", repo)
	check(t, code, out, "move m from ~/.grok/config.toml to ~/.cursor/mcp.json", "agent sessions that are already running")
	if configHasServer(own, "m") || !configHasServer(shared, "m") {
		t.Error("m did not move to the config both read")
	}
	code, out = output(t, "update", repo)
	check(t, code, out, "nothing to update")
}

func TestUpdateDoesNotMoveOntoForeignTools(t *testing.T) {
	home := isolate(t)
	repo := overlapRepo(t)
	shared := filepath.Join(home, ".cursor/mcp.json")
	fakeAgents(t, "grok")
	output(t, "install", repo, "m", "-p", "grok")
	writeFile(t, shared, `{"mcpServers": {"m": {"command": "mine"}}}`)
	fakeAgents(t, "grok", "cursor")
	code, out := output(t, "update", repo)
	check(t, code, out, "nothing to update")
	if configCommand(shared, "m") != "mine" {
		t.Error("update replaced a server aitools did not install")
	}
}

func TestSyncMovesCursorInstalls(t *testing.T) {
	src, dst := newHost(t, "grok"), newHost(t, "grok")
	src.use()
	installSkill(t, "grok", "s", map[string]string{"SKILL.md": "new"}, nil)
	dst.use()
	installSkill(t, "grok", "s", map[string]string{"SKILL.md": "old"}, nil)
	os.MkdirAll(dst.path(".cursor/skills"), 0o755)
	os.Rename(dst.path(".grok/skills/s"), dst.path(".cursor/skills/s"))
	data := loadState()
	data.Installs[0].Platform, data.Installs[0].SkillDir = "cursor", resolve(dst.path(".cursor/skills/s"))
	saveState(data)
	apply(dst, export(src, dst, "skill"), modeMerge, false)
	has(t, false, dst.path(".cursor/skills/s"))
	if readFile(dst.path(".grok/skills/s/SKILL.md")) != "new" {
		t.Error("the skill was not synced to Grok's folder")
	}
	if n := len(loadState().Installs); n != 1 {
		t.Errorf("%d records", n)
	}
}

func TestCursorInstallsBecomeGrok(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "grok", "cursor", "devin")
	repo := overlapRepo(t)
	output(t, "install", repo, "s", "m", "-p", "grok")
	// rewrite the records as an earlier version left them for Cursor
	asCursor := func(alsoGrok bool) {
		os.MkdirAll(filepath.Join(home, ".cursor/skills"), 0o755)
		if err := copyTree(filepath.Join(home, ".grok/skills/s"), filepath.Join(home, ".cursor/skills/s")); err != nil {
			t.Fatal(err)
		}
		data := loadState()
		for _, e := range data.Installs {
			c := e
			c.Platform = "cursor"
			if c.kind() == "skill" {
				c.SkillDir = resolve(filepath.Join(home, ".cursor/skills/s"))
			} else if alsoGrok {
				continue
			}
			data.cursorCopies = append(data.cursorCopies, c)
		}
		if !alsoGrok {
			data.Installs = nil
			os.RemoveAll(filepath.Join(home, ".grok/skills/s"))
		}
		saveState(data)
	}

	asCursor(false)
	code, out := output(t, "installed")
	check(t, code, out, "(in ~/.cursor/skills)")
	if strings.Contains(strings.ReplaceAll(out, ".cursor", ""), "cursor") {
		t.Errorf("cursor is still listed:\n%s", out)
	}
	code, out = output(t, "update", repo)
	check(t, code, out, "kept s for devin")
	has(t, true, filepath.Join(home, ".grok/skills/s/SKILL.md"), filepath.Join(home, ".config/devin/skills/s/SKILL.md"))
	has(t, false, filepath.Join(home, ".cursor/skills/s"))
	if strings.Contains(readFile(stateFile()), `"cursor"`) {
		t.Error("a record still names cursor")
	}

	// a copy next to Grok's own goes away with it
	asCursor(true)
	code, out = output(t, "uninstall", "s", "-p", "cursor,devin")
	check(t, code, out)
	has(t, false, filepath.Join(home, ".cursor/skills/s"), filepath.Join(home, ".grok/skills/s"), filepath.Join(home, ".config/devin/skills/s"))
}

func TestManifestCursorVariants(t *testing.T) {
	isolate(t)
	m := parseSkillManifest(map[string]any{"platforms": []any{"cursor", "codex"}, "files": []any{
		map[string]any{"from": "a", "platforms": []any{"cursor"}},
		map[string]any{"from": "b", "platforms": []any{"grok"}},
	}}, "x")
	if strings.Join(m.platforms, ",") != "codex,grok" || len(m.install) != 1 || m.install[0].from != "b" {
		t.Errorf("manifest = %+v", m)
	}
	m = parseSkillManifest(map[string]any{"files": []any{map[string]any{"from": "a", "platforms": []any{"cursor"}}}}, "x")
	if len(m.install) != 1 || m.install[0].platforms[0] != "grok" {
		t.Errorf("manifest = %+v", m)
	}
}

func TestInstalledListsToolsFoundElsewhere(t *testing.T) {
	isolate(t)
	fakeAgents(t, "claude", "devin")
	output(t, "install", overlapRepo(t), "s", "m", "-p", "claude-code")
	code, out := output(t, "installed")
	check(t, code, out, "+ from ~/.claude/skills: s", "+ from ~/.claude.json: m")
}

// --- the README's map -------------------------------------------------------------

var platformTitles = map[string]string{
	"codex": "Codex", "claude-code": "Claude Code", "devin": "Devin", "agy": "Antigravity", "grok": "Grok Build",
}

// mapTable renders the map of one kind of tool as a Markdown table.
func mapTable(kind string) string {
	head, rule := "| Location |", "| --- |"
	for _, p := range platformOrder {
		head += " " + platformTitles[p] + " |"
		rule += " :---: |"
	}
	lines := []string{head, rule}
	project := filepath.Join(homeDir(), "p")
	for _, scope := range []string{"global", "local"} {
		pl := places{kind, scope, project}
		var rows []string
		add := func(places []string) {
			for _, place := range places {
				if !hasPlace(rows, place) {
					rows = append(rows, place)
				}
			}
		}
		for _, p := range platformOrder {
			add(pl.homes(p))
		}
		for _, p := range platformOrder {
			for _, part := range pl.readers(p) {
				add(part)
			}
		}
		for _, place := range rows {
			name := strings.Replace(strings.Replace(place, project+"/", "", 1), homeDir(), "~", 1)
			if scope == "local" {
				name = "<project>/" + name
			}
			line := "| `" + name + "` |"
			for _, p := range platformOrder {
				line += " " + mapCell(pl, p, place) + " |"
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func mapCell(pl places, platform, place string) string {
	reach, parts := pl.reach(platform, place), pl.readers(platform)
	if reach == 0 {
		return "➖"
	}
	cell := "👁️"
	if hasPlace(pl.homes(platform), place) {
		cell = "🏠"
	}
	switch {
	case reach == len(parts):
		return cell
	case hasPlace(parts[0], place):
		return cell + " terminal"
	}
	return cell + " desktop"
}

func TestReadmeMap(t *testing.T) {
	readme := readFile("README.md")
	isolate(t)
	fakeAgents(t, "grok", "cursor")
	for _, kind := range []string{"skill", "mcp"} {
		if table := mapTable(kind); !strings.Contains(readme, table) {
			t.Errorf("README.md lacks the current %s map:\n%s", kind, table)
		}
	}
}

func TestInstalledInTheHomeDirectory(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "claude")
	repo := overlapRepo(t)
	t.Chdir(home)
	code, out := output(t, "install", repo, "s", "m", "-p", "claude-code")
	check(t, code, out)

	// the home directory is not a project: its agent folders are the global ones
	code, out = output(t, "installed")
	check(t, code, out, "◉ s", "◉ m")
	if strings.Contains(out, "Project") || strings.Contains(out, "◎") {
		t.Errorf("the home directory is listed as a project:\n%s", out)
	}
	for _, argv := range [][]string{{"installed", "--local"}, {"install", repo, "s", "--local"}} {
		if code, out := output(t, argv...); code == 0 || !strings.Contains(out, "home directory is not a project") {
			t.Errorf("%v: %d\n%s", argv, code, out)
		}
	}

	// a named tool leaves out the other kind
	code, out = output(t, "installed", "m")
	check(t, code, out, "◉ m")
	if strings.Contains(out, "Skills") {
		t.Errorf("skills are listed for an MCP server:\n%s", out)
	}
	code, out = output(t, "installed", "s")
	check(t, code, out, "◉ s")
	if strings.Contains(out, "MCP servers") {
		t.Errorf("MCP servers are listed for a skill:\n%s", out)
	}
}
