package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
)

// version is set at build time (see Makefile); plain go builds report the
// VCS revision instead.
var version = ""

func versionString() string {
	if version != "" {
		return version
	}
	rev, dirty := "", false
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = shortCommit(s.Value)
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	if rev == "" {
		return "dev"
	}
	if dirty {
		rev += "-dirty"
	}
	return "dev (" + rev + ")"
}

const aboutURL = "https://github.com/claudio-silva/aitools/blob/main/ABOUT.md"

type cliArgs struct {
	command     string
	repo        string
	names       []string
	scopeGlobal bool
	local       bool
	directory   string
	platforms   []string
	all         bool
	dryRun      bool
	showVersion bool
	// reuseSecrets is set when a lock file is restored
	reuseSecrets bool
	raw          bool
	remove       bool
	force        bool
	keys         bool
	// MCP binaries and manifest versions
	chooseBinary, noVersionCheck bool
	// sync
	send, receive                bool
	overwrite, merge, updateMode bool
	bootstrap, autoUpdate        bool
	syncSkills, syncMcp          bool
	syncRules, yes               bool
	listAlias                    bool
	saveAlias, deleteAlias       *string
}

func (a *cliArgs) with(names []string, all bool) *cliArgs {
	copy := *a
	copy.names = names
	copy.all = all
	return &copy
}

var boolLong = map[string]func(*cliArgs){
	"--global":           func(a *cliArgs) { a.scopeGlobal = true },
	"--local":            func(a *cliArgs) { a.local = true },
	"--all":              func(a *cliArgs) { a.all = true },
	"--dry-run":          func(a *cliArgs) { a.dryRun = true },
	"--version":          func(a *cliArgs) { a.showVersion = true },
	"--raw":              func(a *cliArgs) { a.raw = true },
	"--remove":           func(a *cliArgs) { a.remove = true },
	"--force":            func(a *cliArgs) { a.force = true },
	"--keys":             func(a *cliArgs) { a.keys = true },
	"--choose-binary":    func(a *cliArgs) { a.chooseBinary = true },
	"--no-version-check": func(a *cliArgs) { a.noVersionCheck = true },
	// sync (direction and mode flags deliberately have no short forms)
	"--send":        func(a *cliArgs) { a.send = true },
	"--receive":     func(a *cliArgs) { a.receive = true },
	"--overwrite":   func(a *cliArgs) { a.overwrite = true },
	"--merge":       func(a *cliArgs) { a.merge = true },
	"--update":      func(a *cliArgs) { a.updateMode = true },
	"--bootstrap":   func(a *cliArgs) { a.bootstrap = true },
	"--auto-update": func(a *cliArgs) { a.autoUpdate = true },
	"--sync-skills": func(a *cliArgs) { a.syncSkills = true },
	"--sync-mcp":    func(a *cliArgs) { a.syncMcp = true },
	"--sync-rules":  func(a *cliArgs) { a.syncRules = true },
	"--yes":         func(a *cliArgs) { a.yes = true },
	"--list-alias":  func(a *cliArgs) { a.listAlias = true },
	"--help":        func(a *cliArgs) {},
}
var valueLong = map[string]func(*cliArgs, string){
	"--directory":    func(a *cliArgs, v string) { a.directory = v },
	"--platform":     func(a *cliArgs, v string) { a.platforms = append(a.platforms, v) },
	"--save-alias":   func(a *cliArgs, v string) { a.saveAlias = &v },
	"--delete-alias": func(a *cliArgs, v string) { a.deleteAlias = &v },
}
var boolShort = map[byte]func(*cliArgs){
	'g': func(a *cliArgs) { a.scopeGlobal = true },
	'l': func(a *cliArgs) { a.local = true },
	'a': func(a *cliArgs) { a.all = true },
	'n': func(a *cliArgs) { a.dryRun = true },
	'f': func(a *cliArgs) { a.force = true },
	'h': func(a *cliArgs) {},
}
var valueShort = map[byte]func(*cliArgs, string){
	'C': func(a *cliArgs, v string) { a.directory = v },
	'p': func(a *cliArgs, v string) { a.platforms = append(a.platforms, v) },
}

