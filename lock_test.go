package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// lockTest is a Git host with a repository of a skill "s" and an MCP server
// "m" with a secret, and a project that machines share.
type lockTest struct {
	t       *testing.T
	dir     string
	git     func(repo string, args ...string) string
	config  string
	project string
}

const lockRepo = "git@work-alias:acme/tools"

func newLockTest(t *testing.T) *lockTest {
	dir, git := gitHost(t)
	l := &lockTest{t: t, dir: dir, git: git, project: filepath.Join(resolve(t.TempDir()), "project")}
	l.config = readFile(filepath.Join(homeDir(), ".gitconfig"))
	os.MkdirAll(l.project, 0o755)
	writeFile(t, l.repo("skills/s/SKILL.md"), skillMD("s"))
	writeFile(t, l.repo("skills/s/v.txt"), "1")
	writeFile(t, l.repo("mcp/m/aitools.json"), `{"settings": {"command": "npx", "args": ["m"], "env": {"M_KEY": "$M_KEY"}}}`)
	git("acme/tools", "init", "-q")
	l.commit()
	return l
}

func (l *lockTest) repo(path string) string { return filepath.Join(l.dir, "acme", "tools", path) }

func (l *lockTest) commit() string {
	l.git("acme/tools", "add", "-A")
	l.git("acme/tools", "commit", "-qm", "c")
	return l.git("acme/tools", "rev-parse", "HEAD")
}

// machine switches to a computer with the given agents; home "" is a new one.
func (l *lockTest) machine(home string, agents ...string) string {
	l.t.Helper()
	path := os.Getenv("PATH")
	git, err := exec.LookPath("git")
	if err != nil {
		l.t.Fatal(err)
	}
	if home == "" {
		home = resolve(l.t.TempDir())
		writeFile(l.t, filepath.Join(home, ".gitconfig"), l.config)
	}
	l.t.Setenv("HOME", home)
	l.t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	l.t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	fakeAgents(l.t, agents...)
	wrapper := filepath.Join(os.Getenv("PATH"), "git")
	writeFile(l.t, wrapper, "#!/bin/sh\nPATH='"+path+"' exec '"+git+"' \"$@\"\n")
	chmodX(l.t, wrapper)
	trashRun.started = false
	refreshed = map[string]bool{}
	return home
}

// clone makes the project look freshly cloned: only the lock files are there.
func (l *lockTest) clone() {
	entries, _ := os.ReadDir(l.project)
	for _, e := range entries {
		if e.Name() != lockFileName && e.Name() != skillsLockName {
			os.RemoveAll(filepath.Join(l.project, e.Name()))
		}
	}
}

func (l *lockTest) run(want int, argv ...string) string {
	l.t.Helper()
	refreshed = map[string]bool{}
	code, out := output(l.t, append(argv, "-C", l.project)...)
	if code != want {
		l.t.Fatalf("%v: exit code %d, want %d:\n%s", argv, code, want, out)
	}
	return out
}

func (l *lockTest) lock() *projectLock {
	l.t.Helper()
	lock := newLock()
	if err := json.Unmarshal([]byte(readFile(filepath.Join(l.project, lockFileName))), lock); err != nil {
		l.t.Fatal(err)
	}
	return lock
}

func (l *lockTest) contains(out string, want ...string) {
	l.t.Helper()
	check(l.t, 0, out, want...)
}

