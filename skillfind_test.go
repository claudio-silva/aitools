package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skillsIn builds a repository from files and lists what discovery finds, as
// name=directory.
func skillsIn(t *testing.T, sub string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		writeFile(t, filepath.Join(root, rel), content)
	}
	return listSkills(root, sub)
}

func listSkills(root, sub string) string {
	skills, _ := discover(root, sub, root)
	var out []string
	for _, s := range skills {
		entry := s.Name + "=" + relIn(root, s.Path)
		if s.Internal {
			entry += "(internal)"
		}
		out = append(out, entry)
	}
	sortStrings(out)
	return strings.Join(out, " ")
}

func TestSkillDiscovery(t *testing.T) {
	a, b := skillMD("a"), skillMD("b")
	internal := "---\nname: hidden\ndescription: d\nmetadata:\n  internal: true\n---\n"
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"next to the containers", map[string]string{"template/SKILL.md": a, "skills/b/SKILL.md": b, "x/y/SKILL.md": skillMD("y")}, "a=template b=skills/b"},
		{"agent directories", map[string]string{".codex/skills/a/SKILL.md": a, "agent/skills/b/SKILL.md": b}, "a=.codex/skills/a b=agent/skills/b"},
		{"letter case", map[string]string{"Skills/a/skill.md": a}, "a=Skills/a"},
		{"build, vendor, and hidden groups", map[string]string{"skills/build/a/SKILL.md": a, "skills/.x/b/SKILL.md": b, "skills/vendor/c/SKILL.md": skillMD("c"), "skills/node_modules/d/SKILL.md": skillMD("d")},
			"a=skills/build/a b=skills/.x/b c=skills/vendor/c"},
		{"first of two with a name", map[string]string{"skills/a/SKILL.md": a, "skills/g/a/SKILL.md": a + "other"}, "a=skills/a"},
		{"skills.sh.json", map[string]string{"skills.sh.json": `{"paths": ["./pack/all", "../out", "other"]}`, "pack/all/g/a/SKILL.md": a, "other/x/b/SKILL.md": b}, "a=pack/all/g/a"},
		{"marketplace", map[string]string{
			".claude-plugin/marketplace.json": `{"metadata": {"pluginRoot": "./plugins"}, "plugins": [
				{"name": "p", "source": "./p", "skills": ["./extra/a", "../../../x"]},
				{"name": "remote", "source": {"source": "github", "repo": "o/r"}}, {"source": "../../up"}]}`,
			"plugins/p/extra/a/SKILL.md": a, "plugins/p/skills/b/SKILL.md": b, "plugins/q/skills/c/SKILL.md": skillMD("c"),
		}, "a=plugins/p/extra/a b=plugins/p/skills/b"},
		{"plugin.json", map[string]string{".claude-plugin/plugin.json": `{"skills": ["./my"]}`, "my/a/SKILL.md": a, "x/y/b/SKILL.md": b}, "a=my/a"},
		{"bad plugin files", map[string]string{".claude-plugin/plugin.json": `{`, "skills.sh.json": `[]`, "x/y/a/SKILL.md": a}, "a=x/y/a"},
		{"whole repository", map[string]string{"1/2/3/4/5/SKILL.md": a, "1/2/3/4/5/6/SKILL.md": skillMD("deep"), "1/b/SKILL.md": b, "1/b/c/SKILL.md": skillMD("c"), "x/dist/d/SKILL.md": skillMD("d")},
			"a=1/2/3/4/5 b=1/b c=1/b/c"},
		{"invalid skill at the root", map[string]string{"SKILL.md": "no frontmatter", "skills/a/SKILL.md": a}, "a=skills/a"},
		{"internal", map[string]string{"skills/h/SKILL.md": internal, "skills/a/SKILL.md": a}, "a=skills/a hidden=skills/h(internal)"},
		{"installed by the repository", map[string]string{"skills-lock.json": `{"version": 1, "skills": {"B": {}, "a": {}}}`, ".claude/skills/b/SKILL.md": b, "skills/a/SKILL.md": a}, "a=skills/a"},
		{"names with spaces", map[string]string{"skills/x/SKILL.md": skillMD("My Skill (v2)")}, "my-skill-v2=skills/x"},
		{"readable but invalid YAML", map[string]string{"skills/a/SKILL.md": "---\nname: a\ndescription: Use: it\n---\n", "skills/b/SKILL.md": b}, "a=skills/a b=skills/b"},
	}
	for _, c := range cases {
		if got := skillsIn(t, "", c.files); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	if got := skillsIn(t, "packs/one", map[string]string{"skills/a/SKILL.md": a, "packs/one/skills/b/SKILL.md": b}); got != "b=packs/one/skills/b" {
		t.Errorf("subdirectory: %s", got)
	}
	mustDie(t, func() { skillsIn(t, "nope", map[string]string{"skills/a/SKILL.md": a}) })
	t.Setenv("INSTALL_INTERNAL_SKILLS", "1")
	if got := skillsIn(t, "", map[string]string{"skills/h/SKILL.md": internal}); got != "hidden=skills/h" {
		t.Errorf("INSTALL_INTERNAL_SKILLS: %s", got)
	}
}

