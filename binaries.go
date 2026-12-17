package main

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Finding the binary of an MCP server for a system ("os/arch", in Go's
// names), in order of authority:
//
//  1. the manifest's "binaries" key;
//  2. a choice the user made earlier (config.json);
//  3. a file whose name or directory identifies the system, in the usual
//     build output directories;
//  4. an unlabelled <name> file there, if its header matches the system;
//  5. asking the user (prepareBinary), who sees the executables found.
//
// On install, aitools copies the binary for the running system to ~/bin or
// ~/.local/bin, and keeps every variant it identified in a stash
// (~/.local/share/aitools/binaries/<name>/). The stash is a snapshot of the
// installed version, so sync can give another host the binary matching what
// is installed here, without fetching a repository that may have moved on.

var runtimeSuffixRe = regexp.MustCompile(`^-([a-z0-9]+)-([a-z0-9]+)$`)

// binaryDirs are searched for binaries, in order of preference.
var binaryDirs = []string{"bin", "dist", "dist/bin", "build", "build/bin", "out", "release", "target"}

var osNames = map[string]string{
	"darwin": "darwin", "macos": "darwin", "mac": "darwin", "osx": "darwin",
	"linux": "linux", "windows": "windows", "win32": "windows", "win64": "windows", "freebsd": "freebsd",
}

var archNames = map[string]string{
	"arm64": "arm64", "aarch64": "arm64", "amd64": "amd64", "x64": "amd64",
	"386": "386", "i386": "386", "i686": "386",
	"universal": "*", "universal2": "*", "all": "*",
}

// Tokens of target triples and release names that say nothing about the
// system, e.g. x86_64-unknown-linux-gnu or imagen_2.0.1_linux_amd64_v1.
var ignoredTokens = map[string]bool{
	"unknown": true, "apple": true, "pc": true, "gnu": true, "musl": true, "msvc": true, "release": true,
}

var versionTokenRe = regexp.MustCompile(`^v?[0-9]+$`)

func currentSystem() string { return runtime.GOOS + "/" + runtime.GOARCH }

// systemOf derives "os/arch" from the words of a file's name and directories.
// arch is "*" for a universal binary and "" when no word names it. ok is
// false when some word is not recognized: the file is then something else
// (an archive, a checksum, another program).
func systemOf(label string) (goos, arch string, ok bool) {
	label = strings.ReplaceAll(strings.ToLower(label), "x86_64", "amd64")
	for _, token := range strings.FieldsFunc(label, func(r rune) bool { return strings.ContainsRune("-_./", r) }) {
		switch {
		case osNames[token] != "":
			if goos != "" && goos != osNames[token] {
				return "", "", false
			}
			goos = osNames[token]
		case archNames[token] != "":
			if arch != "" && arch != archNames[token] {
				return "", "", false
			}
			arch = archNames[token]
		case ignoredTokens[token] || versionTokenRe.MatchString(token):
		default:
			return "", "", false
		}
	}
	return goos, arch, true
}

// fileSystems reads an executable's header and returns the systems it runs
// on; nil when the format is not recognized (scripts, for example).
func fileSystems(p string) []string {
	if f, err := elf.Open(p); err == nil {
		defer f.Close()
		goos := "linux" // most toolchains leave the OS field unset
		if f.OSABI == elf.ELFOSABI_FREEBSD {
			goos = "freebsd"
		}
		arch := map[elf.Machine]string{elf.EM_X86_64: "amd64", elf.EM_AARCH64: "arm64", elf.EM_386: "386",
			elf.EM_ARM: "arm", elf.EM_RISCV: "riscv64"}[f.Machine]
		if arch == "" {
			arch = strings.ToLower(f.Machine.String())
		}
		return []string{goos + "/" + arch}
	}
	machoArch := func(c macho.Cpu) string {
		return map[macho.Cpu]string{macho.CpuAmd64: "amd64", macho.CpuArm64: "arm64", macho.Cpu386: "386"}[c]
	}
	if f, err := macho.Open(p); err == nil {
		defer f.Close()
		return []string{"darwin/" + machoArch(f.Cpu)}
	}
	if f, err := macho.OpenFat(p); err == nil {
		defer f.Close()
		var out []string
		for _, a := range f.Arches {
			out = append(out, "darwin/"+machoArch(a.Cpu))
		}
		return out
	}
	if f, err := pe.Open(p); err == nil {
		defer f.Close()
		return []string{"windows/" + map[uint16]string{pe.IMAGE_FILE_MACHINE_AMD64: "amd64",
			pe.IMAGE_FILE_MACHINE_ARM64: "arm64", pe.IMAGE_FILE_MACHINE_I386: "386"}[f.Machine]}
	}
	return nil
}

// runsOn reports whether p's header allows system; unknown formats pass.
func runsOn(p, system string) bool {
	systems := fileSystems(p)
	return systems == nil || contains(systems, system)
}

// matchesSystem reports whether one of systems is key, which may be "os/*".
func matchesSystem(systems []string, key string) bool {
	goos, anyArch := strings.CutSuffix(key, "/*")
	for _, s := range systems {
		if s == key || anyArch && strings.HasPrefix(s, goos+"/") {
			return true
		}
	}
	return false
}

// lookupBinary finds the entry for "os/arch": exact, then os/*, then */*.
func lookupBinary(m map[string]string, system string) string {
	goos, _, _ := strings.Cut(system, "/")
	for _, key := range []string{system, goos + "/*", "*/*"} {
		if p := m[key]; p != "" {
			return p
		}
	}
	return ""
}

// findBinaries searches base's build output directories (limited to dirs) for
// binaries of name. labelled maps systems to files; plain lists <name> files
// whose location says nothing about their system.
func findBinaries(base, name string, dirs []string) (labelled map[string]string, plain []string) {
	labelled = map[string]string{}
	for _, dir := range dirs {
		top := filepath.Join(base, filepath.FromSlash(dir))
		filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel := filepath.ToSlash(relIn(top, p))
			if d.IsDir() {
				// e.g. <os>/<arch>/ or <triple>/release/; no deeper
				if p != top && (strings.Count(rel, "/") >= 2 || skipWalkDir(d.Name())) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			file := strings.TrimSuffix(path.Base(rel), ".exe")
			if file != name && !strings.HasPrefix(file, name+"-") && !strings.HasPrefix(file, name+"_") && !strings.HasPrefix(file, name+".") {
				return nil
			}
			// the label is what remains of the directories and the file
			// name without the server's name
			var label []string
			if parent := path.Dir(rel); parent != "." {
				for _, part := range strings.Split(parent, "/") {
					if part != "bin" { // reached through its own entry, or <os>/bin
						label = append(label, strings.TrimPrefix(part, name))
					}
				}
			}
			label = append(label, strings.TrimPrefix(file, name))
			goos, arch, ok := systemOf(strings.Join(label, "/"))
			if !ok {
				return nil
			}
			if goos == "" {
				if arch == "" && !contains(plain, p) {
					plain = append(plain, p)
				}
				return nil
			}
			systems := fileSystems(p)
			var keys []string
			if arch == "" {
				keys = systems
				if keys == nil {
					keys = []string{goos + "/*"}
				}
			} else {
				keys = []string{goos + "/" + arch}
			}
			for _, key := range keys {
				if systems != nil && !matchesSystem(systems, key) || !strings.HasPrefix(key, goos+"/") {
					warn("%s is named for %s but is a %s binary; ignored", display(p), goos, strings.Join(systems, ", "))
					continue
				}
				if labelled[key] == "" {
					labelled[key] = p
				}
			}
			return nil
		})
	}
	return labelled, plain
}