// parseArgs parses command + flags + positionals; the first positional that
// looks like a repo source becomes args.repo.
func parseArgs(argv []string) *cliArgs {
	args := &cliArgs{}
	if len(argv) == 0 {
		return args
	}
	args.command = argv[0]
	var positional []string
	i := 1
	bareDirOK := args.command == "use"
	for ; i < len(argv); i++ {
		tok := argv[i]
		if tok == "--" {
			i++
			break
		}
		if tok == "-" || !strings.HasPrefix(tok, "-") {
			positional = append(positional, tok)
			continue
		}
		if strings.HasPrefix(tok, "--") {
			name, value, hasValue := strings.Cut(tok, "=")
			if fn, ok := boolLong[name]; ok {
				if hasValue {
					die("%s does not take a value", name)
				}
				fn(args)
				continue
			}
			if fn, ok := valueLong[name]; ok {
				if !hasValue {
					i++
					if i >= len(argv) {
						die("%s needs a value", name)
					}
					value = argv[i]
				}
				fn(args, value)
				continue
			}
			die("unknown option %s", name)
		}
		// short bundle; a value flag consumes the rest of the token or the next arg
		chars := tok[1:]
		for j := 0; j < len(chars); j++ {
			c := chars[j]
			if fn, ok := boolShort[c]; ok {
				fn(args)
				continue
			}
			if fn, ok := valueShort[c]; ok {
				value := chars[j+1:]
				if value == "" {
					i++
					if i >= len(argv) {
						die("-%c needs a value", c)
					}
					value = argv[i]
				}
				fn(args, value)
				break
			}
			die("unknown option -%c", c)
		}
	}
	for ; i < len(argv); i++ {
		positional = append(positional, argv[i])
	}
	// split repo from tool names; sync's positional is a host, never a repo
	// (git@host:2222 would otherwise look like a repository)
	if args.command != "sync" && len(positional) > 0 && looksLikeSource(positional[0], bareDirOK) {
		args.repo = positional[0]
		positional = positional[1:]
	}
	args.names = positional
	return args
}

var commandNames = map[string]bool{
	"use": true, "install": true, "update": true, "uninstall": true,
	"list": true, "installed": true, "about": true, "info": true, "show": true,
	"pull": true, "cache": true, "setup": true, "help": true, "version": true,
	"self-update": true, "sync": true, "rules": true,
}

func validate(args *cliArgs) {
	cmd := args.command
	if cmd == "sync" {
		return // validateSync checks sync's options
	}
	if args.syncFlagsUsed() {
		die("--send, --receive, --overwrite, --merge, --update, --bootstrap, --auto-update, --sync-*, and --*-alias apply to sync")
	}
	if args.yes && cmd != "uninstall" && cmd != "update" {
		die("--yes applies to update, uninstall, and sync")
	}
	switch cmd {
	case "use":
		// a single positional is always the repo for use
		if args.repo == "" && len(args.names) == 1 {
			args.repo = args.names[0]
			args.names = nil
		}
		if len(args.names) > 0 {
			die("use takes at most one repo")
		}
		return
	case "cache":
		return
	case "rules":
		if args.scopeGlobal || args.local || args.directory != "" || args.all || args.raw || args.keys ||
			args.remove || args.showVersion || args.chooseBinary || args.noVersionCheck {
			die("rules takes only --platform, --dry-run, and --force")
		}
		return
	case "setup":
		if args.repo != "" || len(args.names) > 0 {
			die("setup does not take tool names")
		}
		return
	case "self-update":
		if args.scopeGlobal || args.local || args.directory != "" || len(args.platforms) > 0 ||
			args.all || args.force || args.raw || args.keys || args.remove || args.showVersion ||
			args.chooseBinary || args.noVersionCheck {
			die("self-update takes only an optional version and --dry-run")
		}
		return
	}
	if args.all && len(args.names) > 0 {
		die("pass tool names or --all, not both")
	}
	if (cmd == "install" || cmd == "uninstall") && !args.all && len(args.names) == 0 && !args.restores() {
		die("name at least one tool, or pass --all")
	}
	switch cmd {
	case "list", "installed", "about", "pull":
		if args.all {
			die("--all does not apply to %s", cmd)
		}
		if args.dryRun {
			die("--dry-run does not apply to %s", cmd)
		}
	}
	if cmd == "list" && (args.scopeGlobal || args.local || args.directory != "") {
		die("list shows tools in the repository; use installed for installs")
	}
	if cmd == "about" {
		if len(args.names) != 1 {
			die("about, info, and show need one tool name")
		}
		if args.scopeGlobal || args.local || args.directory != "" || len(args.platforms) > 0 {
			die("about, info, and show list a repository tool and do not take install options")
		}
	}
	if cmd == "pull" && (len(args.names) > 0 || args.scopeGlobal || args.local ||
		args.directory != "" || len(args.platforms) > 0) {
		die("pull updates the source repository and does not take tool or install options")
	}
	if args.showVersion && cmd != "installed" {
		die("--version applies to installed")
	}
	if args.raw && cmd != "install" && cmd != "update" {
		die("--raw applies to install and update")
	}
	if args.force && cmd != "install" && cmd != "uninstall" && cmd != "update" {
		die("--force applies to install, update, and uninstall")
	}
	if args.chooseBinary && (cmd != "install" && cmd != "update" || len(args.names) == 0) {
		die("--choose-binary applies to install and update, with the names of the MCP servers")
	}
	if args.keys && cmd != "update" {
		die("--keys applies to update")
	}
}

