package main

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// This file finds the skills of a repository with the rules of the `skills`
// CLI (`npx skills add`), src/skills/discovery.ts at v1.11.0, so that both
// tools see the same skills.

var skillContainers = []string{"skills", "skills/.curated", "skills/.experimental", "skills/.system"}

// agentSkillDirs are the project-level skill directories of the agents the
// `skills` CLI knows (AGENT_PROJECT_SKILL_DIRS).
var agentSkillDirs = strings.Fields(`
	.adal/skills .agents/skills .aider-desk/skills .augment/skills .autohand/skills
	.bob/skills .claude/skills .cline/skills .codeartsdoer/skills .codebuddy/skills
	.codemaker/skills .codestudio/skills .codex/skills .commandcode/skills
	.continue/skills .cortex/skills .crush/skills .devin/skills .factory/skills
	.forge/skills .github/skills .goose/skills .grok/skills .hermes/skills
	.inferencesh/skills .jazz/skills .junie/skills .kilo/skills .kilocode/skills
	.kimchi/skills .kiro/skills .kode/skills .lingma/skills .mcpjam/skills
	.minimax/skills .moxby/skills .mux/skills .neovate/skills .ona/skills
	.opencode/skills .openhands/skills .pi/skills .pochi/skills
	.posit/assistant/skills .qoder/skills .qwen/skills .reasonix/skills .roo/skills
	.rovodev/skills .tabnine/agent/skills .terramind/skills .tinycloud/skills
	.trae/skills .vibe/skills .windsurf/skills .zcode/skills .zencoder/skills
	agent/skills data/skills`)

const (
	containerDepth = 3 // levels below a container
	fallbackDepth  = 5 // levels below the root when the containers hold nothing
)

// dist and build are searched inside containers, where they can be groups of
// skills, but not in the fallback.
var (
	containerSkip = map[string]bool{"node_modules": true, ".git": true, "__pycache__": true}
	fallbackSkip  = map[string]bool{"node_modules": true, ".git": true, "__pycache__": true, "dist": true, "build": true}
)

type foundSkill struct {
	name string // directory name of installs
	dir  string
	file string // the SKILL.md, whose letter case may differ
	meta frontmatter
}

type skillFinder struct {
	base, realBase string // the repository
	search         string // the directory searched: base, or a subdirectory
	locked         map[string]bool
	seenFiles      map[string]bool
	found          []foundSkill
	byName         map[string]foundSkill
	internal       []foundSkill // marked metadata.internal
	lenient        []foundSkill // readable here, but not by npx skills
}

// findSkills returns the skills below search. Those marked internal come with
// meta.internal set; callers hide them unless the user names them.
func findSkills(base, search string) []foundSkill {
	f := &skillFinder{
		base: base, realBase: resolve(base), search: search,
		locked: lockedSkills(base), seenFiles: map[string]bool{}, byName: map[string]foundSkill{},
	}
	if md := findSkillMD(search); md != "" {
		// a skill at the root is the only one
		if f.add(search, md); len(f.found) > 0 {
			return f.found
		}
	}
	f.searchContainers()
	if len(f.found) == 0 {
		f.searchTree(search, 0)
	}
	for _, s := range f.internal {
		if _, dup := f.byName[s.name]; !dup {
			f.keep(s)
		}
	}
	for _, s := range f.lenient {
		_, dup := f.byName[s.name]
		if dup || s.dir == search && len(f.found) > 0 {
			warn("%s: %s; skipped", relIn(base, s.file), s.meta.problem)
			continue
		}
		warn("%s: %s; other installers (e.g. npx skills) will skip this skill", relIn(base, s.file), s.meta.problem)
		f.keep(s)
	}
	return f.found
}

func (f *skillFinder) keep(s foundSkill) {
	f.found = append(f.found, s)
	f.byName[s.name] = s
}