// resolveBinary fills server.Binaries, Binary (for the running system), and,
// when the manifest rules the running system out, BinaryProblem.
func resolveBinary(server *McpServer) {
	system := currentSystem()
	where := relIn(server.Root, server.ManifestFile)
	server.Binary, server.BinaryProblem, server.Binaries = "", "", map[string]string{}
	if server.Explicit != nil {
		for key, p := range server.Explicit {
			if isFile(p) {
				server.Binaries[key] = p
			}
		}
		listed := lookupBinary(server.Explicit, system)
		switch {
		case listed == "":
			server.BinaryProblem = fmt.Sprintf("%s lists no binary for %s", where, system)
		case !isFile(listed):
			server.BinaryProblem = fmt.Sprintf("%s lists %s for %s, but the file does not exist", where, relIn(server.Root, listed), system)
		case !runsOn(listed, system):
			server.BinaryProblem = fmt.Sprintf("%s lists %s for %s, but it is a %s binary", where,
				relIn(server.Root, listed), system, strings.Join(fileSystems(listed), ", "))
		default:
			server.Binary = listed
		}
		return
	}
	// a server that does not use $BINARY only ships what is in bin/
	dirs := binaryDirs
	if !server.NeedsBinary {
		dirs = binaryDirs[:1]
	}
	labelled, plain := findBinaries(server.Path, server.Name, dirs)
	if server.NeedsBinary && resolve(server.Path) != resolve(server.Root) {
		more, morePlain := findBinaries(server.Root, server.Name, dirs)
		for key, p := range more {
			if labelled[key] == "" {
				labelled[key] = p
			}
		}
		plain = append(plain, morePlain...)
	}
	for system, rel := range savedChoices(server) {
		if p, ok := insideRoot(server.Root, server.Root, rel); ok && isFile(p) && runsOn(p, system) {
			labelled[system] = p
		}
	}
	for _, p := range plain {
		for _, system := range fileSystems(p) {
			if lookupBinary(labelled, system) == "" {
				labelled[system] = p
			}
		}
	}
	server.Binaries = labelled
	server.Binary = lookupBinary(labelled, system)
	// a <name> file in a format without a system, such as a script, is
	// portable; the manifest or the user can still say otherwise
	for _, p := range plain {
		if server.Binary == "" && fileSystems(p) == nil {
			server.Binary = p
			if len(labelled) == 0 {
				labelled["*/*"] = p // sync can send it anywhere
			}
		}
	}
}

