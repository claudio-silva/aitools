package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitHost serves the repositories under a temporary directory as
// git@work-alias:<name>, through Git's URL rewriting.
func gitHost(t *testing.T) (dir string, git func(repo string, args ...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	home := isolate(t)
	dir = t.TempDir()
	writeFile(t, filepath.Join(home, ".gitconfig"),
		"[url \""+dir+"/\"]\n\tinsteadOf = git@work-alias:\n[user]\n\tname = t\n\temail = t@example.com\n[init]\n\tdefaultBranch = trunk\n[protocol \"file\"]\n\tallow = always\n")
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")
	t.Setenv("GIT_AUTHOR_DATE", "2024-01-02T03:04:05Z")
	t.Setenv("GIT_COMMITTER_DATE", "2024-01-02T03:04:05Z")
	catalogs = map[string]*catalog{}
	return dir, func(repo string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", filepath.Join(dir, repo)}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
}

func TestGitSource(t *testing.T) {
	dir, git := gitHost(t)
	writeFile(t, filepath.Join(dir, "shared", "lib", "SKILL.md"), skillMD("from-submodule"))
	git("shared", "init", "-q")
	git("shared", "add", ".")
	git("shared", "commit", "-qm", "1")

	skill := filepath.Join(dir, "acme", "tools", "skills", "a", "SKILL.md")
	writeFile(t, skill, skillMD("a"))
	git("acme/tools", "init", "-q")
	git("acme/tools", "submodule", "--quiet", "add", "git@work-alias:shared", "skills/ext")
	git("acme/tools", "add", ".")
	git("acme/tools", "commit", "-qm", "1")
	git("acme/tools", "tag", "-a", "v1", "-m", "v1")

	src := parseSource("git@work-alias:acme/tools")
	root := src.root()
	if got := listSkills(root, ""); got != "a=skills/a from-submodule=skills/ext/lib" {
		t.Errorf("skills: %s", got)
	}
	st, err := os.Stat(filepath.Join(root, "skills", "a", "SKILL.md"))
	if err != nil || !st.ModTime().Equal(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("modification time is not the commit's: %v %v", st, err)
	}
	meta := readSnapshotMeta(root)
	if meta.Ref != "trunk" || meta.Commit != git("acme/tools", "rev-parse", "HEAD") {
		t.Errorf("metadata: %+v", meta)
	}
	if refreshSnapshot(src, false) {
		t.Error("an unchanged repository was downloaded again")
	}

	writeFile(t, skill, skillMD("a")+"new\n")
	t.Setenv("GIT_COMMITTER_DATE", "2024-02-02T03:04:05Z")
	git("acme/tools", "commit", "-qam", "2")
	if !refreshSnapshot(src, false) || !strings.Contains(readFile(filepath.Join(root, "skills", "a", "SKILL.md")), "new") {
		t.Error("a new commit was not downloaded")
	}
	tagged := parseSource("git@work-alias:acme/tools#v1")
	if strings.Contains(readFile(filepath.Join(tagged.root(), "skills", "a", "SKILL.md")), "new") {
		t.Error("#v1 did not select the tag")
	}
	if failed := attempt(func() { parseSource("git@work-alias:acme/none").root() }); failed == nil || !strings.Contains(failed.msg, "credentials") {
		t.Errorf("missing repository: %v", failed)
	}
	mustDie(t, func() { parseSource("git@work-alias:acme/tools#nope").root() })
}

func TestUpdateRefreshesSources(t *testing.T) {
	dir, git := gitHost(t)
	home := homeDir()
	path := os.Getenv("PATH")
	fakeAgents(t, agentExecutables["codex"][0])
	t.Setenv("PATH", os.Getenv("PATH")+":"+path)
	skill := filepath.Join(dir, "tools", "skills", "a", "SKILL.md")
	writeFile(t, skill, skillMD("a"))
	git("tools", "init", "-q")
	git("tools", "add", ".")
	git("tools", "commit", "-qm", "1")
	do := func(args ...string) {
		t.Helper()
		catalogs = map[string]*catalog{}
		if code := run(args); code != 0 {
			t.Fatalf("%v: exit code %d", args, code)
		}
	}
	do("install", "git@work-alias:tools", "a", "-p", "codex")
	writeFile(t, skill, skillMD("a")+"new\n")
	t.Setenv("GIT_COMMITTER_DATE", "2024-02-02T03:04:05Z")
	git("tools", "commit", "-qam", "2")
	do("update")
	installed := filepath.Join(home, ".codex", "skills", "a", "SKILL.md")
	if !strings.Contains(readFile(installed), "new") {
		t.Error("update did not download the new commit")
	}
	// the cached copy serves when the host is unreachable
	os.Rename(filepath.Join(dir, "tools"), filepath.Join(dir, "gone"))
	os.Remove(installed)
	do("update")
	if !isFile(installed) {
		t.Error("update without access to the repository did not use the cached copy")
	}
}

func TestSubmoduleURL(t *testing.T) {
	for _, c := range [][3]string{
		{"https://github.com/o/r.git", "../x.git", "https://github.com/o/x.git"},
		{"git@github.com:o/r.git", "../x", "git@github.com:o/x"},
		{"git@github.com:o/r.git", "../../p/x", "git@github.com:p/x"},
		{"git@github.com:o/r", "https://h/x", "https://h/x"},
	} {
		if got := submoduleURL(c[0], c[1]); got != c[2] {
			t.Errorf("submoduleURL(%s, %s) = %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

func TestPortableSourceResolvesHostAlias(t *testing.T) {
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "ssh"), "#!/bin/sh\necho 'hostname github.com'\n")
	os.Chmod(filepath.Join(bin, "ssh"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if got := portableSource("git@work-alias:o/r.git#v1:skills"); got != "https://github.com/o/r#v1:skills" {
		t.Errorf("portableSource = %s", got)
	}
}
