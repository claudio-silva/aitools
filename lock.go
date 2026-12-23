package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// A project's lock file lists the tools installed in it with --local, so that
// `install --local` can install the same versions on another machine. It holds
// no settings, and therefore no secrets.
//
// A project without one that has the skills-lock.json of `npx skills` is
// restored from that. When aitools then first changes the project's tools, it
// copies those skills to its own file, which is the only one it reads from
// then on.

const (
	lockFileName   = "aitools-lock.json"
	skillsLockName = "skills-lock.json"
	lockVersion    = 1
)

type lockedTool struct {
	Source    string   `json:"source"`              // repository, or ./directory of the project
	Commit    string   `json:"commit,omitempty"`    // absent for a directory of the project
	Path      string   `json:"path,omitempty"`      // a skill's directory in the repository
	Platforms []string `json:"platforms,omitempty"` // absent: every agent of the machine
	Hash      string   `json:"hash,omitempty"`      // of what the repository offered
	problem   string   // why aitools cannot restore it
}

type projectLock struct {
	Version int                    `json:"version"`
	Skills  map[string]*lockedTool `json:"skills"`
	Mcp     map[string]*lockedTool `json:"mcp"`
}

func (l *projectLock) tools(kind string) map[string]*lockedTool {
	if kind == "mcp" {
		return l.Mcp
	}
	return l.Skills
}

func (l *projectLock) size() int { return len(l.Skills) + len(l.Mcp) }

func newLock() *projectLock {
	return &projectLock{Version: lockVersion, Skills: map[string]*lockedTool{}, Mcp: map[string]*lockedTool{}}
}

// readLock returns the lock that applies to a project and the name of its
// file, or nil when there is none.
func readLock(project string) (*projectLock, string) {
	if isFile(filepath.Join(project, lockFileName)) {
		lock := newLock()
		if err := json.Unmarshal([]byte(readFile(filepath.Join(project, lockFileName))), lock); err != nil {
			die("%s: %v", lockFileName, err)
		}
		if lock.Version != lockVersion {
			die("%s has version %d and this aitools reads version %d; run aitools self-update", lockFileName, lock.Version, lockVersion)
		}
		for _, kind := range []string{"skill", "mcp"} {
			for name, tool := range lock.tools(kind) {
				if tool == nil || tool.Source == "" {
					die("%s: %s has no source", lockFileName, name)
				}
			}
		}
		return lock, lockFileName
	}
	if isFile(filepath.Join(project, skillsLockName)) {
		return readSkillsLock(filepath.Join(project, skillsLockName)), skillsLockName
	}
	return nil, ""
}

// readSkillsLock reads the lock file of `npx skills`, versions 1 (which has no
// commits) and 2.
func readSkillsLock(file string) *projectLock {
	var data struct {
		Version int `json:"version"`
		Skills  map[string]struct {
			Source, SourceURL, SourceType, Ref, Commit, SkillPath, SkillName string
		} `json:"skills"`
	}
	if err := json.Unmarshal([]byte(readFile(file)), &data); err != nil {
		die("%s: %v", skillsLockName, err)
	}
	if data.Version != 1 && data.Version != 2 {
		die("%s has version %d; aitools reads versions 1 and 2", skillsLockName, data.Version)
	}
	lock := newLock()
	for key, e := range data.Skills {
		tool := &lockedTool{Source: e.Source, Commit: e.Commit}
		name := skillDirName(key)
		lock.Skills[name] = tool
		if e.SkillPath != "" {
			tool.Path = filepath.ToSlash(filepath.Dir(filepath.FromSlash(e.SkillPath)))
		}
		switch e.SourceType {
		case "github", "gitlab", "git":
			address := e.SourceURL
			if address == "" && e.SourceType == "github" {
				address = e.Source
			}
			if failed := attempt(func() {
				src := parseSource(address)
				src.SubPath = ""
				if e.Ref != "" {
					src.Ref = e.Ref
				}
				tool.Source = lockAddress(src.finish())
			}); failed != nil || address == "" {
				tool.problem = "its source is not one aitools can read"
			}
		case "local":
			if !filepath.IsAbs(e.Source) && !strings.HasPrefix(e.Source, ".") {
				tool.Source = "./" + e.Source
			}
		default:
			tool.problem = fmt.Sprintf("it comes from a source of type %q, which only npx skills can read", e.SourceType)
		}
		if tool.problem == "" && e.SkillName != "" && skillDirName(e.SkillName) != name {
			tool.problem = "it is " + e.SkillName + " under another name, which only npx skills can do"
		}
	}
	return lock
}