// add registers the skill in dir unless it resolves outside the repository,
// was seen before, or is one the repository itself installed.
func (f *skillFinder) add(dir, file string) {
	real, err := filepath.EvalSymlinks(file)
	if err != nil || !isInside(real, f.realBase) || f.seenFiles[real] {
		return
	}
	f.seenFiles[real] = true
	s := foundSkill{dir: dir, file: file, meta: parseFrontmatter(file)}
	name := s.meta.fields["name"]
	if name == "" || s.meta.fields["description"] == "" {
		warn("%s: frontmatter needs name and description; skipped", relIn(f.base, file))
		return
	}
	s.name = skillDirName(name)
	if f.installedByRepo(name, dir) {
		return
	}
	switch {
	case s.meta.problem != "":
		f.lenient = append(f.lenient, s)
		return
	case s.meta.internal && !showInternalSkills():
		f.internal = append(f.internal, s)
		return
	}
	s.meta.internal = false
	if prev, dup := f.byName[s.name]; dup {
		if readFile(prev.file) != readFile(file) {
			warn("%s and %s are both named %s; using the first", relIn(f.base, prev.dir), relIn(f.base, dir), s.name)
		}
		return
	}
	f.keep(s)
}

func showInternalSkills() bool {
	v := os.Getenv("INSTALL_INTERNAL_SKILLS")
	return v == "1" || v == "true"
}

func (f *skillFinder) searchContainers() {
	type container struct {
		dir    string
		depth  int
		plugin bool // may itself be a skill directory
	}
	var dirs []container
	seen := map[string]bool{}
	push := func(dir string, depth int, plugin bool) {
		if dir != "" && !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, container{dir, depth, plugin})
		}
	}
	rootDepth := 1
	if filepath.Base(f.search) == "skills" && !isDir(filepath.Join(f.search, "skills")) {
		rootDepth = containerDepth
	}
	push(f.search, rootDepth, false)
	for _, rel := range append(append([]string{}, skillContainers...), agentSkillDirs...) {
		push(f.realCase(rel), containerDepth, false)
	}
	for _, rel := range f.skillsShPaths() {
		push(filepath.Join(f.search, filepath.FromSlash(rel)), containerDepth, false)
	}
	for _, dir := range f.pluginPaths() {
		push(dir, 1, true)
	}
	for _, c := range dirs {
		if c.plugin {
			if md := findSkillMD(c.dir); md != "" {
				f.add(c.dir, md)
				continue
			}
		}
		f.searchContainer(c.dir, c.depth)
	}
}

// searchContainer looks for skills up to depth levels below dir. A skill
// hides any other nested inside it.
func (f *skillFinder) searchContainer(dir string, depth int) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		if md := findSkillMD(sub); md != "" {
			f.add(sub, md)
		} else if depth > 1 && !containerSkip[e.Name()] {
			f.searchContainer(sub, depth-1)
		}
	}
}

func (f *skillFinder) searchTree(dir string, depth int) {
	if md := findSkillMD(dir); md != "" {
		f.add(dir, md)
	}
	if depth == fallbackDepth {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && !fallbackSkip[e.Name()] {
			f.searchTree(filepath.Join(dir, e.Name()), depth+1)
		}
	}
}

// findSkillMD returns the SKILL.md in dir, in any letter case, or "".
func findSkillMD(dir string) string {
	entries, _ := os.ReadDir(dir)
	found := ""
	for _, e := range entries {
		if !strings.EqualFold(e.Name(), "SKILL.md") || !isFile(filepath.Join(dir, e.Name())) {
			continue
		}
		if e.Name() == "SKILL.md" || found == "" {
			found = e.Name()
		}
	}
	if found == "" {
		return ""
	}
	return filepath.Join(dir, found)
}