// insideRoot resolves rel against dir and reports whether the result,
// symlinks included, stays inside the repository.
func insideRoot(root, dir, rel string) (string, bool) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "~") {
		return "", false
	}
	p := filepath.Join(dir, filepath.FromSlash(rel))
	return p, isInside(resolve(p), resolve(root))
}

// parseBinaries reads the manifest's "binaries" object: "os/arch", "os/*", or
// "*" to a path relative to the server directory, inside the repository.
func parseBinaries(v any, rel, root, dir string) map[string]string {
	if v == nil {
		return nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		die("%s: binaries must be an object of \"os/arch\": \"path\"", rel)
	}
	out := map[string]string{}
	for _, key := range sortedKeys(obj) {
		system, ok := parseSystem(key)
		if !ok {
			warn("%s: binaries: %q is not a system like linux/amd64, darwin/*, or *; ignored", rel, key)
			continue
		}
		s, _ := obj[key].(string)
		p, ok := insideRoot(root, dir, s)
		if !ok {
			die("%s: binaries %s must be a path inside the repository", rel, key)
		}
		out[system] = p
	}
	return out
}

var systemPartRe = regexp.MustCompile(`^[a-z0-9]+$`)

func parseSystem(key string) (string, bool) {
	if key == "*" {
		return "*/*", true
	}
	goos, arch, ok := strings.Cut(strings.ToLower(key), "/")
	if !ok || !systemPartRe.MatchString(goos) {
		return "", false
	}
	if known := osNames[goos]; known != "" {
		goos = known
	}
	if arch == "x86_64" {
		arch = "amd64"
	}
	if known := archNames[arch]; known != "" {
		arch = known
	}
	if arch != "*" && !systemPartRe.MatchString(arch) {
		return "", false
	}
	return goos + "/" + arch, true
}

// --- the user's choices ---------------------------------------------------------

var portableCache = map[string]string{}