// restores reports whether install restores a project's lock file.
func (a *cliArgs) restores() bool {
	return a.command == "install" && a.local && !a.scopeGlobal && a.repo == "" && !a.all && len(a.names) == 0
}

// probeForeign checks whether name has an unrecorded presence: a skill dir
// or an MCP config entry under the selected scopes/platforms.
func probeForeign(name string, args *cliArgs) (skill, mcp bool) {
	scopes := selectedScopes(args, "global")
	platformFilter := selectedPlatforms(args.platforms)
	project := ""
	if contains(scopes, "local") {
		project = projectDir(args)
	}
	platforms := platformFilter
	if platforms == nil {
		platforms = platformOrder
	}
	for _, scope := range scopes {
		p := ""
		if scope == "local" {
			p = project
		}
		for _, platform := range platforms {
			for _, dir := range (places{"skill", scope, p}).homes(platform) {
				skill = skill || present(filepath.Join(dir, name))
			}
			for _, config := range (places{"mcp", scope, p}).homes(platform) {
				mcp = mcp || configHasServer(config, name)
			}
		}
	}
	return skill, mcp
}

// partitionTools splits names into skill and MCP names for a catalog.
func partitionTools(args *cliArgs, cat *catalog, data *stateData, receipts bool) (skillNames, mcpNames []string) {
	names := args.names
	repoSkills := map[string]bool{}
	repoMcps := map[string]bool{}
	if cat != nil {
		for _, s := range cat.skills {
			repoSkills[s.Name] = true
		}
		for _, m := range cat.mcps {
			repoMcps[m.Name] = true
		}
	}
	knownSkills := map[string]bool{}
	knownMcps := map[string]bool{}
	for k, v := range repoSkills {
		knownSkills[k] = v
	}
	for k, v := range repoMcps {
		knownMcps[k] = v
	}
	if receipts {
		for i := range data.Installs {
			e := &data.Installs[i]
			if e.kind() == "mcp" && e.Name != "" {
				knownMcps[e.Name] = true
			} else if e.kind() == "skill" && e.Skill != "" {
				knownSkills[e.Skill] = true
			}
		}
	}
	var unknown, both []string
	for _, name := range names {
		if slug := skillDirName(name); !knownSkills[name] && !knownMcps[name] && knownSkills[slug] {
			name = slug
		}
		inSkill, inMcp := knownSkills[name], knownMcps[name]
		switch {
		case inSkill && inMcp:
			both = append(both, name)
		case inSkill:
			skillNames = append(skillNames, name)
		case inMcp:
			mcpNames = append(mcpNames, name)
		case args.force && args.command == "uninstall":
			// foreign name: probe for an unrecorded presence
			hasSkill, hasMcp := probeForeign(name, args)
			if hasSkill {
				skillNames = append(skillNames, name)
			}
			if hasMcp {
				mcpNames = append(mcpNames, name)
			}
			if !hasSkill && !hasMcp {
				fmt.Printf("%s is not installed\n", name)
			}
		default:
			unknown = append(unknown, name)
		}
	}
	if len(both) > 0 {
		die("%s matches both a skill and an MCP server", strings.Join(both, ", "))
	}
	if len(unknown) > 0 {
		die("unknown tool: %s", strings.Join(unknown, ", "))
	}
	return skillNames, mcpNames
}