func TestLockFileAcrossMachines(t *testing.T) {
	l := newLockTest(t)
	first := l.git("acme/tools", "rev-parse", "HEAD")
	claude := filepath.Join(l.project, ".claude", "skills", "s", "v.txt")

	one := l.machine("", "claude", "codex")
	t.Setenv("M_KEY", "top-secret")
	out := l.run(0, "install", lockRepo, "s", "m", "--local", "-p", "claude-code,codex")
	l.contains(out, "created aitools-lock.json")
	lock := l.lock()
	s, m := lock.Skills["s"], lock.Mcp["m"]
	if s == nil || s.Source != lockRepo || s.Commit != first || s.Path != "skills/s" || strings.Join(s.Platforms, ",") != "codex,claude-code" || s.Hash == "" {
		t.Errorf("skill = %+v", s)
	}
	if m == nil || m.Commit != first || m.Path != "" {
		t.Errorf("mcp = %+v", m)
	}
	if text := readFile(filepath.Join(l.project, lockFileName)); strings.Contains(text, "top-secret") || strings.Contains(text, one) {
		t.Errorf("the lock file has private data:\n%s", text)
	}
	if out = l.run(0, "install", "--local"); !strings.Contains(out, "already installed as in aitools-lock.json: 2 of 2") {
		t.Error(out)
	}

	// the repository moves on; another machine gets the locked version
	writeFile(t, l.repo("skills/s/v.txt"), "2")
	second := l.commit()
	l.machine("", "claude")
	l.clone()
	t.Setenv("M_KEY", "")
	out = l.run(0, "install", "--local", "-n")
	l.contains(out, "would install s", "would prompt for $M_KEY", "skipped for codex, which is not installed here: s, m")
	if strings.Count(out, "dry-run:") != 1 {
		t.Errorf("dry-run is noted more than once:\n%s", out)
	}
	has(t, false, claude)
	out = l.run(1, "install", "--local")
	l.contains(out, "m was not installed: m: set M_KEY in the environment", "not restored from aitools-lock.json: m")
	if got := readFile(claude); got != "1" {
		t.Errorf("restored version %s, want 1", got)
	}
	has(t, false, filepath.Join(l.project, ".agents"), filepath.Join(l.project, ".codex"))
	t.Setenv("M_KEY", "other-secret")
	l.contains(l.run(0, "install", "--local"), "already installed as in aitools-lock.json: 1 of 2")
	if got := readFile(filepath.Join(l.project, ".mcp.json")); !strings.Contains(got, "other-secret") {
		t.Errorf(".mcp.json = %s", got)
	}
	if l.lock().Skills["s"].Commit != first {
		t.Error("a restore changed the lock file")
	}

	// an update there advances the changed tool alone, and keeps the platforms
	l.contains(l.run(0, "update", "--local"), "updated s", "updated aitools-lock.json")
	lock = l.lock()
	if got := lock.Skills["s"]; got.Commit != second || strings.Join(got.Platforms, ",") != "codex,claude-code" {
		t.Errorf("after the update: %+v", got)
	}
	if got := lock.Mcp["m"]; got.Commit != first {
		t.Errorf("an unchanged tool got another commit: %+v", got)
	}

	// back on the first machine: the new version, without asking for secrets
	l.machine(one, "claude", "codex")
	t.Setenv("M_KEY", "")
	writeFile(t, claude, "1")
	if out = l.run(0, "install", "--local"); readFile(claude) != "2" {
		t.Errorf("not restored:\n%s", out)
	}
	l.contains(l.run(0, "installed", "--local"), "◉ s", "◉ m")

	// uninstalling for one agent, and then for all
	l.run(0, "uninstall", "s", "--local", "-p", "codex")
	if got := l.lock().Skills["s"]; strings.Join(got.Platforms, ",") != "claude-code" {
		t.Errorf("after uninstalling for codex: %+v", got)
	}
	l.run(0, "uninstall", "s", "--local")
	if got := l.lock(); got.Skills["s"] != nil || got.Mcp["m"] == nil {
		t.Errorf("after uninstalling s: %+v", got)
	}
	l.contains(l.run(0, "uninstall", "m", "--local"), "removed aitools-lock.json")
	has(t, false, filepath.Join(l.project, lockFileName))
	l.contains(l.run(1, "install", "--local"), "has no aitools-lock.json or skills-lock.json")
}

func TestLockFileFollowsTheBranch(t *testing.T) {
	l := newLockTest(t)
	l.machine("", "claude")
	l.run(0, "install", lockRepo+"#trunk", "s", "--local", "-p", "claude-code")
	writeFile(t, l.repo("skills/s/v.txt"), "2")
	l.commit()
	l.machine("", "claude")
	l.clone()
	l.run(0, "install", "--local")
	v := filepath.Join(l.project, ".claude", "skills", "s", "v.txt")
	if got := readFile(v); got != "1" {
		t.Errorf("restored %s", got)
	}
	// the pinned commit is not the source that updates follow
	if got := loadState().Installs[0].Source; got != lockRepo+"#trunk" {
		t.Errorf("recorded source %s", got)
	}
	l.contains(l.run(0, "installed", "--local"), "▲ s")
	l.run(0, "update", "--local")
	if got := readFile(v); got != "2" {
		t.Errorf("updated to %s", got)
	}
}