// choiceKey identifies a server across hosts and checkouts: a local clone and
// its origin URL share their choices.
func choiceKey(source, name string) string {
	repo, ok := portableCache[source]
	if !ok {
		if repo = portableSource(source); repo == "" {
			repo = source
		}
		portableCache[source] = repo
	}
	return repo + "#" + name
}

func savedChoices(server *McpServer) map[string]string {
	cfg := loadConfig()
	if len(cfg.Binaries) == 0 {
		return nil
	}
	return cfg.Binaries[choiceKey(server.Source, server.Name)]
}

func saveChoice(key, system, rel string) {
	cfg := loadConfig()
	if cfg.Binaries == nil {
		cfg.Binaries = map[string]map[string]string{}
	}
	if cfg.Binaries[key] == nil {
		cfg.Binaries[key] = map[string]string{}
	}
	cfg.Binaries[key][system] = rel
	saveConfig(cfg)
}

// binaryCandidates lists the executables a user could mean: in the server's
// directory, or in the whole repository when there are none. Those that run
// on this system come first.
func binaryCandidates(server *McpServer) []string {
	for _, base := range uniqueStrings([]string{server.Path, server.Root}) {
		var fit, rest []string
		filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != base && skipWalkDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			systems := fileSystems(p)
			switch {
			case contains(systems, currentSystem()):
				fit = append(fit, p)
			case systems != nil || info.Mode().Perm()&0o111 != 0:
				rest = append(rest, p)
			}
			return nil
		})
		if found := append(fit, rest...); len(found) > 0 {
			return found
		}
	}
	return nil
}

func describeCandidate(server *McpServer, p string) string {
	kind := "script or unknown format"
	if systems := fileSystems(p); systems != nil {
		kind = strings.Join(systems, ", ")
		if contains(systems, currentSystem()) {
			kind += ", matches this system"
		}
	}
	return fmt.Sprintf("%s (%s)", relIn(server.Root, p), kind)
}

// canAsk and askLine are variables so tests can answer the prompt.
var (
	canAsk  = func() bool { return isTTY(os.Stdin) }
	askLine = func(prompt string) string {
		fmt.Print(prompt)
		return readStdinLine()
	}
)

// readStdinLine reads byte by byte: a buffered reader would swallow the
// answers to later prompts.
func readStdinLine() string {
	var line []byte
	buf := make([]byte, 1)
	for {
		n, err := os.Stdin.Read(buf)
		if n == 1 && buf[0] != '\n' {
			line = append(line, buf[0])
			continue
		}
		if n == 1 || err != nil {
			return strings.TrimSpace(string(line))
		}
	}
}

// prepareBinary makes sure server.Binary is settled before anything changes,
// asking the user when the repository does not settle it. False means the
// server has to be left out (with --all or a general update); for a server
// named on the command line that is an error instead.
func prepareBinary(server *McpServer, args *cliArgs, named bool) bool {
	fail := func(format string, a ...any) bool {
		msg := server.Name + ": " + fmt.Sprintf(format, a...)
		if named {
			die("%s", msg)
		}
		warn("skipped %s", msg)
		return false
	}
	if args.chooseBinary {
		if server.Explicit != nil {
			return fail("%s already assigns its binaries, so there is nothing to choose", relIn(server.Root, server.ManifestFile))
		}
		if !server.NeedsBinary {
			return fail("it does not run a shipped binary")
		}
	} else if !server.NeedsBinary || server.Binary != "" {
		return true
	}
	if server.BinaryProblem != "" {
		return fail("%s", server.BinaryProblem)
	}
	candidates := binaryCandidates(server)
	usable := 0
	var list []string
	for _, p := range candidates {
		if runsOn(p, currentSystem()) {
			usable++
		}
		list = append(list, describeCandidate(server, p))
	}
	if usable == 0 {
		return fail("the repository has no binary for %s", currentSystem())
	}
	if args.dryRun {
		fmt.Printf("%s: would ask which of %d executables to install\n", server.Name, len(candidates))
		return false
	}
	if !canAsk() {
		return fail("cannot tell which binary is for %s; run the command in a terminal to choose one of:\n    %s",
			currentSystem(), strings.Join(list, "\n    "))
	}
	fmt.Printf("Which file is the %s binary for %s?\n", server.Name, currentSystem())
	for i, line := range list {
		fmt.Printf("  %d. %s\n", i+1, line)
	}
	for {
		answer := askLine(fmt.Sprintf("Number (1-%d), or Enter to cancel: ", len(list)))
		if answer == "" {
			return fail("no binary chosen")
		}
		n, err := strconv.Atoi(answer)
		if err != nil || n < 1 || n > len(list) {
			continue
		}
		p := candidates[n-1]
		if !runsOn(p, currentSystem()) {
			fmt.Printf("%s does not run on %s.\n", relIn(server.Root, p), currentSystem())
			continue
		}
		saveChoice(choiceKey(server.Source, server.Name), currentSystem(), filepath.ToSlash(relIn(server.Root, p)))
		fmt.Printf("choice saved in %s; change it with --choose-binary\n", display(configFile()))
		resolveBinary(server)
		return true
	}
}