func cmdListTools(args *cliArgs, cat *catalog, nameFilter map[string]bool) {
	platformFilter := selectedPlatforms(args.platforms)
	platforms := platformFilter
	if platforms == nil {
		platforms = platformOrder
	}
	for _, platform := range platforms {
		fmt.Println(platform)
		var rows []string
		for _, skill := range cat.skills {
			if contains(skill.Platforms, platform) && (len(nameFilter) == 0 && !skill.Internal || nameFilter[skill.Name]) {
				rows = append(rows, skill.Name)
			}
		}
		for _, server := range cat.mcps {
			if contains(server.Platforms, platform) && (len(nameFilter) == 0 || nameFilter[server.Name]) {
				rows = append(rows, server.Name+"  (mcp)")
			}
		}
		sort.Slice(rows, func(i, j int) bool {
			return strings.Fields(rows[i])[0] < strings.Fields(rows[j])[0]
		})
		if len(rows) == 0 {
			fmt.Println("  (none)")
		} else {
			for _, row := range rows {
				fmt.Printf("  %s\n", row)
			}
		}
		fmt.Println()
	}
}

// mergedCatalog builds one lookup view over every relevant repository: each
// recorded source first (a tool's origin repo wins for it), then the effective
// source for names nothing else provides. Each tool keeps its own Root and
// Source, so manifests and mtimes resolve against the right snapshot.
func mergedCatalog(repoArg string, data *stateData) *catalog {
	merged := &catalog{}
	seenSkill := map[string]bool{}
	seenMcp := map[string]bool{}
	add := func(cat *catalog, only map[string]bool) {
		if cat == nil {
			return
		}
		for _, s := range cat.skills {
			if seenSkill[s.Name] || (only != nil && !only[s.Name]) {
				continue
			}
			seenSkill[s.Name] = true
			merged.skills = append(merged.skills, s)
		}
		for _, srv := range cat.mcps {
			if seenMcp[srv.Name] || (only != nil && !only[srv.Name]) {
				continue
			}
			seenMcp[srv.Name] = true
			merged.mcps = append(merged.mcps, srv)
		}
	}
	// an explicit repo argument always takes precedence
	explicitURL := ""
	if repoArg != "" {
		src := parseSource(repoArg)
		add(catalogFor(src), nil)
		explicitURL = src.URL
	}
	seenSources := map[string]bool{}
	for i := range data.Installs {
		e := &data.Installs[i]
		if e.Source == "" || e.Source == explicitURL || seenSources[e.Source] {
			continue
		}
		seenSources[e.Source] = true
		cat := tryCatalog(parseSource(e.Source))
		if cat == nil {
			continue
		}
		// only the tools actually recorded from this source
		names := map[string]bool{}
		for j := range data.Installs {
			oe := &data.Installs[j]
			if oe.Source == e.Source {
				if oe.kind() == "skill" {
					names[oe.Skill] = true
				} else {
					names[oe.Name] = true
				}
			}
		}
		add(cat, names)
	}
	if src := effectiveSource(repoArg); src != nil {
		add(tryCatalog(src), nil)
	}
	return merged
}

func findSkill(cat *catalog, name string) (Skill, bool) {
	for _, s := range cat.skills {
		if s.Name == name {
			return s, true
		}
	}
	return Skill{}, false
}

func findMcp(cat *catalog, name string) (*McpServer, bool) {
	for _, s := range cat.mcps {
		if s.Name == name {
			return s, true
		}
	}
	return nil, false
}

func tryCatalog(src *Source) (cat *catalog) {
	if failed := attempt(func() { cat = catalogFor(src) }); failed != nil {
		warn("%s", failed.msg)
		return nil
	}
	return cat
}

func selectedScopes(args *cliArgs, def string) []string {
	var chosen []string
	if args.scopeGlobal {
		chosen = append(chosen, "global")
	}
	if args.local {
		chosen = append(chosen, "local")
	}
	if len(chosen) == 0 {
		return []string{def}
	}
	return chosen
}

func selectedPlatforms(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	var chosen []string
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			name := canonicalPlatform(strings.TrimSpace(part))
			if name == "" {
				continue
			}
			if !contains(platformOrder, name) {
				die("unknown platform %q; expected %s", name, strings.Join(platformOrder, ", "))
			}
			if !contains(chosen, name) {
				chosen = append(chosen, name)
			}
		}
	}
	return chosen
}

