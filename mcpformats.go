package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// MCP servers described in formats other than aitools.json: the mcp.json of
// Agent Plugins, the .mcp.json and mcpServers of Claude Code plugins and
// marketplaces, and the server.json of the MCP registry. Repositories are not
// written for aitools, so these files never stop discovery: what cannot be
// used is skipped with a warning.

// standardDef is one server definition found in a standard format.
type standardDef struct {
	name     string
	settings map[string]any
	defaults map[string]string // placeholder → value when unset
	files    bool              // uses the plugin's own files
	dir      string            // plugin directory
	file     string            // the file that defines it
	pkg      string            // server.json: the package it runs
}

// pluginBase is a directory whose MCP files are read.
type pluginBase struct {
	dir    string
	claude bool  // a Claude Code plugin, whose .mcp.json is read
	inline []any // mcpServers values of its marketplace entry
}

// standardMcps finds the servers of a repository described in standard
// formats. Names in taken (from aitools.json) are left alone.
func standardMcps(root, search, srcURL string, taken map[string]bool) []*McpServer {
	var chosen []*standardDef
	byName := map[string]*standardDef{}
	add := func(def *standardDef) {
		if taken[def.name] {
			return
		}
		if prev := byName[def.name]; prev != nil {
			if sameServer(prev.settings, def.settings) {
				mergeMissing(prev, def)
			}
			return // the first definition wins
		}
		byName[def.name] = def
		chosen = append(chosen, def)
	}
	for _, base := range pluginBases(search) {
		var found []*standardDef
		read := func(rel string) {
			file := filepath.Join(base.dir, rel)
			if data := readInside(base.dir, rel); data != nil {
				found = append(found, serverObjects(data, base.dir, file, root)...)
			} else if isFile(file) {
				warn("%s: not valid JSON; its MCP servers are skipped", relIn(root, file))
			}
		}
		read("mcp.json")
		if base.claude {
			read(".mcp.json")
			if plugin := readInside(base.dir, ".claude-plugin/plugin.json"); plugin != nil {
				found = append(found, pluginServers(plugin["mcpServers"], base.dir, filepath.Join(base.dir, ".claude-plugin", "plugin.json"), root)...)
			}
			for _, v := range base.inline {
				found = append(found, pluginServers(v, base.dir, filepath.Join(search, ".claude-plugin", "marketplace.json"), root)...)
			}
		}
		for _, def := range found {
			add(def)
		}
		if data := readInside(base.dir, "server.json"); data != nil {
			if reg := registryServer(data, base.dir, filepath.Join(base.dir, "server.json"), root); reg != nil {
				// it describes a server already found, or a server of its own
				used := false
				for _, def := range chosen {
					if runsPackage(def.settings, reg) {
						mergeMissing(def, reg)
						used = true
					}
				}
				if !used {
					add(reg)
				}
			}
		}
	}

	var out []*McpServer
	for _, def := range chosen {
		server := &McpServer{
			Name:         def.name,
			Path:         def.dir,
			Platforms:    transportPlatforms(def.settings, platformOrder),
			Settings:     def.settings,
			Defaults:     def.defaults,
			ManifestFile: def.file,
			Root:         root,
			Source:       srcURL,
			Format:       filepath.Base(def.file),
		}
		if def.files {
			server.Files = pluginFiles(def.dir)
		}
		out = append(out, server)
	}
	return out
}

// pluginBases lists the directories to read, the search directory first and
// then the plugins in it, closest first.
func pluginBases(search string) []*pluginBase {
	bases := []*pluginBase{{dir: search, claude: isFile(filepath.Join(search, ".claude-plugin", "plugin.json"))}}
	at := map[string]*pluginBase{search: bases[0]}
	add := func(dir string, claude bool) *pluginBase {
		if b := at[dir]; b != nil {
			b.claude = b.claude || claude
			return b
		}
		b := &pluginBase{dir: dir, claude: claude}
		at[dir] = b
		bases = append(bases, b)
		return b
	}
	for _, p := range marketplacePlugins(search) {
		b := add(p.base, true)
		if v, ok := p.entry["mcpServers"]; ok {
			b.inline = append(b.inline, v)
		}
	}
	const maxDepth = 3
	filepath.WalkDir(search, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == search {
			return nil
		}
		if skipWalkDir(d.Name()) || strings.Count(relIn(search, p), "/") >= maxDepth {
			return filepath.SkipDir
		}
		claude := isFile(filepath.Join(p, ".claude-plugin", "plugin.json"))
		if claude || isFile(filepath.Join(p, "plugin.json")) {
			add(p, claude)
		}
		return nil
	})
	sort.SliceStable(bases[1:], func(i, j int) bool {
		a, b := relIn(search, bases[1+i].dir), relIn(search, bases[1+j].dir)
		if da, db := strings.Count(a, "/"), strings.Count(b, "/"); da != db {
			return da < db
		}
		return a < b
	})
	return bases
}

