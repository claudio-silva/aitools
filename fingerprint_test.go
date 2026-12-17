package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateOnlyWhatChanged(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, agentExecutables["codex"][0])
	repo := filepath.Join(home, "my-tools")
	stamp := time.Now().Add(-time.Hour)
	write := func(rel, content string) {
		t.Helper()
		writeFile(t, filepath.Join(repo, rel), content)
	}
	// touch gives every file a new time, as downloading a new commit does
	touch := func() {
		stamp = stamp.Add(time.Minute)
		filepath.Walk(repo, func(p string, _ os.FileInfo, _ error) error { return os.Chtimes(p, stamp, stamp) })
	}
	do := func(args ...string) {
		t.Helper()
		catalogs = map[string]*catalog{}
		if code := run(append(args, "-p", "codex")); code != 0 {
			t.Fatalf("%v: exit code %d", args, code)
		}
	}
	skills := filepath.Join(home, ".codex", "skills")
	mark := func() { // a local edit, which only a reinstall removes
		for _, s := range []string{"a", "b"} {
			writeFile(t, filepath.Join(skills, s, "SKILL.md"), "edited")
		}
		writeFile(t, filepath.Join(home, ".local", "share", "aitools", "mcp", "srv", "main.py"), "edited")
	}
	updated := func() string {
		out := ""
		for name, p := range map[string]string{
			"a": filepath.Join(skills, "a", "SKILL.md"), "b": filepath.Join(skills, "b", "SKILL.md"),
			"s": filepath.Join(home, ".local", "share", "aitools", "mcp", "srv", "main.py"),
		} {
			if readFile(p) != "edited" {
				out += name
			}
		}
		return out
	}

	write("skills/a/SKILL.md", skillMD("a"))
	write("skills/a/extra.md", "x")
	write("skills/b/SKILL.md", skillMD("b"))
	write("mcp/srv/main.py", "print(1)")
	write("mcp/srv/"+manifestName, `{"settings": {"command": "python3", "args": ["$SERVER_DIR/main.py"]}, "files": ["main.py"]}`)
	touch()
	if code := run([]string{"use", repo}); code != 0 {
		t.Fatal("use failed")
	}
	do("install", "--all")

	steps := []struct {
		name   string
		change func()
		want   string
	}{
		{"new times only", func() {}, ""},
		{"edited file", func() { write("skills/b/SKILL.md", skillMD("b")+"more") }, "b"},
		{"deleted file", func() { os.Remove(filepath.Join(repo, "skills/a/extra.md")) }, "a"},
		{"changed settings", func() {
			write("mcp/srv/"+manifestName, `{"settings": {"command": "python3", "args": ["$SERVER_DIR/main.py", "-v"]}, "files": ["main.py"]}`)
		}, "s"},
	}
	for _, step := range steps {
		mark()
		step.change()
		touch()
		do("update")
		if got := updated(); got != step.want {
			t.Errorf("%s: updated %q, want %q", step.name, got, step.want)
		}
	}
	if isFile(filepath.Join(skills, "a", "extra.md")) {
		t.Error("the deleted file is still installed")
	}

	// without a fingerprint, as after a sync: newer and different
	data := loadState()
	for i := range data.Installs {
		data.Installs[i].Fingerprint = ""
	}
	saveState(data)
	do("install", "a", "b")
	data = loadState()
	for i := range data.Installs {
		data.Installs[i].Fingerprint = ""
	}
	saveState(data)
	target := makeTarget("codex", "global", "", "a")
	stamp = time.Now().Add(time.Hour)
	touch()
	catalogs = map[string]*catalog{}
	cat := catalogFor(parseSource(repo))
	a, _ := findSkill(cat, "a")
	entry := findEntry(data.Installs, target.key("a"), "skill")
	if skillIsNewer(a, target, entry) {
		t.Error("an identical copy without a fingerprint counts as outdated")
	}
	write("skills/a/SKILL.md", skillMD("a")+"more")
	touch()
	if !skillIsNewer(a, target, entry) {
		t.Error("a changed skill without a fingerprint is not outdated")
	}
}