// writeLock saves the lock, or removes it when it lists nothing and hides no
// skills-lock.json.
func writeLock(project string, lock *projectLock, note string) {
	file := filepath.Join(project, lockFileName)
	existed := isFile(file)
	if lock.size() == 0 && !isFile(filepath.Join(project, skillsLockName)) {
		if existed {
			trashPath(file)
			fmt.Printf("removed %s, which had no tools left\n", lockFileName)
		}
		return
	}
	text, err := marshalJSON(lock)
	if err != nil {
		die("cannot encode %s: %v", lockFileName, err)
	}
	if existed && readFile(file) == text+"\n" {
		return
	}
	writeKept(file, text+"\n")
	verb := "updated"
	if !existed {
		verb = "created"
	}
	fmt.Printf("%s %s%s\n", verb, lockFileName, note)
}

// ownLock returns the lock to change: that of aitools or, when the project has
// only a skills-lock.json, a new one with its skills. The note says so.
func ownLock(project string) (lock *projectLock, note string) {
	lock, name := readLock(project)
	if lock == nil {
		return newLock(), ""
	}
	if name == lockFileName {
		return lock, ""
	}
	for _, skill := range sortedKeys(lock.Skills) {
		if problem := lock.Skills[skill].problem; problem != "" {
			warn("%s is left out of %s: %s", skill, lockFileName, problem)
			delete(lock.Skills, skill)
		}
	}
	return lock, fmt.Sprintf(", with the skills of %s; aitools no longer reads that file here", skillsLockName)
}

// lockAddress is a remote source as written to a lock file, without the user
// of a web address, which is private and may be a token.
func lockAddress(src *Source) string {
	if u, err := url.Parse(src.Address); err == nil && u.User != nil && strings.HasPrefix(u.Scheme, "http") {
		u.User = nil
		clean := *src
		clean.Address = u.String()
		return clean.finish().URL
	}
	return src.URL
}

// projectInstalls are the tools recorded in a project.
func projectInstalls(data *stateData, project string) []*installEntry {
	var out []*installEntry
	for i := range data.Installs {
		if e := &data.Installs[i]; e.Scope == "local" && e.Project == project {
			out = append(out, e)
		}
	}
	return out
}

// lockTools records in the lock file the tools a command installed or updated,
// and tools it left alone that the file does not list yet. An update keeps the
// source of a listed tool; only an install can change it.
func lockTools(project string, data *stateData, updating bool, touched func(name string) bool) {
	lock, note := ownLock(project)
	done := map[string]bool{}
	installs := projectInstalls(data, project)
	for i := len(installs) - 1; i >= 0; i-- { // the latest install of a tool counts
		e := installs[i]
		kind, name := e.kind(), e.toolName()
		if done[kind+" "+name] {
			continue
		}
		listed := lock.tools(kind)[name]
		if listed != nil && !touched(name) {
			continue
		}
		tool := findTool(catalogs[e.Source], kind, name)
		if tool == nil || !tool.installedAs(e, project) {
			continue
		}
		done[kind+" "+name] = true
		fresh, problem := tool.lock(project)
		if problem != "" {
			if touched(name) {
				fmt.Printf("note: %s is not recorded in %s: %s\n", name, lockFileName, problem)
			}
			continue
		}
		if listed != nil {
			if updating && listed.Source != fresh.Source {
				continue
			}
			if listed.Source == fresh.Source && listed.Hash == fresh.Hash {
				fresh.Commit, fresh.Path = listed.Commit, listed.Path
			}
			fresh.Platforms = listed.Platforms
		}
		if listed == nil || listed.Platforms != nil {
			fresh.Platforms = withInstalled(fresh.Platforms, installs, kind, name)
		}
		lock.tools(kind)[name] = fresh
	}
	if lock.size() > 0 {
		writeLock(project, lock, note)
	}
}

// withInstalled adds the platforms a tool is installed for, in order.
func withInstalled(platforms []string, installs []*installEntry, kind, name string) []string {
	for _, e := range installs {
		if e.kind() == kind && e.toolName() == name {
			platforms = append(platforms, e.Platform)
		}
	}
	var out []string
	for _, p := range platformOrder {
		if contains(platforms, p) {
			out = append(out, p)
		}
	}
	return out
}