func projectDir(args *cliArgs) string {
	raw := args.directory
	if raw == "" {
		raw = cwd()
	}
	path := resolve(raw)
	if !isDir(path) {
		die("project directory does not exist: %s", path)
	}
	if path == resolve(homeDir()) {
		die("your home directory is not a project: its agent folders are the global ones; use --global, or -C a project directory")
	}
	return path
}

func installedScopes(args *cliArgs) ([]string, string) {
	var scopes []string
	if args.scopeGlobal {
		scopes = append(scopes, "global")
	}
	if args.local {
		scopes = append(scopes, "local")
	}
	if len(scopes) == 0 {
		scopes = []string{"global", "local"}
		if args.directory == "" && resolve(cwd()) == resolve(homeDir()) {
			scopes = []string{"global"} // its agent folders are the global ones
		}
	}
	if args.directory != "" && !contains(scopes, "local") {
		die("--directory is used with --local")
	}
	project := ""
	if contains(scopes, "local") {
		project = projectDir(args)
	}
	return scopes, project
}

// --- setup -------------------------------------------------------------------

func pathDirOnPath(dir string) bool {
	resolved := resolve(dir)
	for _, entry := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		if entry == "" {
			continue
		}
		if resolve(entry) == resolved {
			return true
		}
	}
	return false
}

func cmdSetup(remove bool) {
	exe := selfExe()
	var links []string
	for _, dir := range setupDirs() {
		links = append(links, dir+"/aitools")
	}
	if remove {
		removed := false
		for _, link := range links {
			isOurs := false
			if isSymlink(link) && resolve(link) == exe {
				isOurs = true
			} else if isFile(link) && sameFileContent(link, exe) {
				isOurs = true
			}
			if !isOurs {
				continue
			}
			os.Remove(link)
			fmt.Printf("removed %s\n", displayLink(link))
			removed = true
		}
		if !removed {
			die("no aitools copy or link in %s or %s", displayLink(links[0]), displayLink(links[1]))
		}
		return
	}
	// already installed?
	for _, link := range links {
		if isSymlink(link) && resolve(link) == exe {
			fmt.Printf("already set up: %s -> %s\n", displayLink(link), display(exe))
			return
		}
		if isFile(link) && sameFileContent(link, exe) {
			fmt.Printf("already set up: %s is this executable\n", displayLink(link))
			return
		}
	}
	// Links whose target is gone are dropped, and an older aitools copy is
	// replaced in place, so running setup again also updates the install.
	for _, link := range links {
		if isSymlink(link) && !exists(link) {
			os.Remove(link)
			fmt.Printf("removed broken link %s\n", displayLink(link))
		}
	}
	if old := olderCopy(links); old != "" {
		copyFile(exe, old)
		fmt.Printf("updated %s (aitools %s)\n", displayLink(old), versionString())
		warnIfShadowed(old)
		return
	}
	var available []string
	for _, dir := range setupDirs() {
		if pathDirOnPath(dir) {
			available = append(available, dir)
		}
	}
	if len(available) == 0 {
		die("~/bin and ~/.local/bin are not on PATH. Create one of them, add it to PATH, and run setup again.")
	}
	var skipped []string
	for _, dir := range available {
		link := filepath.Join(dir, "aitools")
		if isSymlink(link) {
			target := resolve(link)
			if target == exe {
				fmt.Printf("already linked: %s -> %s\n", displayLink(link), display(exe))
				return
			}
			skipped = append(skipped, fmt.Sprintf("%s links to %s", displayLink(link), display(target)))
			continue
		}
		if exists(link) {
			skipped = append(skipped, fmt.Sprintf("%s exists and is not a symlink", displayLink(link)))
			continue
		}
		if !isDir(dir) {
			if exists(dir) {
				skipped = append(skipped, fmt.Sprintf("%s exists and is not a directory", displayLink(dir)))
				continue
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				skipped = append(skipped, fmt.Sprintf("could not create %s: %v", displayLink(dir), err))
				continue
			}
		}
		if !writable(dir) {
			skipped = append(skipped, fmt.Sprintf("%s is not writable", displayLink(dir)))
			continue
		}
		copyFile(exe, link)
		os.Chmod(link, 0o755)
		fmt.Printf("installed %s (aitools %s)\n", displayLink(link), versionString())
		warnIfShadowed(link)
		offerRepoRemoval(exe)
		return
	}
	die("could not install aitools: %s", strings.Join(skipped, "; "))
}