// portableSource makes a recorded source meaningful on another host: a local
// checkout becomes its origin URL, or "" when it has none (the target then
// gets updates through sync only). An ssh host alias becomes the real host,
// because the target's ~/.ssh/config may not define it.
func portableSource(source string) (out string) {
	if source == "" || strings.HasPrefix(source, "https://") {
		return source
	}
	attempt(func() {
		src := parseSource(source)
		if src.Kind == "local" {
			raw, err := exec.Command("git", "-C", source, "remote", "get-url", "origin").Output()
			if err != nil {
				return
			}
			if src = parseSource(strings.TrimSpace(string(raw))); src.Kind != "remote" {
				return
			}
		}
		out = src.URL
		if m := scpLike.FindStringSubmatch(src.Address); m != nil {
			if host := sshHostName(m[2]); host != strings.ToLower(m[2]) {
				out = parseSource(m[1] + "@" + host + ":" + m[3] + strings.TrimPrefix(src.URL, src.Address)).URL
			}
		}
	})
	return out
}

func binaryStashDir(name string) string {
	return filepath.Join(dataRoot(), "aitools", "binaries", name)
}

// makeExecutable adds the execute bits: repositories may ship binaries
// without them.
func makeExecutable(p string) {
	if st, err := os.Stat(p); err == nil && st.Mode().Perm()&0o111 != 0o111 {
		os.Chmod(p, st.Mode().Perm()|0o111)
	}
}

// stashBinaries replaces the stash of name with the server's per-runtime
// binaries (or removes it when the server ships none).
func stashBinaries(server *McpServer) {
	dir := binaryStashDir(server.Name)
	if len(server.Binaries) == 0 {
		if present(dir) {
			os.RemoveAll(dir)
		}
		return
	}
	tmp := dir + ".new"
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		die("cannot create %s: %v", display(tmp), err)
	}
	keys := sortedKeys(server.Binaries)
	sort.Strings(keys)
	for _, key := range keys {
		goos, arch, _ := strings.Cut(strings.ReplaceAll(key, "*", "all"), "/")
		p := filepath.Join(tmp, runtimeBinaryName(server.Name, goos, arch))
		copyFile(server.Binaries[key], p)
		makeExecutable(p)
	}
	os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		die("cannot write %s: %v", display(dir), err)
	}
}

// stashedBinary returns the stashed binary of name for goos/goarch, or "".
// "all" in a stash name stands for every arch, or every system.
func stashedBinary(name, goos, goarch string) string {
	for _, sys := range [][2]string{{goos, goarch}, {goos, "all"}, {"all", "all"}} {
		p := filepath.Join(binaryStashDir(name), runtimeBinaryName(name, sys[0], sys[1]))
		if isFile(p) && !isSymlink(p) {
			return p
		}
	}
	return ""
}

// dropStash removes name's stash once no install uses its binary.
func dropStash(name string) {
	if dir := binaryStashDir(name); present(dir) {
		os.RemoveAll(dir)
	}
}