// unlockTools removes uninstalled tools from the lock file, or only some of
// their platforms.
func unlockTools(project, kind string, names, platforms []string, data *stateData) {
	if lock, _ := readLock(project); lock == nil || !anyKey(lock.tools(kind), names) {
		return
	}
	lock, note := ownLock(project)
	installs := projectInstalls(data, project)
	for _, name := range names {
		tool := lock.tools(kind)[name]
		if tool == nil {
			continue
		}
		var left []string
		if platforms != nil {
			have := tool.Platforms
			if have == nil {
				have = defaultPlatforms(platformOrder)
			}
			for _, p := range have {
				if !contains(platforms, p) {
					left = append(left, p)
				}
			}
		}
		if tool.Platforms = withInstalled(left, installs, kind, name); tool.Platforms == nil {
			delete(lock.tools(kind), name)
		}
	}
	writeLock(project, lock, note)
}

func anyKey(m map[string]*lockedTool, names []string) bool {
	for _, name := range names {
		if m[name] != nil {
			return true
		}
	}
	return false
}

// repoTool is a skill or an MCP server as a repository offers it.
type repoTool struct {
	skill  *Skill
	server *McpServer
}

func findTool(cat *catalog, kind, name string) *repoTool {
	if cat == nil {
		return nil
	}
	if kind == "mcp" {
		if server, ok := findMcp(cat, name); ok {
			return &repoTool{server: server}
		}
	} else if skill, ok := findSkill(cat, name); ok {
		return &repoTool{skill: &skill}
	}
	return nil
}

func (t *repoTool) platforms() []string {
	if t.server != nil {
		return t.server.Platforms
	}
	return t.skill.Platforms
}

// installedAs reports whether a recorded install is of this version.
func (t *repoTool) installedAs(e *installEntry, project string) bool {
	if t.server != nil {
		return e.Fingerprint == mcpFingerprint(t.server)
	}
	target := makeTarget(e.Platform, "local", project, t.skill.Name).at(e.place())
	return e.Fingerprint == skillFingerprint(*t.skill, target)
}

// files lists the repository files that make up the tool on any machine, the
// directory they are in, and the manifest that applies to it.
func (t *repoTool) files(project string) (files []string, dir, root string) {
	add := func(pairs []filePair) {
		for _, p := range pairs {
			files = append(files, p.src)
		}
	}
	if s := t.server; s != nil {
		add(expandMcpFiles(s, serverDir(s.Name)))
		for _, system := range sortedKeys(s.Binaries) {
			files = append(files, resolve(s.Binaries[system]))
		}
		if s.Binary != "" {
			files = append(files, resolve(s.Binary))
		}
		return uniqueStrings(append(files, resolve(s.ManifestFile))), s.Path, s.Root
	}
	for _, p := range t.skill.Platforms {
		add(expandInstall(*t.skill, t.skill.Manifest, makeTarget(p, "local", project, t.skill.Name)))
	}
	for _, m := range []string{filepath.Join(t.skill.Path, manifestName), filepath.Join(t.skill.Root, manifestName)} {
		if isFile(m) {
			files = append(files, resolve(m))
		}
	}
	return uniqueStrings(files), t.skill.Path, t.skill.Root
}

// hash identifies what the repository offers, independently of the machine.
func (t *repoTool) hash(project string) string {
	files, dir, root := t.files(project)
	lines := []string{}
	for _, f := range files {
		if filepath.Base(f) == manifestName && filepath.Dir(f) == resolve(root) {
			continue // other tools' changes to it would count too
		}
		lines = append(lines, "file "+relIn(resolve(dir), f)+" "+fileHash(f))
	}
	if t.server != nil {
		settings, _ := json.Marshal(t.server.Settings)
		lines = append(lines, "settings "+string(settings))
	}
	return hashLines(lines)
}

// lock describes the tool for the lock file, or says why it cannot be there.
func (t *repoTool) lock(project string) (tool *lockedTool, problem string) {
	var source, path string
	if t.server != nil {
		source = t.server.Source
	} else {
		source, path = t.skill.Source, relIn(t.skill.Root, t.skill.Path)
	}
	if failed := attempt(func() {
		tool = &lockedTool{Path: path, Hash: t.hash(project)}
		src := parseSource(source)
		if src.Kind == "remote" {
			tool.Source, tool.Commit = lockAddress(src), readSnapshotMeta(src.cacheDir()).Commit
			return
		}
		if isInside(src.LocalPath, project) {
			tool.Source = "./" + relIn(project, src.LocalPath)
			return
		}
		tool.Source, tool.Commit, problem = t.published(project, src.LocalPath)
	}); failed != nil {
		return nil, failed.msg
	}
	return tool, problem
}