type marketPlugin struct {
	base  string
	entry map[string]any
}

// marketplacePlugins lists the local plugins of a Claude Code marketplace.
func marketplacePlugins(search string) []marketPlugin {
	market := readInside(search, ".claude-plugin/marketplace.json")
	if market == nil {
		return nil
	}
	// local returns a path that is absent, or a string starting with ./
	local := func(v any, has bool) (string, bool) {
		s, _ := v.(string)
		return s, !has || strings.HasPrefix(s, "./")
	}
	meta, _ := market["metadata"].(map[string]any)
	v, has := meta["pluginRoot"]
	pluginRoot, ok := local(v, has)
	if !ok {
		return nil
	}
	var out []marketPlugin
	plugins, _ := market["plugins"].([]any)
	for _, item := range plugins {
		plugin, _ := item.(map[string]any)
		v, has := plugin["source"]
		source, isLocal := local(v, has)
		base := filepath.Clean(filepath.Join(search, filepath.FromSlash(pluginRoot), filepath.FromSlash(source)))
		if plugin != nil && isLocal && isInside(base, search) {
			out = append(out, marketPlugin{base, plugin})
		}
	}
	return out
}

// pluginServers reads the mcpServers of a Claude Code plugin: an object of
// servers, the path of a file that has them, or a list of either.
func pluginServers(v any, dir, file, root string) []*standardDef {
	switch value := v.(type) {
	case nil:
		return nil
	case []any:
		var out []*standardDef
		for _, item := range value {
			out = append(out, pluginServers(item, dir, file, root)...)
		}
		return out
	case string:
		rel := strings.TrimPrefix(value, "./")
		target := filepath.Join(dir, filepath.FromSlash(rel))
		data := readInside(dir, rel)
		if data == nil {
			warn("%s: cannot read %s; its MCP servers are skipped", relIn(root, file), value)
			return nil
		}
		return serverObjects(data, dir, target, root)
	case map[string]any:
		return serverObjects(map[string]any{"mcpServers": value}, dir, file, root)
	}
	warn("%s: mcpServers must be an object, a path, or a list; skipped", relIn(root, file))
	return nil
}

// serverObjects reads {"mcpServers": {...}}, or the servers object itself.
func serverObjects(data map[string]any, dir, file, root string) []*standardDef {
	servers, ok := data["mcpServers"].(map[string]any)
	if !ok {
		servers = map[string]any{}
		for name, v := range data {
			if entry, isObj := v.(map[string]any); isObj && (entry["command"] != nil || entry["url"] != nil) {
				servers[name] = entry
			}
		}
	}
	var out []*standardDef
	for _, name := range sortedKeys(servers) {
		entry, _ := servers[name].(map[string]any)
		where := relIn(root, file) + " " + name
		if entry == nil {
			warn("%s: not an object; skipped", where)
			continue
		}
		def, problem := standardEntry(entry)
		if problem != "" {
			warn("%s: %s; skipped", where, problem)
			continue
		}
		def.name, def.dir, def.file = mcpName(name), dir, file
		if def.name == "" {
			warn("%s: no usable name; skipped", where)
			continue
		}
		out = append(out, def)
	}
	return out
}