// realCase resolves rel below the searched directory ignoring letter case, or
// returns "". Symbolic links count only when they stay in the repository.
func (f *skillFinder) realCase(rel string) string {
	dir := f.search
	for _, segment := range strings.Split(rel, "/") {
		entries, _ := os.ReadDir(dir)
		match := ""
		for _, e := range entries {
			if !strings.EqualFold(e.Name(), segment) || !e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				continue
			}
			if e.Name() == segment || match == "" {
				match = e.Name()
			}
		}
		if match == "" {
			return ""
		}
		dir = filepath.Join(dir, match)
		if !isInside(resolve(dir), f.realBase) {
			return ""
		}
	}
	return dir
}

// readInside decodes an optional JSON file of the repository. One that is
// missing, malformed, or a link to the outside reads as nil.
func readInside(root, rel string) map[string]any {
	file := filepath.Join(root, filepath.FromSlash(rel))
	if !isFile(file) || !isInside(resolve(file), resolve(root)) {
		return nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return nil
	}
	return data
}

// skillsShPaths reads the skill directories listed in skills.sh.json.
func (f *skillFinder) skillsShPaths() []string {
	items, _ := readInside(f.search, "skills.sh.json")["paths"].([]any)
	var out []string
	for _, item := range items {
		s, _ := item.(string)
		if !strings.HasPrefix(s, "./") || strings.Contains(s, `\`) {
			continue
		}
		if p := path.Clean(s); p != "." && p != ".." && !strings.HasPrefix(p, "../") {
			out = append(out, p)
		}
	}
	return out
}

// pluginPaths returns the skill directories declared by the Claude Code
// plugins of the repository: .claude-plugin/marketplace.json and plugin.json.
func (f *skillFinder) pluginPaths() []string {
	var out []string
	visit := func(base string, plugin map[string]any) {
		skills, _ := plugin["skills"].([]any)
		for _, item := range skills {
			s, _ := item.(string)
			if dir := filepath.Join(base, filepath.FromSlash(s)); strings.HasPrefix(s, "./") && isInside(dir, f.search) {
				out = append(out, dir)
			}
		}
		out = append(out, filepath.Join(base, "skills"))
	}
	// local returns a path that is absent, or a string starting with ./
	local := func(v any, has bool) (string, bool) {
		s, _ := v.(string)
		return s, !has || strings.HasPrefix(s, "./")
	}
	if market := readInside(f.search, ".claude-plugin/marketplace.json"); market != nil {
		meta, _ := market["metadata"].(map[string]any)
		v, has := meta["pluginRoot"]
		pluginRoot, ok := local(v, has)
		plugins, _ := market["plugins"].([]any)
		for _, item := range plugins {
			plugin, _ := item.(map[string]any)
			v, has := plugin["source"]
			source, isLocal := local(v, has)
			base := filepath.Join(f.search, filepath.FromSlash(pluginRoot), filepath.FromSlash(source))
			if ok && plugin != nil && isLocal && isInside(base, f.search) {
				visit(base, plugin)
			}
		}
	}
	if plugin := readInside(f.search, ".claude-plugin/plugin.json"); plugin != nil {
		visit(f.search, plugin)
	}
	return out
}

var lockNameGap = regexp.MustCompile(`[\s_]+`)

func lockName(name string) string {
	return lockNameGap.ReplaceAllString(strings.ToLower(name), "-")
}

// lockedSkills names the skills that a project lock file says the repository
// installed for its own use from elsewhere.
func lockedSkills(base string) map[string]bool {
	out := map[string]bool{}
	for file, versions := range map[string]float64{skillsLockName: 2, lockFileName: lockVersion} {
		lock := readInside(base, file)
		if v, _ := lock["version"].(float64); v < 1 || v > versions {
			continue
		}
		skills, _ := lock["skills"].(map[string]any)
		for name := range skills {
			out[lockName(name)] = true
		}
	}
	return out
}

func (f *skillFinder) installedByRepo(name, dir string) bool {
	if !f.locked[lockName(name)] && !f.locked[lockName(filepath.Base(dir))] {
		return false
	}
	rel := relIn(f.base, dir)
	for _, agentDir := range agentSkillDirs {
		if strings.HasPrefix(rel, agentDir+"/") {
			return true
		}
	}
	return false
}