// published finds where others can get a tool that was installed from a
// directory of this machine: the remote of its Git clone, if the commit that
// is checked out was pushed and has the tool as it is in the directory.
func (t *repoTool) published(project, dir string) (source, commit, problem string) {
	where := "it was installed from " + display(dir) + ", "
	bin, err := exec.LookPath("git")
	if err != nil {
		return "", "", where + "which other machines do not have"
	}
	repo := gitRepo{bin, dir}
	line := func(args ...string) string {
		out, _ := repo.run(args...)
		return strings.TrimSpace(out)
	}
	top, address := line("rev-parse", "--show-toplevel"), line("config", "--get", "remote.origin.url")
	if top == "" || address == "" {
		return "", "", where + "which other machines do not have"
	}
	failed := attempt(func() {
		src := parseSource(address)
		if src.Kind != "remote" {
			die("the origin is not a remote repository")
		}
		if sub := relIn(resolve(top), resolve(dir)); sub != "." {
			src.SubPath = sub
			src.finish()
		}
		source = lockAddress(src)
	})
	if failed != nil {
		return "", "", where + "whose origin other machines cannot read"
	}
	files, tool, _ := t.files(project)
	if _, err := repo.run(append([]string{"ls-files", "--error-unmatch", "--"}, files...)...); err != nil {
		return "", "", where + "where some of its files are not committed"
	}
	if _, err := repo.run(append([]string{"diff", "--quiet", "HEAD", "--", resolve(tool)}, files...)...); err != nil {
		return "", "", where + "where it has changes that are not committed"
	}
	if line("branch", "-r", "--contains", "HEAD") == "" {
		return "", "", where + "whose latest commit is not pushed"
	}
	return source, line("rev-parse", "HEAD"), ""
}

// --- restore -------------------------------------------------------------------

var lockedCommit = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// lockedSource parses a source of the lock file of a project.
func lockedSource(tool *lockedTool, project string) *Source {
	if strings.HasPrefix(tool.Source, ".") {
		return parseSource(filepath.Join(project, filepath.FromSlash(tool.Source)))
	}
	return parseSource(tool.Source)
}

// findLocked reads the locked version of a tool. When what is already on the
// machine has the same content, nothing is downloaded.
func findLocked(kind, name string, want *lockedTool, project string, installs []*installEntry) *repoTool {
	src := lockedSource(want, project)
	// same reads a source that needs no download, if it has the locked content
	same := func(source *Source) (found *repoTool) {
		if want.Hash == "" || source.Kind == "remote" && !isDir(source.cacheDir()) {
			return nil
		}
		attempt(func() {
			if t := findTool(catalogFor(source), kind, name); t != nil && t.hash(project) == want.Hash {
				found = t
			}
		})
		return found
	}
	if t := same(src); t != nil {
		return t
	}
	for _, e := range installs {
		if e.kind() == kind && e.toolName() == name && strings.HasPrefix(e.Source, "/") {
			if t := same(parseSource(e.Source)); t != nil {
				return t
			}
		}
	}
	if src.Kind == "remote" {
		if want.Commit != "" && !lockedCommit.MatchString(want.Commit) {
			die("%q is not a commit", want.Commit)
		}
		// The snapshot that updates compare with must not be older than the
		// locked version, and may well have the same content.
		refreshOnce(src, want.Commit == "")
		if t := same(src); t != nil {
			return t
		}
		if want.Commit != "" && readSnapshotMeta(src.cacheDir()).Commit != want.Commit {
			src.Ref = want.Commit
			src.finish()
		}
	}
	var tool *repoTool
	failed := attempt(func() { tool = findTool(catalogFor(src), kind, name) })
	if kind == "skill" && want.Path != "" && src.SubPath == "" && (tool == nil || relIn(tool.skill.Root, tool.skill.Path) != want.Path) {
		// outside the places searched for skills, or one of several with its name
		attempt(func() {
			inner := *src
			inner.SubPath = want.Path
			if t := findTool(catalogFor(inner.finish()), kind, name); t != nil {
				tool, failed = t, nil
			}
		})
	}
	if failed != nil {
		panic(failed)
	}
	if tool == nil {
		die("%s does not have it", src.URL)
	}
	return tool
}