func TestLockFileOfLocalSources(t *testing.T) {
	l := newLockTest(t)
	home := l.machine("", "claude")
	dir := filepath.Join(home, "work", "tools")
	out := l.run
	clone := func(args ...string) {
		t.Helper()
		if raw, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, raw)
		}
	}
	clone("clone", "-q", lockRepo, dir)

	// a clone of a repository is recorded as that repository
	out(0, "install", dir, "s", "--local", "-p", "claude-code")
	s := l.lock().Skills["s"]
	if s.Source != lockRepo || s.Commit != l.git("acme/tools", "rev-parse", "HEAD") {
		t.Errorf("skill = %+v", s)
	}
	// and a restore does not take the developer's own directory away
	out(0, "install", "--local")
	if got := loadState().Installs[0].Source; got != dir {
		t.Errorf("recorded source %s", got)
	}

	// work that others cannot get yet is not recorded
	v := filepath.Join(dir, "skills", "s", "v.txt")
	writeFile(t, v, "mine")
	l.contains(out(0, "install", dir, "s", "--local", "-p", "claude-code"), "note: s is not recorded in aitools-lock.json", "changes that are not committed")
	clone("-C", dir, "commit", "-qam", "mine")
	l.contains(out(0, "update", "s", "--local"), "latest commit is not pushed")
	if got := l.lock().Skills["s"]; got.Source != s.Source || got.Commit != s.Commit || got.Hash != s.Hash {
		t.Errorf("the lock changed: %+v", got)
	}
	writeFile(t, filepath.Join(dir, "skills", "s", "new.txt"), "x")
	l.contains(out(0, "update", "s", "--local"), "some of its files are not committed")

	// a directory without a repository, and one inside the project
	plain := overlapRepo(t)
	l.contains(out(0, "install", plain, "m", "--local", "-p", "claude-code"), "which other machines do not have")
	writeFile(t, filepath.Join(l.project, "tools", "skills", "own", "SKILL.md"), skillMD("own"))
	out(0, "install", filepath.Join(l.project, "tools"), "own", "--local", "-p", "claude-code")
	own := l.lock().Skills["own"]
	if own.Source != "./tools" || own.Commit != "" {
		t.Errorf("own = %+v", own)
	}
	os.RemoveAll(filepath.Join(l.project, ".claude", "skills", "own"))
	out(0, "install", "--local")
	has(t, true, filepath.Join(l.project, ".claude", "skills", "own", "SKILL.md"))
	if text := readFile(filepath.Join(l.project, lockFileName)); strings.Contains(text, home) {
		t.Errorf("the lock file has a path of this machine:\n%s", text)
	}
}

func TestSkillsLockFile(t *testing.T) {
	l := newLockTest(t)
	first := l.git("acme/tools", "rev-parse", "HEAD")
	writeFile(t, l.repo("skills/s/v.txt"), "2")
	writeFile(t, l.repo("extra/deep/er/hid/den/x/h/SKILL.md"), skillMD("h"))
	l.commit()
	l.machine("", "claude")
	file := filepath.Join(l.project, skillsLockName)
	entry := `{"source": "acme/tools", "sourceUrl": "` + lockRepo + `", "sourceType": "git", "skillPath": "PATH", "COMMITcomputedHash": "x"}`
	locked := strings.NewReplacer("PATH", "skills/s/SKILL.md", "COMMIT", `commit": "`+first+`", "`).Replace(entry)
	hidden := strings.NewReplacer("PATH", "extra/deep/er/hid/den/x/h/SKILL.md", "COMMIT", "").Replace(entry)
	writeFile(t, file, `{"version": 2, "skills": {"s": `+locked+`, "h": `+hidden+`}}`)

	l.run(0, "install", "--local")
	skills := filepath.Join(l.project, ".claude", "skills")
	if got := readFile(filepath.Join(skills, "s", "v.txt")); got != "1" {
		t.Errorf("restored version %s, want 1", got)
	}
	has(t, true, filepath.Join(skills, "h", "SKILL.md"))
	l.run(0, "install", "--local")
	has(t, false, filepath.Join(l.project, lockFileName)) // a restore writes nothing

	// the first change takes the skills over, and then only that file counts
	t.Setenv("M_KEY", "k")
	before := readFile(file)
	l.contains(l.run(0, "install", lockRepo, "m", "--local", "-p", "claude-code"), "created aitools-lock.json, with the skills of skills-lock.json")
	lock := l.lock()
	if s := lock.Skills["s"]; s == nil || s.Commit != first || s.Source != lockRepo || lock.Mcp["m"] == nil || lock.Skills["h"] == nil {
		t.Errorf("lock = %+v", lock)
	}
	if readFile(file) != before {
		t.Error("skills-lock.json was changed")
	}
	writeFile(t, file, `{"version": 2, "skills": {"s": {"source": "other/repo", "sourceType": "github"}, "y": {"source": "pkg", "sourceType": "node_modules"}}}`)
	if out := l.run(0, "install", "--local"); strings.Contains(out, "warning") || strings.Contains(out, "skills-lock") {
		t.Errorf("skills-lock.json is still read:\n%s", out)
	}

	// what only npx skills can restore is an error
	os.Remove(filepath.Join(l.project, lockFileName))
	writeFile(t, file, `{"version": 1, "skills": {"s": `+locked+`, "y": {"source": "pkg", "sourceType": "node_modules"}}}`)
	l.contains(l.run(1, "install", "--local"), `y was not installed: it comes from a source of type "node_modules"`, "not restored from skills-lock.json: y")
}