func TestSkillLinks(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "SKILL.md"), skillMD("evil"))
	writeFile(t, filepath.Join(outside, "secret"), "s")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "shared", "doc.md"), "shared")
	writeFile(t, filepath.Join(root, "shared", "SKILL.txt"), skillMD("a"))
	writeFile(t, filepath.Join(root, ".git", "config"), "token")
	os.MkdirAll(filepath.Join(root, "skills", "a"), 0o755)
	os.MkdirAll(filepath.Join(root, "skills", "evil"), 0o755)
	for link, target := range map[string]string{
		"skills/a/SKILL.md":    "../../shared/SKILL.txt",
		"skills/a/refs":        "../../shared",
		"skills/a/loop":        ".",
		"skills/a/secret":      filepath.Join(outside, "secret"),
		"skills/a/gitconfig":   "../../.git/config",
		"skills/a/broken":      "nowhere",
		"skills/evil/SKILL.md": filepath.Join(outside, "SKILL.md"),
	} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	skills, _ := discover(root, "", root)
	if skillNames(skills) != "a" {
		t.Fatalf("skills = %s", skillNames(skills))
	}
	target := testTarget(t, t.TempDir())
	if got := skillDests(expandInstall(skills[0], skills[0].Manifest, target), target); got != "SKILL.md,refs/SKILL.txt,refs/doc.md" {
		t.Errorf("installs %s", got)
	}
}

func TestLowercaseSkillFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "skills", "a", "skill.md"), skillMD("a"))
	skills, _ := discover(root, "", root)
	target := testTarget(t, t.TempDir())
	if got := skillDests(expandInstall(skills[0], skills[0].Manifest, target), target); got != "SKILL.md" {
		t.Errorf("installs %s", got)
	}
}

func TestParseFrontmatter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKILL.md")
	cases := []struct {
		text, name, description string
		problem                 bool
	}{
		{"---\nname: foo\ndescription: a skill\n---\nbody\n", "foo", "a skill", false},
		{"\ufeff<!-- License\n-->\r\n\r\n---\r\nname: foo\r\ndescription: 'a: b'\r\n---\r\n", "foo", "a: b", false},
		{"---\nname: foo\ndescription: >\n  two\n  lines\n---\n", "foo", "two lines", false},
		{"---\nname: foo\ndescription: |\n  two\n  lines\n---\n", "foo", "two lines", false},
		{"---\nname: foo # comment\ndescription: \"tab\\tbed \\e[31mred\"\n---\n", "foo", "tab bed red", false},
		{"---\nname: foo\ndescription: Drive a browser: open\n---\n", "foo", "Drive a browser: open", true},
		{"---\nname: 12\ndescription: d\n---\n", "12", "d", true},
		{"<!-- x --> ---\nname: foo\n---\n", "", "", true},
		{"body", "", "", true},
	}
	for _, c := range cases {
		writeFile(t, path, c.text)
		fm := parseFrontmatter(path)
		if fm.fields["name"] != c.name || fm.fields["description"] != c.description || (fm.problem != "") != c.problem {
			t.Errorf("%q: %+v", c.text, fm)
		}
	}
}

func TestSkillDirName(t *testing.T) {
	for in, want := range map[string]string{
		"my-skill": "my-skill", "My Skill": "my-skill", "../../etc": "etc", "a_b.c": "a_b.c",
		"--x--": "x", "代码审查": "代码审查", "!!!": "unnamed-skill", "..": "unnamed-skill",
		strings.Repeat("a", 300): strings.Repeat("a", 255),
	} {
		if got := skillDirName(in); got != want || !validSkillName(got) {
			t.Errorf("skillDirName(%q) = %q, want %q", in, got, want)
		}
	}
}