// standardEntry converts a server entry of mcp.json or .mcp.json.
func standardEntry(entry map[string]any) (*standardDef, string) {
	def := &standardDef{defaults: map[string]string{}}
	conv := func(s string) string {
		out, files := convertVars(s, def.defaults)
		def.files = def.files || files
		return out
	}
	kind, _ := entry["type"].(string)
	command, _ := entry["command"].(string)
	url, _ := entry["url"].(string)
	settings := map[string]any{}
	switch {
	case command != "" && (kind == "" || kind == "stdio"):
		if strings.HasPrefix(command, "./") {
			command = "${PLUGIN_ROOT}/" + strings.TrimPrefix(command, "./")
		}
		settings["command"] = conv(command)
		if args, ok := entry["args"].([]any); ok {
			var out []any
			for _, a := range args {
				s, isStr := a.(string)
				if !isStr {
					return nil, "args must be strings"
				}
				out = append(out, conv(s))
			}
			settings["args"] = out
		}
		if env := stringMap(entry["env"], conv); env != nil {
			settings["env"] = env
		}
		if cwd, _ := entry["cwd"].(string); cwd != "" {
			if strings.HasPrefix(cwd, "./") || cwd == "." {
				cwd = "${PLUGIN_ROOT}/" + strings.TrimPrefix(strings.TrimPrefix(cwd, "."), "/")
			}
			settings["cwd"] = strings.TrimSuffix(conv(cwd), "/")
		}
	case url != "" && (kind == "" || kind == "http" || kind == "streamable-http" || kind == "sse"):
		settings["type"] = "http"
		if kind == "sse" {
			settings["type"] = "sse"
		}
		settings["url"] = conv(url)
		if headers := stringMap(entry["headers"], conv); headers != nil {
			settings["headers"] = headers
		}
	case kind != "" && kind != "stdio" && kind != "http" && kind != "streamable-http" && kind != "sse":
		return nil, "transport " + kind + " is not supported"
	default:
		return nil, "needs a command or a url"
	}
	def.settings = settings
	return def, ""
}

func stringMap(v any, conv func(string) string) map[string]any {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := map[string]any{}
	for k, item := range m {
		if s, isStr := item.(string); isStr {
			out[k] = conv(s)
		}
	}
	return out
}

var (
	braceVarRe = regexp.MustCompile(`\$\{([^}]+)\}`)
	envNameRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// convertVars turns the variables of the standard formats into aitools
// placeholders, and reports whether s uses the plugin's own files.
func convertVars(s string, defaults map[string]string) (string, bool) {
	files := false
	out := braceVarRe.ReplaceAllStringFunc(s, func(match string) string {
		inner := match[2 : len(match)-1]
		switch inner {
		case "PLUGIN_ROOT", "CLAUDE_PLUGIN_ROOT":
			files = true
			return "$SERVER_DIR"
		case "PLUGIN_DATA", "CLAUDE_PLUGIN_DATA":
			return "$SERVER_DATA"
		}
		inner = strings.TrimPrefix(strings.TrimPrefix(inner, "env:"), "user_config.")
		name, def, hasDefault := strings.Cut(inner, ":-")
		if !envNameRe.MatchString(name) {
			return match
		}
		if hasDefault {
			if _, seen := defaults[name]; !seen {
				defaults[name] = def
			}
		}
		return "$" + name
	})
	return out, files
}

// mcpName is a definition's name as an aitools MCP name.
func mcpName(name string) string {
	slug := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(name), "-"), "-")
	if !mcpNameRe.MatchString(slug) {
		return ""
	}
	return slug
}

// pluginFiles ships a plugin's whole directory as the server's payload.
func pluginFiles(dir string) []manifestEntry {
	entries, _ := os.ReadDir(dir)
	var out []manifestEntry
	for _, e := range entries {
		if !skipWalkDir(e.Name()) && e.Name() != manifestName {
			out = append(out, manifestEntry{from: e.Name()})
		}
	}
	return out
}

// sameServer reports whether two definitions run the same thing, so that
// their environments or headers can be combined.
func sameServer(a, b map[string]any) bool {
	key := func(s map[string]any) string {
		raw, _ := json.Marshal([]any{s["command"], s["args"], s["url"], s["cwd"]})
		return string(raw)
	}
	return key(a) == key(b)
}