func TestRestoreAdoptsIdenticalSkills(t *testing.T) {
	l := newLockTest(t)
	l.machine("", "claude", "grok")
	l.run(0, "install", lockRepo, "s", "--local", "-p", "claude-code,grok")
	// committed copies, on a machine without records
	l.machine("", "claude", "grok")
	l.contains(l.run(0, "install", "--local"), "already installed as in aitools-lock.json: 1 of 1")
	if n := len(loadState().Installs); n != 2 {
		t.Errorf("%d records, want 2", n)
	}
	// so are the copies of npx skills, which installs excluded files too
	writeFile(t, l.repo("aitools.json"), `{"exclude": ["README.md"]}`)
	writeFile(t, l.repo("skills/s/README.md"), "r")
	l.commit()
	l.run(0, "update", "--local")
	readme := filepath.Join(l.project, ".claude", "skills", "s", "README.md")
	writeFile(t, readme, "r")
	l.machine("", "claude", "grok")
	l.contains(l.run(0, "install", "--local"), "1 of 1")
	os.Remove(readme)
	// a different copy is the user's
	l.machine("", "claude", "grok")
	v := filepath.Join(l.project, ".claude", "skills", "s", "v.txt")
	writeFile(t, v, "edited")
	l.contains(l.run(1, "install", "--local"), "was not installed by this tool", "--force replaces tools")
	if readFile(v) != "edited" {
		t.Error("an unrecorded copy was replaced")
	}
	l.run(0, "install", "--local", "--force")
	if readFile(v) != "1" {
		t.Error("--force did not replace it")
	}
}

func TestLockFileErrors(t *testing.T) {
	l := newLockTest(t)
	l.machine("", "claude")
	file := filepath.Join(l.project, lockFileName)
	for text, want := range map[string]string{
		"<<<<<<< HEAD\n{}":                    "aitools-lock.json: ",
		`{"version": 2}`:                      "self-update",
		`{"version": 1, "skills": {"s": {}}}`: "s has no source",
		`{"version": 1, "skills": {"s": {"source": "` + lockRepo + `", "commit": "--upload"}}}`: "is not a commit",
		`{"version": 1, "mcp": {"nope": {"source": "` + lockRepo + `"}}}`:                       "does not have it",
	} {
		writeFile(t, file, text)
		l.contains(l.run(1, "install", "--local"), want)
	}
	// without --local alone, tools still have to be named
	for _, argv := range [][]string{{"install"}, {"install", "--local", "--global"}, {"install", lockRepo, "--local"}} {
		if code, out := output(t, argv...); code == 0 || !strings.Contains(out, "name at least one tool") {
			t.Errorf("%v: %s", argv, out)
		}
	}
}

func TestLockAddressHidesUsers(t *testing.T) {
	for in, want := range map[string]string{
		"https://token@git.example.com/a/b.git#v1:dir": "https://git.example.com/a/b.git#v1:dir",
		"owner/repo#v1":           "https://github.com/owner/repo#v1",
		"git@git.example.com:a/b": "git@git.example.com:a/b",
	} {
		if got := lockAddress(parseSource(in)); got != want {
			t.Errorf("lockAddress(%s) = %s, want %s", in, got, want)
		}
	}
}