var refreshed = map[string]bool{}

// refreshOnce downloads a snapshot or brings it up to date, once per run. A
// failure matters only when the snapshot itself is what is needed.
func refreshOnce(src *Source, needed bool) {
	if refreshed[src.cacheKey()] {
		return
	}
	cached := isDir(src.cacheDir())
	changed := false
	failed := attempt(func() { changed = refreshSnapshot(src, false) })
	if failed != nil && needed {
		if !cached {
			panic(failed)
		}
		warn("cannot check %s for changes; using the cached copy: %s", src.Address, failed.msg)
	}
	refreshed[src.cacheKey()] = true
	if changed {
		catalogs = map[string]*catalog{} // they may describe the replaced files
	}
}

// cmdRestore installs what the lock file of a project lists.
func cmdRestore(args *cliArgs, data *stateData) {
	project := projectDir(args)
	lock, file := readLock(project)
	if lock == nil {
		die("%s has no %s or %s; name at least one tool, or pass --all", display(project), lockFileName, skillsLockName)
	}
	if lock.size() == 0 {
		fmt.Printf("%s lists no tools\n", file)
		return
	}
	filter := selectedPlatforms(args.platforms)
	var failed []string
	absent := map[string][]string{}
	restored, ready, unsupported, foreign := 0, 0, 0, false
	for _, kind := range []string{"skill", "mcp"} {
		tools := lock.tools(kind)
		for _, name := range sortedKeys(tools) {
			want := tools[name]
			var platforms []string
			for _, p := range platformOrder {
				switch {
				case want.Platforms != nil && !contains(want.Platforms, p), filter != nil && !contains(filter, p):
				case filter == nil && !agentInstalled(p):
					if want.Platforms != nil {
						absent[p] = append(absent[p], name)
					}
				default:
					platforms = append(platforms, p)
				}
			}
			if len(platforms) == 0 && want.problem == "" {
				continue
			}
			problem := attempt(func() {
				if want.problem != "" {
					die("%s", want.problem)
				}
				switch restoreTool(kind, name, want, platforms, project, args, data) {
				case restoreDone:
					restored++
				case restoreNotNeeded:
					ready++
				default:
					fmt.Printf("skipped %s, which does not support %s\n", name, strings.Join(platforms, ", "))
					unsupported++
				}
			})
			if problem != nil {
				warn("%s was not installed: %s", name, problem.msg)
				failed = append(failed, name)
				foreign = foreign || strings.Contains(problem.msg, "not installed by this tool")
			}
		}
	}
	for _, p := range platformOrder {
		if len(absent[p]) > 0 {
			fmt.Printf("skipped for %s, which is not installed here: %s\n", p, strings.Join(absent[p], ", "))
		}
	}
	if ready > 0 {
		fmt.Printf("already installed as in %s: %d of %d tools\n", file, ready, lock.size())
	}
	if restored+ready+unsupported+len(failed) == 0 && len(absent) == 0 {
		fmt.Printf("%s lists no tools for the selected platforms\n", file)
	}
	if len(failed) > 0 {
		hint := ""
		if foreign {
			hint = "; --force replaces tools that aitools did not install"
		}
		die("not restored from %s: %s%s", file, strings.Join(failed, ", "), hint)
	}
}

type restoreResult int

const (
	restoreDone restoreResult = iota
	restoreNotNeeded
	restoreUnsupported // by every platform wanted
)