// olderCopy returns the aitools binary among links that setup should update:
// the one PATH resolves first, else the first present. A regular file counts
// only when it is an aitools build, so a foreign "aitools" is never replaced.
func olderCopy(links []string) string {
	isCopy := func(path string) bool {
		if isSymlink(path) || !isFile(path) {
			return false
		}
		data, err := os.ReadFile(path)
		return err == nil && (bytes.Contains(data, []byte("github.com/claudio-silva/aitools")) ||
			bytes.Contains(data, []byte("github.com/claudio-silva/"+legacyName)))
	}
	if found, err := exec.LookPath("aitools"); err == nil {
		for _, link := range links {
			if found == link && isCopy(link) {
				return link
			}
		}
	}
	for _, link := range links {
		if isCopy(link) {
			return link
		}
	}
	return ""
}

func sameFileContent(a, b string) bool {
	da, err1 := os.ReadFile(a)
	db, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && string(da) == string(db)
}

func warnIfShadowed(link string) {
	found, err := exec.LookPath("aitools")
	if err != nil || resolve(found) == resolve(link) {
		return
	}
	fmt.Printf("note: aitools on PATH is %s, so %s is hidden\n", displayLink(found), displayLink(link))
}

// offerRepoRemoval suggests dropping the checkout the binary was run from,
// since the installed copy no longer needs it.
func offerRepoRemoval(exe string) {
	root := gitRootOf(exe)
	if root == "" || !isTTY(os.Stdin) || !isTTY(os.Stdout) {
		return
	}
	fmt.Printf("\nThe installed binary is self-contained. Remove the checkout at %s? [y/N] ", display(root))
	answer := readLine(bufio.NewReader(os.Stdin))
	if strings.EqualFold(strings.TrimSpace(answer), "y") {
		osTrash(root)
		fmt.Printf("removed %s\n", display(root))
	}
}