// mergeMissing adds the variables and headers that def lacks and from has.
func mergeMissing(def, from *standardDef) {
	for _, key := range []string{"env", "headers"} {
		add, _ := from.settings[key].(map[string]any)
		if len(add) == 0 || (key == "env") != (def.settings["command"] != nil) {
			continue
		}
		have, _ := def.settings[key].(map[string]any)
		if have == nil {
			have = map[string]any{}
			def.settings[key] = have
		}
		for k, v := range add {
			if _, ok := have[k]; !ok {
				have[k] = v
			}
		}
	}
	for k, v := range from.defaults {
		if _, ok := def.defaults[k]; !ok {
			def.defaults[k] = v
		}
	}
}

// runsPackage reports whether a stdio definition runs the package of a
// server.json, by any version.
func runsPackage(settings map[string]any, reg *standardDef) bool {
	if reg.pkg == "" || settings["command"] == nil {
		return false
	}
	args, _ := settings["args"].([]any)
	for _, a := range append([]any{settings["command"]}, args...) {
		s, _ := a.(string)
		if s == reg.pkg || strings.HasPrefix(s, reg.pkg+"@") || strings.HasPrefix(s, reg.pkg+"==") || strings.HasPrefix(s, reg.pkg+":") {
			return true
		}
	}
	return false
}

// transportPlatforms limits a server to the platforms that support its
// transport: the deprecated HTTP+SSE only works with Claude Code and Grok
// Build.
func transportPlatforms(settings map[string]any, platforms []string) []string {
	if t, _ := settings["type"].(string); t != "sse" {
		return platforms
	}
	out := []string{}
	for _, p := range platforms {
		if p == "claude-code" || p == "grok" {
			out = append(out, p)
		}
	}
	return out
}

// --- server.json ---------------------------------------------------------------

type registryInput struct {
	Name        string                   `json:"name"`
	Type        string                   `json:"type"` // positional or named
	Value       string                   `json:"value"`
	ValueHint   string                   `json:"valueHint"`
	Default     string                   `json:"default"`
	IsRequired  bool                     `json:"isRequired"`
	IsSecret    bool                     `json:"isSecret"`
	Variables   map[string]registryInput `json:"variables"`
	Description string                   `json:"description"`
}

type registryDoc struct {
	Name     string `json:"name"`
	Packages []struct {
		RegistryType string `json:"registryType"`
		Identifier   string `json:"identifier"`
		Version      string `json:"version"`
		RuntimeHint  string `json:"runtimeHint"`
		Transport    struct {
			Type string `json:"type"`
		} `json:"transport"`
		RuntimeArguments     []registryInput `json:"runtimeArguments"`
		PackageArguments     []registryInput `json:"packageArguments"`
		EnvironmentVariables []registryInput `json:"environmentVariables"`
	} `json:"packages"`
	Remotes []struct {
		Type      string                   `json:"type"`
		URL       string                   `json:"url"`
		Headers   []registryInput          `json:"headers"`
		Variables map[string]registryInput `json:"variables"`
	} `json:"remotes"`
}