// restoreTool installs the locked version of a tool where it is missing or has
// another version.
func restoreTool(kind, name string, want *lockedTool, platforms []string, project string, args *cliArgs, data *stateData) restoreResult {
	installs := projectInstalls(data, project)
	tool := findLocked(kind, name, want, project, installs)
	var supported []string
	for _, p := range platforms {
		if contains(tool.platforms(), p) {
			supported = append(supported, p)
		}
	}
	if len(supported) == 0 {
		return restoreUnsupported
	}
	// later updates follow the source in the lock file, not the pinned commit,
	// or the user's own directory if the tool was installed from there
	source := lockedSource(want, project).URL
	for _, e := range installs {
		if e.kind() == kind && e.toolName() == name && strings.HasPrefix(e.Source, "/") {
			attempt(func() {
				if t := findTool(catalogFor(parseSource(e.Source)), kind, name); t != nil {
					if l, problem := t.lock(project); problem == "" && l.Source == want.Source {
						source = e.Source
					}
				}
			})
		}
	}
	sub := args.with([]string{name}, false)
	sub.local, sub.scopeGlobal, sub.reuseSecrets = true, false, true
	cat := &catalog{}
	pl := places{kind, "local", project}
	var todo []string
	if kind == "skill" {
		skill := *tool.skill
		skill.Source = source
		cat.skills = []Skill{skill}
		for _, p := range supported {
			target := installedTarget(data, p, "local", project, name)
			e := pl.entry(data, name, p)
			if e != nil && isFile(filepath.Join(target.SkillDir, "SKILL.md")) && !skillIsNewer(skill, target, e) ||
				e == nil && adoptSkill(pl, skill, p, args.dryRun, data) {
				continue
			}
			todo = append(todo, p)
		}
	} else {
		server := *tool.server
		server.Source = source
		resolveBinary(&server) // the user's choice is saved under the source
		cat.mcps = []*McpServer{&server}
		dest, payload := "", ""
		if server.Binary != "" {
			dest = binaryDest(&server)
		}
		if len(server.Files) > 0 {
			payload = serverDir(name)
		}
		for _, p := range supported {
			config := pl.current(data, name, p)
			if e := pl.entry(data, name, p); e != nil && configHasServer(config, name) && !mcpIsNewer(&server, dest, payload, config, e) {
				continue
			}
			todo = append(todo, p)
		}
		if len(todo) > 0 && (dest != "" || payload != "") {
			print := mcpFingerprint(&server)
			for i := range data.Installs {
				if e := &data.Installs[i]; e.kind() == "mcp" && e.Name == name && (e.Scope != "local" || e.Project != project) && e.Fingerprint != print {
					warn("%s is also installed outside this project, and all its installs share their program files; they now use the version in the lock file", name)
					break
				}
			}
		}
	}
	if len(todo) == 0 {
		return restoreNotNeeded
	}
	sub.platforms = todo
	if kind == "skill" {
		skillCmdInstall(sub, cat, sub.names, data, false)
	} else {
		mcpCmdInstall(sub, cat, sub.names, data, false)
	}
	return restoreDone
}

// adoptSkill handles a skill that is in the project but has no record, as when
// it is committed or `npx skills` installed it. If the agent finds an
// identical copy, nothing is installed; a copy in the agent's own place is
// recorded.
func adoptSkill(pl places, skill Skill, platform string, dryRun bool, data *stateData) bool {
	for _, part := range pl.readers(platform) {
		for _, place := range part {
			target := makeTarget(platform, pl.scope, pl.project, skill.Name).at(place)
			if !isFile(filepath.Join(target.SkillDir, "SKILL.md")) || skillDirRecorded(data, target.SkillDir) || !sameContent(skill, target) {
				continue
			}
			if hasPlace(pl.homes(platform), place) && !isSymlink(target.SkillDir) && !dryRun {
				recordSkillInstall(data, planInstall(skill, target, data, nil, true, false))
				saveState(data)
			}
			return true
		}
	}
	return false
}

// sameContent reports whether a directory holds the files of a skill and no
// others, except files of the repository that aitools leaves out: `npx skills`
// installs what aitools.json excludes.
func sameContent(skill Skill, target Target) bool {
	same := false
	attempt(func() {
		keep := map[string]bool{}
		for _, p := range expandInstall(skill, skill.Manifest, target) {
			if fileHash(p.src) != fileHash(p.dest) {
				return
			}
			keep[relIn(resolve(target.SkillDir), p.dest)] = true
		}
		for _, extra := range staleFiles(resolve(target.SkillDir), keep) {
			if fileHash(extra) != fileHash(filepath.Join(skill.Path, relIn(resolve(target.SkillDir), extra))) {
				return
			}
		}
		same = true
	})
	return same
}

// updateLock records what a command did to the tools of a project.
func updateLock(args *cliArgs, data *stateData, changed bool) {
	if !args.local || args.dryRun {
		return
	}
	project := projectDir(args)
	updating := args.command == "update"
	if updating && !changed && !isFile(filepath.Join(project, lockFileName)) {
		return
	}
	lockTools(project, data, updating, func(name string) bool {
		return args.all || updating && len(args.names) == 0 || namesTool(args.names, name)
	})
}
