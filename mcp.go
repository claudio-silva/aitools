package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var placeholderRe = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)`)

type McpServer struct {
	Name        string
	Path        string
	Platforms   []string
	Settings    map[string]any
	Message     string
	Binary      string            // source binary for this system, "" when none is known
	Binaries    map[string]string // "os/arch" (arch or both may be *) → source binary
	Explicit    map[string]string // the manifest's binaries key, nil when absent
	NeedsBinary bool              // settings use $BINARY
	// BinaryProblem is why the manifest's binaries give this system nothing.
	BinaryProblem string
	Files         []manifestEntry
	Defaults      map[string]string // placeholder → value when it is not set
	Format        string            // the file that describes the server, if not aitools.json
	ManifestFile  string            // the file describing the server
	Root          string            // source repo root (local dir or cache snapshot)
	Source        string            // normalized source URL/path this server came from
}

func toSlice(v any, rel, key string) []any {
	if v == nil {
		return nil
	}
	s, ok := v.([]any)
	if !ok {
		die("%s: %s must be a list", rel, key)
	}
	return s
}

// mcpConfigPath is where an agent's MCP servers go. Where an agent reads
// several configs, this is the preferred one; overlap.go knows the others.
func mcpConfigPath(platform, scope, project string) string {
	if scope == "local" {
		if project == "" {
			die("local scope needs a project directory")
		}
		switch platform {
		case "codex":
			return filepath.Join(project, ".codex", "config.toml")
		case "claude-code":
			return filepath.Join(project, ".mcp.json")
		case "devin":
			return filepath.Join(project, ".devin", "mcp_config.json")
		case "agy":
			return filepath.Join(project, ".agents", "mcp_config.json")
		case "grok":
			return grokMcpConfigs(filepath.Join(project, ".grok"), project)[0]
		}
		die("unknown platform %q", platform)
	}
	switch platform {
	case "codex":
		return filepath.Join(codexHome(), "config.toml")
	case "claude-code":
		return filepath.Join(homeDir(), ".claude.json")
	case "devin":
		return filepath.Join(homeDir(), ".config", "devin", "mcp_config.json")
	case "agy":
		return filepath.Join(agyHome(), "mcp_config.json")
	case "grok":
		return grokMcpConfigs(grokHome(), homeDir())[0]
	}
	die("unknown platform %q", platform)
	return ""
}

func binaryDir() string {
	for _, dir := range setupDirs() {
		if isDir(dir) && writable(dir) {
			return dir
		}
	}
	die("neither ~/bin nor ~/.local/bin exists and is writable")
	return ""
}

func writable(dir string) bool {
	probe, err := os.CreateTemp(dir, ".aitools-")
	if err != nil {
		return false
	}
	probe.Close()
	os.Remove(probe.Name())
	return true
}

func binaryDest(server *McpServer) string {
	return filepath.Join(binaryDir(), server.Name)
}

// serverDir is the managed payload directory for file-shipping MCP servers.
func serverDir(name string) string {
	return filepath.Join(dataRoot(), "aitools", "mcp", name)
}

// serverDataDir is a directory where a server keeps data across updates
// ($SERVER_DATA, the ${PLUGIN_DATA} of plugins).
func serverDataDir(name string) string {
	return filepath.Join(dataRoot(), "aitools", "mcp-data", name)
}

func collectPlaceholders(value any) []string {
	var names []string
	switch v := value.(type) {
	case string:
		for _, m := range placeholderRe.FindAllStringSubmatch(v, -1) {
			names = append(names, m[1])
		}
	case map[string]any:
		for _, item := range v {
			names = append(names, collectPlaceholders(item)...)
		}
	case []any:
		for _, item := range v {
			names = append(names, collectPlaceholders(item)...)
		}
	}
	return uniqueStrings(names)
}

func replacePlaceholders(value any, mapping map[string]string) any {
	switch v := value.(type) {
	case string:
		return placeholderRe.ReplaceAllStringFunc(v, func(match string) string {
			name := match[1:]
			if sub, ok := mapping[name]; ok {
				return sub
			}
			return match
		})
	case map[string]any:
		out := map[string]any{}
		for key, item := range v {
			out[key] = replacePlaceholders(item, mapping)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = replacePlaceholders(item, mapping)
		}
		return out
	}
	return value
}

func resolveSettings(server *McpServer, commandPath, payloadDir string, raw, dryRun bool, reuse map[string]string) map[string]any {
	mapping := map[string]string{}
	if commandPath != "" {
		mapping["BINARY"] = resolve(commandPath)
	}
	if payloadDir != "" {
		mapping["SERVER_DIR"] = payloadDir
	}
	var names []string
	for _, name := range collectPlaceholders(server.Settings) {
		switch name {
		case "BINARY", "SERVER_DIR":
		case "SERVER_DATA":
			mapping[name] = serverDataDir(server.Name)
			if !dryRun {
				if err := os.MkdirAll(mapping[name], 0o755); err != nil {
					die("cannot create %s: %v", display(mapping[name]), err)
				}
			}
		default:
			names = append(names, name)
		}
	}
	var missing, reused []string
	for _, name := range names {
		if raw {
			continue
		}
		if value := os.Getenv(name); value != "" {
			mapping[name] = value
			continue
		}
		if value := reuse[name]; value != "" && !isPlaceholderValue(value, name) {
			mapping[name] = value
			reused = append(reused, "$"+name)
			continue
		}
		if value, ok := server.Defaults[name]; ok {
			mapping[name] = value
			continue
		}
		missing = append(missing, name)
	}
	if len(reused) > 0 {
		verb := "reusing"
		if dryRun {
			verb = "would reuse"
		}
		fmt.Printf("  %s %s\n", verb, strings.Join(reused, ", "))
	}
	if len(missing) > 0 && dryRun {
		var refs []string
		for _, n := range missing {
			refs = append(refs, "$"+n)
		}
		fmt.Println("  would prompt for " + strings.Join(refs, ", "))
	} else if len(missing) > 0 {
		if !isTTY(os.Stdin) {
			die("%s: set %s in the environment, or pass --raw to write placeholders",
				server.Name, strings.Join(missing, ", "))
		}
		for _, name := range missing {
			if value := hiddenPrompt(fmt.Sprintf("  %s: ", name)); value != "" {
				mapping[name] = value
			}
		}
	}
	return replacePlaceholders(deepCopy(server.Settings), mapping).(map[string]any)
}

// isTTY reports whether f is a real terminal. A ModeCharDevice check is not
// enough: /dev/null qualifies, which let non-interactive runs reach
// hiddenPrompt, read EOF, and silently write placeholders.
func isTTY(f *os.File) bool {
	_, err := tcGetAttr(f.Fd())
	return err == nil
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, item := range t {
			out[k] = deepCopy(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = deepCopy(item)
		}
		return out
	}
	return v
}

// --- TOML (codex config) -----------------------------------------------------

// tomlString renders a TOML basic string, escaping quotes, backslashes, and
// control characters (a secret with a newline must not break the file).
func tomlString(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlValue(value any) string {
	switch v := value.(type) {
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64, int, int64:
		return fmt.Sprintf("%v", v)
	case map[string]any:
		var parts []string
		for _, key := range sortedKeys(v) {
			parts = append(parts, tomlKey(key)+" = "+tomlValue(v[key]))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case []any:
		var parts []string
		for _, item := range v {
			parts = append(parts, tomlValue(item))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return tomlString(fmt.Sprintf("%v", value))
}

var bareKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func tomlKey(key string) string {
	if bareKeyRe.MatchString(key) {
		return key
	}
	return tomlString(key)
}

func settingsToToml(name string, settings map[string]any) string {
	lines := []string{fmt.Sprintf("[mcp_servers.%s]", name)}
	nested := map[string]map[string]any{}
	for _, key := range sortedKeys(settings) {
		value := settings[key]
		if sub, ok := value.(map[string]any); ok {
			nested[key] = sub
			continue
		}
		lines = append(lines, fmt.Sprintf("%s = %s", tomlKey(key), tomlValue(value)))
	}
	for _, nestedKey := range sortedKeys(nested) {
		lines = append(lines, "")
		lines = append(lines, fmt.Sprintf("[mcp_servers.%s.%s]", name, tomlKey(nestedKey)))
		for _, key := range sortedKeys(nested[nestedKey]) {
			lines = append(lines, fmt.Sprintf("%s = %s", tomlKey(key), tomlValue(nested[nestedKey][key])))
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// isMcpSectionHeader matches `[mcp_servers.<name>]` or `[mcp_servers.<name>.sub]`.
func isMcpSectionHeader(line, name string) bool {
	re := regexp.MustCompile(`^\[mcp_servers\.` + regexp.QuoteMeta(name) + `(\.[^\]]*)?\]`)
	return re.MatchString(line)
}

var mcpSectionRe = regexp.MustCompile(`(?m)^\[mcp_servers\.([A-Za-z0-9_-]+)(\.[^\]]+)?\]\s*$`)

// removeTomlServer drops the [mcp_servers.<name>] section (and its subtables).
func removeTomlServer(text, name string) string {
	var out []string
	skipping := false
	for _, line := range strings.SplitAfter(text, "\n") {
		if isMcpSectionHeader(strings.TrimRight(line, "\n"), name) {
			skipping = true
			continue
		}
		if skipping && strings.HasPrefix(line, "[") {
			skipping = false
		}
		if !skipping {
			out = append(out, line)
		}
	}
	cleaned := strings.Join(out, "")
	for strings.Contains(cleaned, "\n\n\n") {
		cleaned = strings.ReplaceAll(cleaned, "\n\n\n", "\n\n")
	}
	cleaned = strings.TrimSpace(cleaned)
	if cleaned != "" {
		cleaned += "\n"
	}
	return cleaned
}

// --- JSON configs ------------------------------------------------------------

func jsonServers(path string) map[string]any {
	data := loadJSONObject(path)
	servers, ok := data["mcpServers"]
	if !ok || servers == nil {
		return map[string]any{}
	}
	obj, ok := servers.(map[string]any)
	if !ok {
		die("%s: mcpServers must be an object", display(path))
	}
	return obj
}

func serverNames(path string) []string {
	if !exists(path) {
		return nil
	}
	if strings.HasSuffix(path, ".toml") {
		return tomlServerNames(readFile(path))
	}
	return sortedKeys(jsonServers(path))
}

func configHasServer(path, name string) bool {
	if !exists(path) {
		return false
	}
	if strings.HasSuffix(path, ".toml") {
		_, ok := tomlServers(readFile(path), display(path))[name]
		return ok
	}
	_, ok := jsonServers(path)[name]
	return ok
}

func configCommand(path, name string) string {
	if !exists(path) {
		return ""
	}
	if strings.HasSuffix(path, ".toml") {
		tomlServers(readFile(path), display(path)) // names the file on a parse error
		return tomlCommand(readFile(path), name)
	}
	entry, ok := jsonServers(path)[name].(map[string]any)
	if !ok {
		return ""
	}
	command, _ := entry["command"].(string)
	return command
}

// isPlaceholderValue reports whether value is an unresolved $NAME or ${NAME}
// placeholder rather than a filled-in secret.
func isPlaceholderValue(value, name string) bool {
	return value == "$"+name || value == "${"+name+"}"
}

// configEnv returns the env values recorded for name in config, or nil.
func configEnv(path, name string) map[string]string {
	if !exists(path) {
		return nil
	}
	if strings.HasSuffix(path, ".toml") {
		tomlServers(readFile(path), display(path)) // names the file on a parse error
		return tomlEnv(readFile(path), name)
	}
	entry, ok := jsonServers(path)[name].(map[string]any)
	if !ok {
		return nil
	}
	env, ok := entry["env"].(map[string]any)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for key, value := range env {
		if s, ok := value.(string); ok {
			out[key] = s
		}
	}
	return out
}

func writeJSONServer(path, name string, settings map[string]any) {
	data := loadJSONObject(path)
	servers, ok := data["mcpServers"].(map[string]any)
	if !ok {
		servers = map[string]any{}
		data["mcpServers"] = servers
	}
	servers[name] = settings
	writeJSONObject(path, data)
}

func removeJSONServer(path, name string) {
	if !exists(path) {
		return
	}
	data := loadJSONObject(path)
	servers, ok := data["mcpServers"].(map[string]any)
	if !ok {
		return
	}
	delete(servers, name)
	writeJSONObject(path, data)
}

func writeTomlServer(path, name string, settings map[string]any) {
	text := ""
	if exists(path) {
		text = readFile(path)
	}
	text = removeTomlServer(text, name)
	block := settingsToToml(name, settings)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if text != "" && !strings.HasSuffix(text, "\n\n") {
		text += "\n"
	}
	writeKept(path, text+block)
}

func removeTomlServerFile(path, name string) {
	if !exists(path) {
		return
	}
	writeKept(path, removeTomlServer(readFile(path), name))
}

// writeServer writes a server's entry in a platform's configuration, in the
// form that platform expects.
func writeServer(platform, path, name string, settings map[string]any) {
	settings = platformSettings(platform, settings)
	if strings.HasSuffix(path, ".toml") {
		writeTomlServer(path, name, settings)
	} else {
		writeJSONServer(path, name, settings)
	}
}

func removeServer(path, name string) {
	if strings.HasSuffix(path, ".toml") {
		removeTomlServerFile(path, name)
	} else {
		removeJSONServer(path, name)
	}
}

// --- binary / payload ---------------------------------------------------------

func copyBinary(server *McpServer, dest string, dryRun bool, verb string) {
	if resolve(dest) == resolve(server.Binary) {
		return
	}
	fmt.Printf("  %s %s\n", verb, display(dest))
	if dryRun {
		return
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		die("cannot create %s: %v", display(filepath.Dir(dest)), err)
	}
	copyFile(server.Binary, dest)
	makeExecutable(dest)
	if mtime, ok := fileMtime(server.Binary); ok {
		os.Chtimes(dest, mtime, mtime)
	}
	stashBinaries(server)
}

func copiedToHomeBin(path string) bool {
	parent := filepath.Dir(resolve(path))
	for _, dir := range setupDirs() {
		if parent == resolve(dir) {
			return true
		}
	}
	return false
}

func binaryStillNeeded(data *stateData, path string, skipKeys map[entryKey]bool) bool {
	wanted := resolve(expandHome(path))
	for i := range data.Installs {
		e := &data.Installs[i]
		if e.kind() != "mcp" || skipKeys[e.key()] {
			continue
		}
		if e.BinaryPath != "" && resolve(expandHome(e.BinaryPath)) == wanted {
			return true
		}
	}
	return false
}

// binaryRecorded reports whether some install record owns this binary path.
func binaryRecorded(data *stateData, path string) bool {
	for _, e := range data.Installs {
		if e.BinaryPath != "" && resolve(e.BinaryPath) == resolve(path) {
			return true
		}
	}
	return false
}

// serverDirRecorded reports whether some install record owns this payload dir.
func serverDirRecorded(data *stateData, path string) bool {
	for _, e := range data.Installs {
		if e.ServerDir != "" && resolve(e.ServerDir) == resolve(path) {
			return true
		}
	}
	return false
}

// guardForeignMcpDests refuses to touch a binary or payload destination the
// tool did not install. With force, a foreign payload dir is reported so the
// caller can clear it before copying; foreign binary files are overwritten.
// Returns true when payload exists but is not recorded.
func guardForeignMcpDests(data *stateData, srcBinary, dest, payload string, force bool) bool {
	if dest != "" && resolve(dest) != resolve(srcBinary) {
		switch {
		case isSymlink(dest):
			die("%s is a symlink; refusing to install over it. Remove the link manually.", displayLink(dest))
		case isDir(dest):
			die("%s is a directory; refusing to install over it", display(dest))
		case exists(dest) && !binaryRecorded(data, dest) && !force:
			die("%s already exists and was not installed by this tool. Move it aside, then run again.",
				display(dest))
		}
	}
	payloadForeign := false
	if payload != "" {
		switch {
		case isSymlink(payload):
			die("%s is a symlink; refusing to install over it. Remove the link manually.", displayLink(payload))
		case isDir(payload) && !serverDirRecorded(data, payload):
			if !force {
				die("%s already exists and was not installed by this tool. Move it aside, then run again.",
					display(payload))
			}
			payloadForeign = true
		}
	}
	return payloadForeign
}

func serverDirStillNeeded(data *stateData, path string, skipKeys map[entryKey]bool) bool {
	wanted := resolve(path)
	for i := range data.Installs {
		e := &data.Installs[i]
		if e.kind() != "mcp" || skipKeys[e.key()] {
			continue
		}
		if e.ServerDir != "" && resolve(e.ServerDir) == wanted {
			return true
		}
	}
	return false
}

// expandMcpFiles resolves the manifest's files list to src→dest pairs under
// serverDir, using the same source rules as skill manifests.
func expandMcpFiles(server *McpServer, destDir string) []filePair {
	vars := map[string]string{"SERVER_DIR": destDir, "HOME": homeDir()}
	var pairs []filePair
	seen := map[string]string{}

	add := func(src, dest string) {
		resolvedSrc := resolve(src)
		if !isInside(resolvedSrc, resolve(server.Path)) {
			die("%s: source escapes the server directory (%s)", server.Name, src)
		}
		resolvedDest := resolve(dest)
		if !isInside(resolvedDest, resolve(destDir)) || resolvedDest == resolve(destDir) {
			die("%s: destination must stay inside the server directory (%s)", server.Name, dest)
		}
		if prev, ok := seen[resolvedDest]; ok && prev != resolvedSrc {
			die("%s: %s is installed twice", server.Name, display(resolvedDest))
		}
		seen[resolvedDest] = resolvedSrc
		pairs = append(pairs, filePair{resolvedSrc, resolvedDest})
	}

	for _, entry := range server.Files {
		if entry.to == "" {
			sourceOK(server.Name, entry.from, false)
			src := filepath.Join(server.Path, entry.from)
			if !exists(src) {
				die("%s: missing %s", server.Name, entry.from)
			}
			for _, file := range filesUnder(server.Name, server.Path, src) {
				rel, _ := filepath.Rel(server.Path, file)
				add(file, filepath.Join(destDir, rel))
			}
			continue
		}
		destText := entry.to
		for _, token := range []string{"SERVER_DIR", "HOME"} {
			destText = strings.ReplaceAll(destText, "$"+token, vars[token])
		}
		if strings.Contains(destText, "$") {
			die("%s: unknown variable in files.to (%s)", server.Name, entry.to)
		}
		if !filepath.IsAbs(destText) {
			destText = filepath.Join(destDir, destText)
		}
		if hasGlobChars(entry.from) {
			sourceOK(server.Name, entry.from, true)
			matches, _ := filepath.Glob(filepath.Join(server.Path, entry.from))
			var files []string
			for _, match := range matches {
				if isFile(match) {
					rel, _ := filepath.Rel(server.Path, match)
					if !ignoredFile(rel) {
						files = append(files, match)
					}
				}
			}
			if len(files) == 0 {
				die("%s: no files matched %s", server.Name, entry.from)
			}
			sort.Strings(files)
			for _, file := range files {
				add(file, filepath.Join(destText, filepath.Base(file)))
			}
			continue
		}
		sourceOK(server.Name, entry.from, false)
		src := filepath.Join(server.Path, entry.from)
		if !exists(src) {
			die("%s: missing %s", server.Name, entry.from)
		}
		if isDir(src) {
			for _, file := range filesUnder(server.Name, server.Path, src) {
				rel, _ := filepath.Rel(src, file)
				add(file, filepath.Join(destText, rel))
			}
			continue
		}
		dest := destText
		if strings.HasSuffix(destText, "/") || isDir(destText) {
			dest = filepath.Join(destText, filepath.Base(src))
		}
		add(src, dest)
	}
	return pairs
}

// copyPayload installs a server's files into destDir, removing stale files.
func copyPayload(server *McpServer, destDir string, dryRun bool, verb string) {
	pairs := expandMcpFiles(server, destDir)
	keep := map[string]bool{}
	for _, p := range pairs {
		// p.dest is resolved; destDir must be resolved too or rel is garbage
		// and emptyDirs would treat real payload dirs as stale
		rel, _ := filepath.Rel(resolve(destDir), p.dest)
		keep[filepath.ToSlash(rel)] = true
	}
	if !dryRun {
		for _, stale := range staleFiles(destDir, keep) {
			trashPath(stale)
		}
	}
	for _, p := range pairs {
		fmt.Printf("  %s %s\n", verb, display(p.dest))
		if dryRun {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p.dest), 0o755); err != nil {
			die("cannot create %s: %v", display(filepath.Dir(p.dest)), err)
		}
		copyFile(p.src, p.dest)
	}
	if !dryRun {
		for _, dir := range emptyDirs(destDir, keep) {
			trashPath(dir)
		}
	}
}

func recordMcpInstall(data *stateData, server *McpServer, target Target, config, binary, payloadDir string) {
	dropInstall(data, server.Name, target, "mcp")
	data.Installs = append(data.Installs, installEntry{
		Kind:       "mcp",
		Name:       server.Name,
		Platform:   target.Platform,
		Scope:      target.Scope,
		Project:    target.projectKey(),
		ConfigPath: resolve(config),
		BinaryPath: resolveOrEmpty(binary),
		ServerDir:  payloadDir,
		Source:     server.Source,

		Fingerprint: mcpFingerprint(server),
	})
}

func resolveOrEmpty(path string) string {
	if path == "" {
		return ""
	}
	return resolve(path)
}

func mcpsByName(servers []*McpServer) map[string]*McpServer {
	m := map[string]*McpServer{}
	for _, s := range servers {
		m[s.Name] = s
	}
	return m
}

func platformsForMcp(server *McpServer, filter []string, strict bool) []string {
	if filter == nil {
		return defaultPlatforms(server.Platforms)
	}
	var unsupported []string
	for _, name := range filter {
		if !contains(server.Platforms, name) {
			unsupported = append(unsupported, name)
		}
	}
	if len(unsupported) > 0 && strict {
		die("%s cannot target %s; it supports %s",
			server.Name, strings.Join(unsupported, ", "), strings.Join(server.Platforms, ", "))
	}
	var out []string
	for _, p := range server.Platforms {
		if contains(filter, p) {
			out = append(out, p)
		}
	}
	return out
}

func resolveMcpNames(servers []*McpServer, names []string) {
	known := mcpsByName(servers)
	var missing []string
	for _, name := range names {
		if _, ok := known[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		die("unknown MCP: %s", strings.Join(missing, ", "))
	}
}

func resolveMcpRequested(servers []*McpServer, names []string, data *stateData) {
	known := map[string]bool{}
	for _, s := range servers {
		known[s.Name] = true
	}
	for i := range data.Installs {
		if data.Installs[i].kind() == "mcp" && data.Installs[i].Name != "" {
			known[data.Installs[i].Name] = true
		}
	}
	var missing []string
	for _, name := range names {
		if !known[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		die("unknown MCP: %s", strings.Join(missing, ", "))
	}
}

func printMessage(server *McpServer) {
	if server.Message == "" {
		return
	}
	fmt.Println()
	for _, line := range wrapText(server.Message, 76) {
		fmt.Println(line)
	}
}

// --- commands -----------------------------------------------------------------

func mcpCmdInstall(args *cliArgs, cat *catalog, names []string, data *stateData, allowEmpty bool) {
	scopes := selectedScopes(args, "global")
	platformFilter := selectedPlatforms(args.platforms)
	var project string
	if contains(scopes, "local") {
		project = projectDir(args)
	}
	if args.directory != "" && !contains(scopes, "local") {
		die("--directory is used with --local")
	}
	byName := mcpsByName(cat.mcps)
	raw := args.raw
	type choice struct {
		server    *McpServer
		platforms []string
	}
	var chosen []choice
	if args.all {
		for _, server := range cat.mcps {
			if platforms := platformsForMcp(server, platformFilter, false); len(platforms) > 0 {
				chosen = append(chosen, choice{server, platforms})
			}
		}
		if len(chosen) == 0 {
			if allowEmpty {
				return
			}
			die("no tools match the selected platforms")
		}
	} else {
		resolveMcpNames(cat.mcps, names)
		for _, name := range names {
			server := byName[name]
			chosen = append(chosen, choice{server, platformsForMcp(server, platformFilter, true)})
		}
	}

	type job struct {
		server         *McpServer
		dest           string
		payload        string
		payloadForeign bool
		destinations   []struct {
			target Target
			config string
			old    string // the recorded config
		}
	}
	var jobs []job
	for _, c := range chosen {
		if !prepareBinary(c.server, args, !args.all) {
			continue
		}
		j := job{server: c.server}
		if c.server.Binary != "" {
			j.dest = binaryDest(c.server)
		}
		if len(c.server.Files) > 0 {
			j.payload = serverDir(c.server.Name)
		}
		j.payloadForeign = guardForeignMcpDests(data, c.server.Binary, j.dest, j.payload, args.force)
		for _, scope := range scopes {
			pl := places{"mcp", scope, project}
			for _, platform := range c.platforms {
				target := makeTarget(platform, scope, project, c.server.Name)
				current := findEntry(data.Installs, target.key(c.server.Name), "mcp")
				old, config := "", pl.best(platform, c.platforms)
				if current != nil {
					old = pl.current(data, c.server.Name, platform)
					if pl.settled(platform, old) {
						config = old
					}
					guardJSONComments(old)
				}
				guardJSONComments(config)
				ours := old != "" && samePlace(config, old) || hasPlace(data.cursorCopiesOf("mcp", target.key(c.server.Name)), config)
				if configHasServer(config, c.server.Name) && !ours && !args.force {
					die("%s already exists in %s and was not installed by this tool",
						c.server.Name, display(config))
				}
				j.destinations = append(j.destinations, struct {
					target Target
					config string
					old    string
				}{target, config, old})
			}
		}
		jobs = append(jobs, j)
	}

	if args.dryRun {
		noteDryRun()
	}
	var also spread
	var restart []string
	for _, j := range jobs {
		var reuse map[string]string
		if args.reuseSecrets {
			var configs []string
			for _, e := range projectInstalls(data, project) {
				if e.kind() == "mcp" && e.Name == j.server.Name {
					configs = append(configs, e.ConfigPath)
				}
			}
			reuse = configSecrets(configs, j.server)
		}
		settings := resolveSettings(j.server, j.dest, j.payload, raw, args.dryRun, reuse)
		verb := "installed"
		if args.dryRun {
			verb = "would install"
		}
		if j.dest != "" {
			copyBinary(j.server, j.dest, args.dryRun, verb)
		}
		if j.payload != "" {
			if j.payloadForeign {
				fmt.Printf("  remove %s\n", display(j.payload))
				if !args.dryRun {
					trashPath(j.payload)
				}
			}
			copyPayload(j.server, j.payload, args.dryRun, verb)
		}
		for _, d := range j.destinations {
			fmt.Printf("  %s %s → %s (%s)\n", verb, j.server.Name, d.target.Platform, d.target.Scope)
			action := "edited"
			if args.dryRun {
				action = "would edit"
			}
			fmt.Printf("  %s %s\n", action, display(d.config))
			if !args.dryRun {
				writeServer(d.target.Platform, d.config, j.server.Name, settings)
				recordMcpInstall(data, j.server, d.target, d.config, j.dest, j.payload)
				saveState(data)
			}
			if d.old != "" {
				restart = append(restart, j.server.Name)
			}
		}
		var chosen []string
		for _, d := range j.destinations {
			chosen = append(chosen, d.target.Platform)
		}
		for _, d := range j.destinations {
			pl := places{"mcp", d.target.Scope, project}
			var old []string
			if d.old != "" {
				old = []string{d.old}
			}
			pl.retire(data, j.server.Name, d.target.Platform, old, j.server.Platforms, chosen, args.dryRun)
			also.installed(pl, data, j.server.Name, d.config, chosen)
		}
		printMessage(j.server)
	}
	also.print()
	if !args.dryRun {
		printRestart(restart)
	}
}

// printRestart reminds the user that running agents keep the MCP servers they
// started. aitools leaves those alone: each belongs to an agent session.
func printRestart(servers []string) {
	if servers = uniqueStrings(servers); len(servers) > 0 {
		fmt.Printf("note: agent sessions that are already running keep using the previous version of %s; reconnect %s or restart those sessions\n",
			joinAnd(servers), are(len(servers), "it", "them"))
	}
}

func mcpCmdUninstall(args *cliArgs, cat *catalog, names []string, data *stateData, allowEmpty bool) {
	scopes := selectedScopes(args, "global")
	platformFilter := selectedPlatforms(args.platforms)
	var project string
	if contains(scopes, "local") {
		project = projectDir(args)
	}
	if args.directory != "" && !contains(scopes, "local") {
		die("--directory is used with --local")
	}
	byName := mcpsByName(cat.mcps)
	type selection struct {
		name    string
		target  Target
		config  string
		binary  string
		payload string
	}
	var selected []selection
	if args.all {
		for i := range data.Installs {
			e := &data.Installs[i]
			if e.kind() != "mcp" || !contains(scopes, e.Scope) {
				continue
			}
			if platformFilter != nil && !contains(platformFilter, e.Platform) {
				continue
			}
			if e.Scope == "local" && e.Project != project {
				continue
			}
			p := ""
			if e.Scope == "local" {
				p = project
			}
			target := makeTarget(e.Platform, e.Scope, p, e.Name)
			selected = append(selected, selection{e.Name, target, e.ConfigPath, e.BinaryPath, e.ServerDir})
		}
	} else {
		if !args.force {
			resolveMcpRequested(cat.mcps, names, data)
		}
		for _, name := range names {
			server := byName[name]
			platforms := platformOrder
			if platformFilter != nil {
				platforms = platformFilter
				if server != nil {
					platforms = platformsForMcp(server, platformFilter, true)
				}
			}
			matched, explained := false, false
			for _, scope := range scopes {
				p := ""
				if scope == "local" {
					p = project
				}
				pl := places{"mcp", scope, p}
				for _, platform := range platforms {
					target := makeTarget(platform, scope, project, name)
					config := mcpConfigPath(platform, scope, p)
					entry := findEntry(data.Installs, target.key(name), "mcp")
					if entry != nil {
						selected = append(selected, selection{name, target, entry.ConfigPath, entry.BinaryPath, entry.ServerDir})
						matched = true
					} else if args.force && configHasServer(config, name) {
						// foreign entry: only the config key is known, so only
						// that is removed — any binary or payload is left alone.
						selected = append(selected, selection{name, target, config, "", ""})
						matched = true
					} else if platformFilter != nil && pl.explainAbsent(data, name, platform) {
						explained = true
					}
				}
			}
			if !matched && !explained {
				fmt.Printf("%s is not installed\n", name)
			}
		}
	}

	if args.all && len(selected) == 0 {
		if !allowEmpty {
			fmt.Println("nothing installed for the selected scope")
		}
		return
	}

	skipKeys := map[entryKey]bool{}
	for _, s := range selected {
		skipKeys[s.target.key(s.name)] = true
		guardJSONComments(s.config)
	}
	var tools []leavingTool
	for _, s := range selected {
		var supported []string
		if server := byName[s.name]; server != nil {
			supported = server.Platforms
		}
		tools = addLeaving(tools, data, places{"mcp", s.target.Scope, s.target.Project}, s.name, s.target.Platform, s.config, platformFilter, supported)
	}
	removals := planRemovals(data, tools)
	for _, r := range removals {
		for _, place := range r.gone {
			guardJSONComments(place)
		}
	}
	confirmLosses(removals, args)
	if args.dryRun {
		noteDryRun()
	}
	for _, r := range removals {
		r.keep(data, args.dryRun)
	}
	for _, s := range selected {
		verb := "uninstalled"
		if args.dryRun {
			verb = "would uninstall"
		}
		fmt.Printf("%s %s → %s (%s)\n", verb, s.name, s.target.Platform, s.target.Scope)
		fmt.Printf("  remove %s %s\n", display(s.config), s.name)
		if !args.dryRun {
			removeServer(s.config, s.name)
		}
		// Only files this tool installed are removed: the recorded binary must
		// live inside ~/bin or ~/.local/bin, and the recorded payload inside the
		// managed MCP directory. Foreign entries only lose the config key.
		if s.binary != "" && !copiedToHomeBin(s.binary) {
			fmt.Printf("  keep %s (outside %s — not ours)\n", display(s.binary), display(setupDirs()[0]))
		} else if s.binary != "" {
			if binaryStillNeeded(data, s.binary, skipKeys) {
				fmt.Printf("  keep %s (still used by another install)\n", display(s.binary))
			} else if present(s.binary) {
				fmt.Printf("  remove %s\n", display(s.binary))
				if !args.dryRun {
					trashPath(s.binary)
					dropStash(s.name)
				}
			}
		}
		if s.payload != "" {
			managed := filepath.Join(dataRoot(), "aitools", "mcp")
			switch {
			case !isInside(resolve(s.payload), resolve(managed)) || resolve(s.payload) == resolve(managed):
				fmt.Printf("  keep %s (outside the managed MCP directory — not ours)\n", display(s.payload))
			case isSymlink(s.payload):
				die("%s is a symlink; refusing to remove it. Remove the link manually.", displayLink(s.payload))
			case serverDirStillNeeded(data, s.payload, skipKeys):
				fmt.Printf("  keep %s (still used by another install)\n", display(s.payload))
			case present(s.payload):
				fmt.Printf("  remove %s\n", display(s.payload))
				if !args.dryRun {
					trashPath(s.payload)
				}
			}
		}
		dropInstall(data, s.name, s.target, "mcp")
		if !args.dryRun {
			saveState(data)
		}
	}
	finishRemovals(data, removals, args.dryRun)
	if contains(scopes, "local") && !args.dryRun {
		var gone []string
		for _, s := range selected {
			gone = append(gone, s.name)
		}
		unlockTools(project, "mcp", append(gone, names...), platformFilter, data)
	}
}

// mcpIsNewer reports whether the repository's server should replace the
// install. Without a fingerprint (see skillIsNewer), file times decide.
func mcpIsNewer(server *McpServer, dest, payload, config string, entry *installEntry) bool {
	if !configHasServer(config, server.Name) {
		return false
	}
	// a server whose binary is not settled cannot be compared
	known := entry != nil && entry.Fingerprint != "" && (server.Binary != "" || !server.NeedsBinary)
	if known && entry.Fingerprint != mcpFingerprint(server) {
		return true
	}
	if server.Binary != "" && !known {
		if destSt, err := os.Stat(dest); err == nil {
			if srcSt, err := os.Stat(server.Binary); err == nil && srcSt.ModTime().After(destSt.ModTime()) {
				return true
			}
		}
	}
	if len(server.Files) > 0 {
		for _, p := range expandMcpFiles(server, payload) {
			st, err := os.Stat(p.dest)
			srcSt, srcErr := os.Stat(p.src)
			if err != nil || (!known && srcErr == nil && srcSt.ModTime().After(st.ModTime())) {
				return true
			}
		}
	}
	command := configCommand(config, server.Name)
	if command != "" && dest != "" {
		if resolve(expandHome(command)) != resolve(dest) {
			return true
		}
	}
	if entry != nil && entry.BinaryPath != "" && dest != "" {
		if resolve(expandHome(entry.BinaryPath)) != resolve(dest) {
			return true
		}
	}
	return false
}

// installedServer is the server that an install of server's name came from:
// that of its own repository when this has one, or else server.
func installedServer(server *McpServer, entry *installEntry) *McpServer {
	if entry == nil || entry.Source == "" || entry.Source == server.Source {
		return server
	}
	var found *McpServer
	attempt(func() {
		if cat := catalogs[entry.Source]; cat != nil {
			found, _ = findMcp(cat, server.Name)
		}
	})
	if found == nil {
		return server
	}
	return found
}

// configSecrets collects the values that configs give the placeholders of a
// server's settings, in env, headers, or anywhere else.
func configSecrets(configs []string, server *McpServer) map[string]string {
	found := map[string]string{}
	template := canonicalSettings(server.Settings)
	for _, config := range configs {
		if config == "" || !exists(config) {
			continue
		}
		if entry := readServerSettings(config, server.Name); entry != nil {
			extractValues(template, canonicalSettings(entry), found)
		}
	}
	return found
}

func mcpCmdUpdate(args *cliArgs, cat *catalog, names []string, data *stateData, allowEmpty bool) bool {
	scopes := selectedScopes(args, "global")
	platformFilter := selectedPlatforms(args.platforms)
	var project string
	if contains(scopes, "local") {
		project = projectDir(args)
	}
	if args.directory != "" && !contains(scopes, "local") {
		die("--directory is used with --local")
	}
	byName := mcpsByName(cat.mcps)
	var chosen []*McpServer
	if len(names) > 0 {
		resolveMcpNames(cat.mcps, names)
		for _, name := range names {
			chosen = append(chosen, byName[name])
		}
	} else {
		chosen = cat.mcps
	}
	raw := args.raw

	type outdatedJob struct {
		server   *McpServer
		target   Target
		config   string
		dest     string
		payload  string
		keysOnly bool
		to       string // the config to write, when it is another one
	}
	type prepared struct {
		dest, payload       string
		hasSecrets, settled bool
	}
	preparedServers := map[*McpServer]*prepared{}
	// prepare settles a server's binary once, and returns where its files go
	prepare := func(server *McpServer) (dest, payload string, hasSecrets, ok bool) {
		p := preparedServers[server]
		if p == nil {
			p = &prepared{settled: prepareBinary(server, args, len(names) > 0)}
			if server.Binary != "" {
				p.dest = binaryDest(server)
			}
			if len(server.Files) > 0 {
				p.payload = serverDir(server.Name)
			}
			for _, ph := range collectPlaceholders(server.Settings) {
				if ph != "BINARY" && ph != "SERVER_DIR" && ph != "SERVER_DATA" {
					p.hasSecrets = true
				}
			}
			preparedServers[server] = p
		}
		return p.dest, p.payload, p.hasSecrets, p.settled
	}
	var outdated []outdatedJob
	var current []struct {
		server *McpServer
		target Target
	}
	installedNames := map[string]bool{}
	for _, server := range chosen {
		platforms := platformsForMcp(server, platformFilter, len(names) > 0)
		if len(platforms) == 0 {
			continue
		}
		tracked := false
		for _, scope := range scopes {
			for _, platform := range platforms {
				key := makeTarget(platform, scope, project, server.Name).key(server.Name)
				if findEntry(data.Installs, key, "mcp") != nil || configHasServer(mcpConfigPath(platform, scope, project), server.Name) {
					tracked = true
				}
			}
		}
		if !tracked {
			continue
		}
		if _, _, _, ok := prepare(server); !ok {
			installedNames[server.Name] = true
			continue
		}
		for _, scope := range scopes {
			pl := places{"mcp", scope, project}
			for _, platform := range platforms {
				server := server
				target := makeTarget(platform, scope, project, server.Name)
				// an install is updated from the repository it came from,
				// which may have another server of this name
				if other := installedServer(server, findEntry(data.Installs, target.key(server.Name), "mcp")); other != server {
					if !contains(other.Platforms, platform) {
						continue
					}
					server = other
				}
				dest, payload, hasSecrets, ok := prepare(server)
				if !ok {
					installedNames[server.Name] = true
					continue
				}
				config := pl.current(data, server.Name, platform)
				to := config
				if !pl.settled(platform, config) {
					// stay where it is if another server has its name there
					better := pl.best(platform, platforms)
					if args.force || !configHasServer(better, server.Name) || hasPlace(data.cursorCopiesOf("mcp", target.key(server.Name)), better) {
						to = better
					}
				}
				entry := findEntry(data.Installs, target.key(server.Name), "mcp")
				// A recorded install whose config entry was deleted outside
				// aitools is restored.
				missing := !configHasServer(config, server.Name)
				if missing && entry == nil {
					continue
				}
				installedNames[server.Name] = true
				moving := !samePlace(to, config) || len(data.cursorCopiesOf("mcp", target.key(server.Name))) > 0
				if missing || moving || args.chooseBinary || mcpIsNewer(server, dest, payload, config, entry) {
					// update never deletes foreign files either: config entries
					// may be adopted, but an unrecorded binary/payload path aborts
					guardForeignMcpDests(data, server.Binary, dest, payload, false)
					outdated = append(outdated, outdatedJob{server, target, config, dest, payload, false, to})
				} else if args.keys && hasSecrets {
					// --keys: rewrite the config entry to re-resolve secrets
					// even though nothing else about the install is outdated.
					outdated = append(outdated, outdatedJob{server, target, config, dest, payload, true, config})
				} else if len(names) > 0 {
					current = append(current, struct {
						server *McpServer
						target Target
					}{server, target})
				}
			}
		}
	}

	if len(names) > 0 {
		for _, name := range names {
			if !installedNames[name] {
				fmt.Printf("%s is not installed\n", name)
			}
		}
		for _, c := range current {
			fmt.Printf("%s is up to date for %s (%s)\n", c.server.Name, c.target.Platform, c.target.Scope)
		}
	}
	if len(outdated) == 0 {
		if len(names) == 0 && !allowEmpty {
			fmt.Println("nothing to update")
		}
		return false
	}

	for _, j := range outdated {
		guardJSONComments(j.config)
		guardJSONComments(j.to)
	}
	if args.dryRun {
		noteDryRun()
	}
	settingsByName := map[*McpServer]map[string]any{}
	for _, j := range outdated {
		if settingsByName[j.server] != nil {
			continue
		}
		// Keep secrets already in this server's configs, the ones being
		// rewritten and the other recorded ones, so an update (or a restore
		// of a deleted entry) does not clobber them with placeholders.
		var configs []string
		for _, other := range outdated {
			if other.server.Name == j.server.Name {
				configs = append(configs, other.config)
			}
		}
		for _, e := range data.Installs {
			if e.kind() == "mcp" && e.Name == j.server.Name && e.ConfigPath != "" {
				configs = append(configs, e.ConfigPath)
			}
		}
		reuse := configSecrets(configs, j.server)
		settingsByName[j.server] = resolveSettings(j.server, j.dest, j.payload, raw, args.dryRun, reuse)
	}
	copied := map[string]bool{}
	messaged := map[string]bool{}
	var restart []string
	for _, j := range outdated {
		verb := "updated"
		if args.dryRun {
			verb = "would update"
		}
		if j.keysOnly {
			verb = "refreshed keys"
			if args.dryRun {
				verb = "would refresh keys"
			}
		}
		fmt.Printf("  %s %s → %s (%s)\n", verb, j.server.Name, j.target.Platform, j.target.Scope)
		if j.keysOnly {
			// Binary, payload, and the install record stay untouched; only the
			// config entry is rewritten with freshly resolved secrets.
			if !args.dryRun {
				writeServer(j.target.Platform, j.config, j.server.Name, settingsByName[j.server])
			}
			restart = append(restart, j.server.Name)
			continue
		}
		restart = append(restart, j.server.Name)
		if samePlace(j.to, j.config) {
			fmt.Printf("    rewrite %s in %s\n", j.server.Name, display(j.config))
		} else {
			fmt.Printf("    move %s from %s to %s\n", j.server.Name, display(j.config), display(j.to))
		}
		if !copied[j.server.Name] {
			if j.dest != "" {
				copyBinary(j.server, j.dest, args.dryRun, verb)
			}
			if j.payload != "" {
				copyPayload(j.server, j.payload, args.dryRun, verb)
			}
			copied[j.server.Name] = true
		}
		if !args.dryRun {
			writeServer(j.target.Platform, j.to, j.server.Name, settingsByName[j.server])
			recordMcpInstall(data, j.server, j.target, j.to, j.dest, j.payload)
			saveState(data)
		}
		pl := places{"mcp", j.target.Scope, project}
		pl.retire(data, j.server.Name, j.target.Platform, []string{j.config}, j.server.Platforms, []string{j.target.Platform}, args.dryRun)
		if !messaged[j.server.Name] {
			printMessage(j.server)
			messaged[j.server.Name] = true
		}
	}
	if !args.dryRun {
		printRestart(restart)
	}
	return true
}

func mcpInstallStatus(server *McpServer, data *stateData) [][3]string {
	project := resolve(cwd())
	dest := ""
	if server.Binary != "" {
		dest = binaryDest(server)
	}
	payload := ""
	if len(server.Files) > 0 {
		payload = serverDir(server.Name)
	}
	var found [][3]string
	for _, scope := range []string{"global", "local"} {
		for _, platform := range server.Platforms {
			p := ""
			if scope == "local" {
				p = project
			}
			config := places{"mcp", scope, p}.current(data, server.Name, platform)
			if !configHasServer(config, server.Name) {
				continue
			}
			target := makeTarget(platform, scope, p, server.Name)
			entry := findEntry(data.Installs, target.key(server.Name), "mcp")
			mark := "◎"
			if entry != nil {
				mark = "◉"
				if mcpIsNewer(server, dest, payload, config, entry) {
					mark = "▲"
				}
			}
			found = append(found, [3]string{scope, platform, mark})
		}
	}
	return found
}

func mcpRepoMtime(server *McpServer) time.Time {
	var latest time.Time
	consider := func(path string) {
		if st, err := os.Stat(path); err == nil && st.ModTime().After(latest) {
			latest = st.ModTime()
		}
	}
	if server.Binary != "" {
		consider(server.Binary)
	}
	for _, p := range expandMcpFiles(server, serverDir(server.Name)) {
		consider(p.src)
	}
	if latest.IsZero() {
		consider(server.ManifestFile)
	}
	return latest
}

func mcpCmdAbout(args *cliArgs, cat *catalog, name string, data *stateData) {
	server := mcpsByName(cat.mcps)[name]
	fields := [][2]string{
		{"version", formatVersion(mcpRepoMtime(server))},
		{"platforms", strings.Join(server.Platforms, ", ")},
		{"path", relIn(server.Root, server.Path)},
	}
	if server.Format != "" {
		fields = append(fields, [2]string{"described in", relIn(server.Root, server.ManifestFile)})
	}
	if url, _ := canonicalSettings(server.Settings)["url"].(string); url != "" && server.Settings["command"] == nil {
		fields = append(fields, [2]string{"remote", url})
	}
	if server.Binary != "" {
		fields = append(fields, [2]string{"binary", relIn(server.Root, server.Binary)})
	} else if server.NeedsBinary {
		problem := server.BinaryProblem
		if problem == "" {
			problem = "none identified for " + currentSystem()
		}
		fields = append(fields, [2]string{"binary", problem})
	}
	if len(server.Binaries) > 0 {
		fields = append(fields, [2]string{"systems", strings.Join(sortedKeys(server.Binaries), ", ")})
	}
	printAbout(server.Name, "MCP server", fields, mcpInstallStatus(server, data), server.Message)
}

func collectInstalledMcps(args *cliArgs, cat *catalog, names []string, data *stateData, scopes []string, project string) []installedGroup {
	nameFilter := map[string]bool{}
	for _, n := range names {
		nameFilter[n] = true
	}
	byName := mcpsByName(cat.mcps)
	platforms := selectedPlatforms(args.platforms)
	if platforms == nil {
		platforms = platformOrder
	}
	var groups []installedGroup
	for _, scope := range scopes {
		for _, platform := range platforms {
			scopeProject := ""
			if scope == "local" {
				scopeProject = project
			}
			config := mcpConfigPath(platform, scope, scopeProject)
			group := installedGroup{Scope: scope, Platform: platform, Location: config}
			groups = append(groups, group)
			pl := places{"mcp", scope, scopeProject}
			onDisk := serverNames(config)
			var recorded []installEntry
			for i := range data.Installs {
				e := &data.Installs[i]
				if e.kind() != "mcp" || e.Platform != platform || e.Scope != scope {
					continue
				}
				if scope == "local" && e.Project != project {
					continue
				}
				recorded = append(recorded, *e)
			}
			nameSet := map[string]bool{}
			for _, n := range onDisk {
				nameSet[n] = true
			}
			for _, e := range recorded {
				nameSet[e.Name] = true
				if !samePlace(e.ConfigPath, config) && pl.holds(e.ConfigPath, e.Name) {
					onDisk = append(onDisk, e.Name)
				}
			}
			var all []string
			for n := range nameSet {
				all = append(all, n)
			}
			sort.Strings(all)
			if len(nameFilter) > 0 {
				var filtered []string
				for _, n := range all {
					if nameFilter[n] {
						filtered = append(filtered, n)
					}
				}
				all = filtered
			}
			groups[len(groups)-1].Rows = pl.elsewhere(platform, config, all, nameFilter)
			if len(all) == 0 {
				continue
			}
			recordedByName := map[string]installEntry{}
			for _, e := range recorded {
				recordedByName[e.Name] = e
			}
			onDiskSet := map[string]bool{}
			for _, n := range onDisk {
				onDiskSet[n] = true
			}
			for _, name := range all {
				entry, hasEntry := recordedByName[name]
				repo, inRepo := byName[name]
				if inRepo && hasEntry {
					repo = installedServer(repo, &entry)
				}
				dest := ""
				payload := ""
				if inRepo {
					if repo.Binary != "" {
						dest = binaryDest(repo)
					}
					if len(repo.Files) > 0 {
						payload = serverDir(repo.Name)
					}
				}
				newer := false
				var entryPtr *installEntry
				if hasEntry {
					e := entry
					entryPtr = &e
				}
				if inRepo && hasEntry {
					newer = mcpIsNewer(repo, dest, payload, pl.current(data, name, platform), entryPtr)
				}
				var notes []string
				if hasEntry && !samePlace(entry.ConfigPath, config) {
					notes = append(notes, "in "+display(pl.named(platform, entry.ConfigPath)))
				}
				if hasEntry && !onDiskSet[name] {
					notes = append(notes, "missing from config; update restores it")
				}
				mark := "◎"
				if hasEntry {
					mark = "◉"
					if newer {
						mark = "▲"
					}
				}
				version := ""
				if args.showVersion {
					var binary string
					if hasEntry && entry.BinaryPath != "" && isFile(entry.BinaryPath) {
						binary = entry.BinaryPath
					} else if dest != "" && isFile(dest) {
						binary = dest
					}
					if binary != "" {
						if mtime, ok := fileMtime(binary); ok {
							version = " - " + formatVersion(mtime)
						}
					}
					if newer && inRepo {
						repoVersion := formatVersion(mcpRepoMtime(repo))
						if version != "" {
							version = laterVersion(version, repoVersion)
						} else {
							version = " - " + repoVersion
						}
					}
				}
				suffix := ""
				if len(notes) > 0 {
					suffix = "  (" + strings.Join(notes, ", ") + ")"
				}
				group.Rows = append(group.Rows, fmt.Sprintf("%s %s%s%s", mark, name, version, suffix))
			}
			group.Rows = append(group.Rows, groups[len(groups)-1].Rows...)
			groups[len(groups)-1] = group
		}
	}
	return groups
}