var registryVarRe = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_.-]*)\}`)

// placeholderName turns a registry input name into a placeholder name.
func placeholderName(name string) string {
	name = strings.TrimLeft(name, "-")
	return strings.ToUpper(regexp.MustCompile(`[^A-Za-z0-9_]+`).ReplaceAllString(name, "_"))
}

// registryValue is the value of an input: its value with {variables} as
// placeholders, or a placeholder when it is required and has none. ok is false
// for an optional input without a value, which is left out.
func registryValue(in registryInput, defaults map[string]string, placeholder string) (string, bool) {
	if in.Value != "" {
		ok := true
		value := registryVarRe.ReplaceAllStringFunc(in.Value, func(match string) string {
			v := match[1 : len(match)-1]
			name := placeholderName(v)
			variable, declared := in.Variables[v]
			if variable.Default != "" {
				defaults[name] = variable.Default
			} else if declared && !variable.IsRequired && !in.IsRequired {
				ok = false // an optional value that nobody gave
			}
			return "$" + name
		})
		return value, ok
	}
	if !in.IsRequired && !in.IsSecret {
		return "", false
	}
	if in.Default != "" {
		defaults[placeholder] = in.Default
	}
	return "$" + placeholder, true
}

func registryArgs(inputs []registryInput, defaults map[string]string) []any {
	var out []any
	for _, in := range inputs {
		hint := in.ValueHint
		if hint == "" {
			hint = in.Name
		}
		value, ok := registryValue(in, defaults, placeholderName(hint))
		if !ok {
			continue
		}
		if in.Type == "named" {
			out = append(out, in.Name)
		}
		out = append(out, value)
	}
	return out
}

// registryServer converts a server.json: its first package that runs over
// stdio from a registry aitools knows, or else its first remote.
func registryServer(data map[string]any, dir, file, root string) *standardDef {
	raw, _ := json.Marshal(data)
	var doc registryDoc
	if json.Unmarshal(raw, &doc) != nil {
		warn("%s: not a valid server.json; skipped", relIn(root, file))
		return nil
	}
	name := registryName(doc.Name)
	if name == "" {
		warn("%s: no usable name; skipped", relIn(root, file))
		return nil
	}
	def := &standardDef{name: name, dir: dir, file: file, defaults: map[string]string{}}
	for _, p := range doc.Packages {
		if p.Transport.Type != "" && p.Transport.Type != "stdio" || p.Identifier == "" {
			continue
		}
		version := p.Version
		if version == "latest" || strings.Contains(version, "${") {
			version = "" // a template that the release fills in: the latest
		}
		identifier := p.Identifier
		if i := strings.Index(identifier, "${"); i >= 0 {
			identifier = strings.TrimRight(identifier[:i], ":@=")
			if identifier == "" || strings.Contains(identifier, "${") {
				continue
			}
		}
		env := map[string]any{}
		for _, in := range p.EnvironmentVariables {
			if v, ok := registryValue(in, def.defaults, placeholderName(in.Name)); ok && in.Name != "" {
				env[in.Name] = v
			}
		}
		runtime := registryArgs(p.RuntimeArguments, def.defaults)
		var command string
		var args []any
		switch p.RegistryType {
		case "npm":
			command = "npx"
			args = append(args, "-y")
			pkg := identifier
			if version != "" {
				pkg += "@" + version
			}
			args = append(append(args, runtime...), pkg)
		case "pypi":
			command = "uvx"
			pkg := identifier
			if version != "" {
				pkg += "==" + version
			}
			args = append(runtime, pkg)
		case "oci":
			command = "docker"
			args = append([]any{"run", "-i", "--rm"}, runtime...)
			for _, k := range sortedKeys(env) {
				args = append(args, "-e", k)
			}
			image := identifier
			if version != "" && !strings.Contains(image[strings.LastIndex(image, "/")+1:], ":") {
				image += ":" + version
			}
			args = append(args, image)
		case "nuget":
			command = "dnx"
			pkg := identifier
			if version != "" {
				pkg += "@" + version
			}
			args = append(append(args, pkg, "--yes"), runtime...)
		default:
			continue
		}
		if p.RuntimeHint != "" && p.RegistryType != "oci" {
			command = p.RuntimeHint
		}
		args = append(args, registryArgs(p.PackageArguments, def.defaults)...)
		def.settings = map[string]any{"command": command, "args": args}
		if len(env) > 0 {
			def.settings["env"] = env
		}
		def.pkg = identifier
		return def
	}
	for _, r := range doc.Remotes {
		if r.Type != "streamable-http" && r.Type != "sse" || r.URL == "" {
			continue
		}
		url, _ := registryValue(registryInput{Value: r.URL, Variables: r.Variables}, def.defaults, "")
		kind := "http"
		if r.Type == "sse" {
			kind = "sse"
		}
		def.settings = map[string]any{"type": kind, "url": url}
		headers := map[string]any{}
		for _, h := range r.Headers {
			if v, ok := registryValue(h, def.defaults, placeholderName(h.Name)); ok && h.Name != "" {
				headers[h.Name] = v
			}
		}
		if len(headers) > 0 {
			def.settings["headers"] = headers
		}
		return def
	}
	warn("%s: no package or remote that aitools can install; skipped", relIn(root, file))
	return nil
}

// registryName derives a server name from a registry name such as
// io.github.microsoft/playwright-mcp: the part after the slash without "mcp"
// and "server", or the last label of the namespace when nothing else is left.
func registryName(full string) string {
	namespace, name, found := strings.Cut(full, "/")
	if !found {
		name, namespace = full, ""
	}
	name = mcpName(name)
	for _, affix := range []string{"mcp-server-", "server-mcp-", "mcp-", "server-"} {
		if rest := strings.TrimPrefix(name, affix); rest != name && rest != "" {
			name = rest
			break
		}
	}
	for _, affix := range []string{"-mcp-server", "-server-mcp", "-mcp", "-server"} {
		if rest := strings.TrimSuffix(name, affix); rest != name && rest != "" {
			name = rest
			break
		}
	}
	if (name == "mcp" || name == "server" || name == "mcp-server") && namespace != "" {
		labels := strings.Split(namespace, ".")
		if n := mcpName(labels[len(labels)-1]); n != "" {
			return n
		}
	}
	return name
}

// --- the settings of each platform ---------------------------------------------

// remoteKeys are the keys that agents use for a remote server's address and
// headers, in their different configurations.
var remoteKeys = []string{"type", "url", "serverUrl", "httpUrl", "headers", "http_headers"}

// canonicalSettings returns settings in the form of aitools.json, whatever
// platform's configuration they come from: a remote server has type http or
// sse, url, and headers.
func canonicalSettings(settings map[string]any) map[string]any {
	s := deepCopy(settings).(map[string]any)
	url := ""
	for _, key := range []string{"url", "serverUrl", "httpUrl"} {
		if v, _ := s[key].(string); v != "" && url == "" {
			url = v
		}
	}
	if url == "" || s["command"] != nil {
		return s
	}
	kind := "http"
	if t, _ := s["type"].(string); t == "sse" {
		kind = "sse"
	}
	headers := s["headers"]
	if headers == nil {
		headers = s["http_headers"]
	}
	for _, key := range remoteKeys {
		delete(s, key)
	}
	s["type"], s["url"] = kind, url
	if headers != nil {
		s["headers"] = headers
	}
	return s
}

// platformSettings writes settings in the form a platform's configuration
// expects.
func platformSettings(platform string, settings map[string]any) map[string]any {
	s := canonicalSettings(settings)
	url, _ := s["url"].(string)
	if url == "" || s["command"] != nil {
		if t, _ := s["type"].(string); t == "stdio" && platform != "claude-code" {
			delete(s, "type")
		}
		return s
	}
	kind, headers := s["type"], s["headers"]
	for _, key := range remoteKeys {
		delete(s, key)
	}
	urlKey, headersKey := "url", "headers"
	switch platform {
	case "claude-code":
		s["type"] = kind
	case "codex":
		headersKey = "http_headers"
	case "devin", "agy":
		urlKey = "serverUrl"
	}
	s[urlKey] = url
	if headers != nil {
		s[headersKey] = headers
	}
	return s
}

// extractValues finds the values that a configuration entry gives the
// placeholders of a template, such as a secret in env or in a header.
func extractValues(template, actual any, out map[string]string) {
	switch t := template.(type) {
	case string:
		a, ok := actual.(string)
		names := placeholderRe.FindAllStringSubmatch(t, -1)
		if !ok || len(names) == 0 {
			return
		}
		pattern := "^"
		last := 0
		for _, loc := range placeholderRe.FindAllStringIndex(t, -1) {
			pattern += regexp.QuoteMeta(t[last:loc[0]]) + "(.*?)"
			last = loc[1]
		}
		pattern += regexp.QuoteMeta(t[last:]) + "$"
		m := regexp.MustCompile(pattern).FindStringSubmatch(a)
		if m == nil {
			return
		}
		for i, name := range names {
			if cur, seen := out[name[1]]; !seen || isPlaceholderValue(cur, name[1]) {
				out[name[1]] = m[i+1]
			}
		}
	case map[string]any:
		a, _ := actual.(map[string]any)
		for k, v := range t {
			extractValues(v, a[k], out)
		}
	case []any:
		a, _ := actual.([]any)
		if len(a) == len(t) {
			for i := range t {
				extractValues(t[i], a[i], out)
			}
		}
	}
}
