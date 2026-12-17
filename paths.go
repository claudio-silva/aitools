package main

import (
	"os"
	"path/filepath"
)

// platformOrder names every supported agent. "grok" is Grok Build: its terminal
// and its desktop app, formerly Cursor (see cursor.go).
var platformOrder = []string{"codex", "claude-code", "devin", "agy", "grok"}

var skipDirNames = map[string]bool{"__pycache__": true, ".git": true}

// variables is ordered longest-first so $SKILLS_DIR expands before $SKILL_DIR.
var variables = []string{"SKILLS_DIR", "SKILL_DIR", "PLATFORM_HOME", "CODEX_HOME", "GROK_HOME", "HOME"}

type Skill struct {
	Name      string
	Path      string // directory inside the source repo
	Platforms []string
	Manifest  manifest
	Root      string // source repo root (local dir or cache snapshot)
	Source    string // normalized source URL/path this tool came from
	File      string // name of the SKILL.md in Path; its letter case may differ
	Internal  bool   // marked metadata.internal: hidden unless named
}

type Target struct {
	Platform     string
	Scope        string
	Project      string // empty for global scope
	SkillsDir    string
	PlatformHome string
	SkillDir     string
}

func (t Target) projectKey() string {
	if t.Project == "" || t.Scope != "local" {
		return ""
	}
	return resolve(t.Project)
}

type entryKey struct {
	name, platform, scope, project string
}

func (t Target) key(name string) entryKey {
	return entryKey{name, t.Platform, t.Scope, t.projectKey()}
}

type Action struct {
	Kind string // copy, remove, keep
	Path string
	Src  string
	Note string
}

type Plan struct {
	Skill         Skill
	Target        Target
	Actions       []Action
	ExternalFiles []string
}

func codexHome() string {
	if raw := os.Getenv("CODEX_HOME"); raw != "" {
		return expandHome(raw)
	}
	return filepath.Join(homeDir(), ".codex")
}

// grokHome is $GROK_HOME, default ~/.grok (Grok Build's config home).
func grokHome() string {
	if raw := os.Getenv("GROK_HOME"); raw != "" {
		return expandHome(raw)
	}
	return filepath.Join(homeDir(), ".grok")
}

// agyHome is Antigravity's user configuration directory. agy has no override
// variable: it always derives it from the home directory.
func agyHome() string {
	return filepath.Join(homeDir(), ".gemini", "config")
}

func stateFile() string {
	return filepath.Join(stateRoot(), "aitools", "installs.json")
}

func configFile() string {
	return filepath.Join(stateRoot(), "aitools", "config.json")
}

func cacheRoot() string {
	return filepath.Join(stateRoot(), "aitools", "repos")
}

// platformPaths returns (skillsDir, platformHome) for a platform and scope.
// Where a platform reads several folders, this is the standard one; overlap.go
// knows the others.
func platformPaths(platform, scope, project string) (string, string) {
	if scope == "local" {
		if project == "" {
			die("local scope needs a project directory")
		}
		switch platform {
		case "codex":
			return filepath.Join(project, ".agents", "skills"), filepath.Join(project, ".codex")
		case "claude-code":
			return filepath.Join(project, ".claude", "skills"), filepath.Join(project, ".claude")
		case "devin":
			return filepath.Join(project, ".devin", "skills"), filepath.Join(project, ".devin")
		case "agy":
			return filepath.Join(project, ".agents", "skills"), filepath.Join(project, ".agents")
		case "grok":
			return filepath.Join(project, ".grok", "skills"), filepath.Join(project, ".grok")
		}
	}
	h := homeDir()
	switch platform {
	case "codex":
		return filepath.Join(codexHome(), "skills"), codexHome()
	case "claude-code":
		return filepath.Join(h, ".claude", "skills"), filepath.Join(h, ".claude")
	case "devin":
		return filepath.Join(h, ".config", "devin", "skills"), filepath.Join(h, ".config", "devin")
	case "agy":
		return filepath.Join(agyHome(), "skills"), agyHome()
	case "grok":
		return filepath.Join(grokHome(), "skills"), grokHome()
	}
	die("unknown platform %q", platform)
	return "", ""
}

func makeTarget(platform, scope, project, name string) Target {
	skillsDir, platformHome := platformPaths(platform, scope, project)
	return Target{
		Platform:     platform,
		Scope:        scope,
		Project:      project,
		SkillsDir:    skillsDir,
		PlatformHome: platformHome,
		SkillDir:     filepath.Join(skillsDir, name),
	}
}

// at returns the target with the tool in another of the agent's folders.
func (t Target) at(skillsDir string) Target {
	t.SkillDir = filepath.Join(skillsDir, filepath.Base(t.SkillDir))
	t.SkillsDir = skillsDir
	return t
}