// gitRootOf returns the git worktree root containing path, or "".
func gitRootOf(path string) string {
	dir := filepath.Dir(path)
	for {
		if exists(dir + "/.git") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// --- main ---------------------------------------------------------------------

func main() {
	code := run(os.Args[1:])
	os.Exit(code)
}

func run(argv []string) (code int) {
	defer func() {
		if r := recover(); r != nil {
			if ue, ok := r.(*userError); ok {
				fmt.Fprintf(os.Stderr, "error: %s\n", ue.msg)
				code = 1
				return
			}
			panic(r)
		}
	}()
	if topic, ok := helpTopic(argv); ok {
		showHelp(topic)
		return 0
	}
	if len(argv) > 0 && (argv[0] == "--version" || argv[0] == "-v" || argv[0] == "version") {
		if len(argv) > 1 {
			die("%s takes no arguments", argv[0])
		}
		fmt.Printf("aitools %s\n", versionString())
		return 0
	}
	trashArgs = argv
	dryRunNoted = false
	migrateDirs()
	if len(argv) > 0 && argv[0] == "sync-peer" {
		cmdSyncPeer(argv[1:])
		return 0
	}
	// also after an error: the trash then holds what the failed run changed
	defer trashNotice()
	args := parseArgs(argv)
	rewriteCommented = args.force
	skipManifestVersion = args.noVersionCheck
	if args.command == "" {
		fmt.Println("usage: aitools <command> [options] [tool...]")
		return 1
	}
	if !commandNames[args.command] {
		die("unknown command %s; see aitools help", args.command)
	}
	if args.command == "info" || args.command == "show" {
		args.command = "about"
	}
	validate(args)
	switch args.command {
	case "use":
		cmdUse(args)
		return 0
	case "cache":
		cmdCache(args)
		return 0
	case "rules":
		cmdRules(args)
		return 0
	case "sync":
		cmdSync(args)
		return 0
	case "self-update":
		cmdSelfUpdate(args)
		return 0
	case "setup":
		cmdSetup(args.remove)
		return 0
	case "pull":
		return cmdPull(args)
	}
	data := loadState()
	receipts := args.command == "uninstall" || args.command == "installed"

	switch args.command {
	case "install":
		if args.restores() {
			cmdRestore(args, data)
			return 0
		}
		src := requireSource(args.repo)
		cat := catalogFor(src)
		skillNames, mcpNames := partitionTools(args, cat, data, false)
		if args.raw && !args.all && len(mcpNames) == 0 {
			die("--raw applies to MCP servers")
		}
		failed := attempt(func() {
			if args.all || len(skillNames) > 0 {
				skillCmdInstall(args.with(skillNames, args.all), cat, skillNames, data, args.all)
			}
			if args.all || len(mcpNames) > 0 {
				mcpCmdInstall(args.with(mcpNames, args.all), cat, mcpNames, data, args.all)
			}
		})
		// also after an error, for the tools that were installed
		updateLock(args, data, true)
		if failed != nil {
			panic(failed)
		}
	case "list":
		cat := catalogFor(requireSource(args.repo))
		nameFilter := map[string]bool{}
		for _, n := range args.names {
			nameFilter[n] = true
			nameFilter[skillDirName(n)] = true
		}
		cmdListTools(args, cat, nameFilter)
	case "about":
		cat := catalogFor(requireSource(args.repo))
		name := args.names[0]
		if _, ok := findSkill(cat, skillDirName(name)); ok {
			name = skillDirName(name)
		}
		if _, ok := findSkill(cat, name); ok {
			skillCmdAbout(args, cat, name, data)
		} else if _, ok := findMcp(cat, name); ok {
			mcpCmdAbout(args, cat, name, data)
		} else {
			die("unknown tool: %s", name)
		}
	case "installed":
		cat := mergedCatalog(args.repo, data)
		scopes, project := installedScopes(args)
		skillNames, mcpNames := partitionTools(args, cat, data, receipts)
		var sections []struct {
			Title  string
			Groups []installedGroup
		}
		// named tools of one kind leave out the other kind
		if len(args.names) == 0 || len(skillNames) > 0 {
			sections = append(sections, struct {
				Title  string
				Groups []installedGroup
			}{"Skills", collectInstalledSkills(args, cat, skillNames, data, scopes, project)})
		}
		if len(args.names) == 0 || len(mcpNames) > 0 {
			sections = append(sections, struct {
				Title  string
				Groups []installedGroup
			}{"MCP servers", collectInstalledMcps(args, cat, mcpNames, data, scopes, project)})
		}
		renderInstalled(sections, scopes, project)
	case "uninstall":
		cat := mergedCatalog(args.repo, data)
		skillNames, mcpNames := partitionTools(args, cat, data, receipts)
		if args.all || len(skillNames) > 0 {
			skillCmdUninstall(args.with(skillNames, args.all), cat, skillNames, data, args.all)
		}
		if args.all || len(mcpNames) > 0 {
			mcpCmdUninstall(args.with(mcpNames, args.all), cat, mcpNames, data, args.all)
		}
	case "update":
		refreshSources(args, data)
		var cat *catalog
		if args.repo != "" {
			cat = catalogFor(parseSource(args.repo))
		} else {
			cat = mergedCatalog("", data)
		}
		retired := retiredTools(args, cat, data)
		if len(args.names) > 0 {
			var rest []string
			for _, name := range args.names {
				gone := false
				for _, r := range retired {
					gone = gone || namesTool([]string{name}, r.name)
				}
				if !gone {
					rest = append(rest, name)
				}
			}
			if len(rest) == 0 {
				offerRemoval(retired, args, cat, data)
				return 0
			}
			args.names = rest
		}
		skillNames, mcpNames := partitionTools(args, cat, data, receipts)
		changed := false
		if len(skillNames) > 0 || (len(args.names) == 0 && len(cat.skills) > 0) {
			changed = skillCmdUpdate(args.with(skillNames, len(args.names) == 0), cat, skillNames, data, len(args.names) == 0) || changed
		}
		if len(mcpNames) > 0 || (len(args.names) == 0 && len(cat.mcps) > 0) {
			changed = mcpCmdUpdate(args.with(mcpNames, len(args.names) == 0), cat, mcpNames, data, len(args.names) == 0) || changed
		}
		if !changed && len(args.names) == 0 {
			fmt.Println("nothing to update")
		}
		updateLock(args, data, changed)
		offerRemoval(retired, args, cat, data)
	default:
		die("unknown command %s; see aitools help", args.command)
	}
	return 0
}
