package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// formatsRepo is a repository like Perplexity's: the same server in mcp.json
// (without its key), in a Claude Code marketplace entry (with it), and in
// server.json, and a remote variant in a nested Agent Plugin.
func formatsRepo(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "repo")
	writeFile(t, filepath.Join(root, "plugin.json"), `{"name": "p"}`)
	writeFile(t, filepath.Join(root, "mcp.json"), `{"mcpServers": {"px": {"type": "stdio", "command": "npx", "args": ["-y", "@ex/px-server"]}}}`)
	writeFile(t, filepath.Join(root, ".claude-plugin", "marketplace.json"), `{"plugins": [{"name": "p", "source": "./",
		"mcpServers": {"px": {"command": "npx", "args": ["-y", "@ex/px-server"],
			"env": {"PX_KEY": "${PX_KEY}", "PX_TIMEOUT": "${PX_TIMEOUT:-600}"}}}}]}`)
	writeFile(t, filepath.Join(root, "server.json"), `{"name": "io.example/mcp-server", "version": "1.2.0",
		"packages": [{"registryType": "npm", "identifier": "@ex/px-server", "version": "1.2.0", "transport": {"type": "stdio"},
			"environmentVariables": [{"name": "PX_KEY", "isRequired": true, "isSecret": true}, {"name": "PX_REGION", "isRequired": true, "default": "eu"}]}]}`)
	writeFile(t, filepath.Join(root, "remote", "plugin.json"), `{"name": "remote"}`)
	writeFile(t, filepath.Join(root, "remote", "mcp.json"), `{"mcpServers": {"px": {"type": "streamable-http", "url": "https://mcp.example.com/mcp",
		"headers": {"Authorization": "Bearer ${PX_KEY}"}}}}`)
	return root
}

func serverEntry(t *testing.T, config string) map[string]any {
	t.Helper()
	entry := readServerSettings(config, "px")
	if entry == nil {
		t.Fatalf("no px in %s:\n%s", config, readFile(config))
	}
	return entry
}

func TestStandardFormats(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "codex", "claude", "devin", "agy", "grok")
	repo := formatsRepo(t)
	t.Setenv("PX_KEY", "k1")

	code, out := output(t, "list", repo)
	check(t, code, out, "px  (mcp)")
	if strings.Contains(out, "example") {
		t.Errorf("server.json is listed as another server:\n%s", out)
	}

	// the definitions of the same command are combined, and server.json adds
	// the variables it requires
	code, out = output(t, "install", repo, "px", "-p", "claude-code,codex")
	check(t, code, out, "installed px → claude-code", "installed px → codex")
	want := map[string]any{"command": "npx", "args": []any{"-y", "@ex/px-server"},
		"env": map[string]any{"PX_KEY": "k1", "PX_TIMEOUT": "600", "PX_REGION": "eu"}}
	if got := serverEntry(t, filepath.Join(home, ".claude.json")); !reflect.DeepEqual(got, want) {
		t.Errorf("claude-code: %v", got)
	}
	if got := serverEntry(t, filepath.Join(home, ".codex", "config.toml")); !reflect.DeepEqual(got, want) {
		t.Errorf("codex: %v", got)
	}
	code, out = output(t, "about", repo, "px")
	check(t, code, out, "described in  mcp.json")

	// the remote variant, in the form of each agent
	project := filepath.Join(home, "proj")
	os.MkdirAll(project, 0o755)
	t.Setenv("PX_KEY", "k2")
	code, out = output(t, "install", repo+"/remote", "px", "--local", "-C", project)
	check(t, code, out, "installed px → agy (local)")
	header := map[string]any{"Authorization": "Bearer k2"}
	url := "https://mcp.example.com/mcp"
	for config, want := range map[string]map[string]any{
		".mcp.json":               {"type": "http", "url": url, "headers": header},
		".codex/config.toml":      {"url": url, "http_headers": header},
		".devin/mcp_config.json":  {"serverUrl": url, "headers": header},
		".agents/mcp_config.json": {"serverUrl": url, "headers": header},
		".grok/config.toml":       {"url": url, "headers": header},
	} {
		if got := serverEntry(t, filepath.Join(project, config)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v", config, got)
		}
	}

	// each install is updated from its own definition, with its own secrets
	t.Setenv("PX_KEY", "")
	code, out = output(t, "update", "-g", "-l", "-C", project, "--keys")
	check(t, code, out, "refreshed keys px → codex (global)", "refreshed keys px → grok (local)")
	if got := serverEntry(t, filepath.Join(project, ".mcp.json"))["headers"]; !reflect.DeepEqual(got, header) {
		t.Errorf("the key in the header was lost: %v", got)
	}
	if got := serverEntry(t, filepath.Join(home, ".claude.json"))["env"].(map[string]any)["PX_KEY"]; got != "k1" {
		t.Errorf("the global key was lost: %v", got)
	}
	code, out = output(t, "installed", "-g", "-l", "-C", project)
	check(t, code, out, "◉ px")
	if strings.Contains(out, "▲") {
		t.Errorf("an install is compared with another definition:\n%s", out)
	}
	code, out = output(t, "update", "-g", "-l", "-C", project)
	check(t, code, out, "nothing to update")

	// aitools.json takes precedence
	writeFile(t, filepath.Join(repo, manifestName), `{"mcp": {"px": {"settings": {"command": "px-own"}}}}`)
	code, out = output(t, "about", repo, "px")
	check(t, code, out, "path       .")
	if strings.Contains(out, "described in") {
		t.Errorf("aitools.json does not take precedence:\n%s", out)
	}
}

func TestRegistryServers(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "claude")
	write := func(doc string) string {
		root := filepath.Join(t.TempDir(), "repo")
		writeFile(t, filepath.Join(root, "server.json"), doc)
		// the repository's own configuration, not a tool: the root is not a plugin
		writeFile(t, filepath.Join(root, ".mcp.json"), `{"mcpServers": {"dev-only": {"command": "dev"}}}`)
		return root
	}
	t.Setenv("API_TOKEN", "tok")

	repo := write(`{"name": "io.github.someone/weather", "packages": [
		{"registryType": "mcpb", "identifier": "https://example.com/w.mcpb", "transport": {"type": "stdio"}},
		{"registryType": "pypi", "identifier": "weather-mcp", "version": "0.4.1", "transport": {"type": "stdio"},
			"packageArguments": [{"type": "named", "name": "--units", "value": "metric"}, {"type": "positional", "valueHint": "api_token", "isRequired": true},
				{"type": "named", "name": "--verbose"}]}]}`)
	code, out := output(t, "install", repo, "weather")
	check(t, code, out, "installed weather → claude-code")
	want := map[string]any{"command": "uvx", "args": []any{"weather-mcp==0.4.1", "--units", "metric", "tok"}}
	if got := readServerSettings(filepath.Join(home, ".claude.json"), "weather"); !reflect.DeepEqual(got, want) {
		t.Errorf("package: %v", got)
	}

	repo = write(`{"name": "com.example/mcp", "remotes": [{"type": "sse", "url": "https://{region}.example.com/sse",
		"variables": {"region": {"default": "eu"}}, "headers": [{"name": "X-Token", "value": "{api_token}", "isSecret": true}]}]}`)
	code, out = output(t, "list", repo)
	check(t, code, out, "claude-code\n  example  (mcp)", "codex\n  (none)")
	if strings.Contains(out, "dev-only") {
		t.Errorf("the repository's own .mcp.json is listed:\n%s", out)
	}
	if strings.Contains(out, "agy\n  example") {
		t.Errorf("an SSE server is offered to an agent without SSE:\n%s", out)
	}
	code, out = output(t, "install", repo, "example")
	check(t, code, out)
	want = map[string]any{"type": "sse", "url": "https://eu.example.com/sse", "headers": map[string]any{"X-Token": "tok"}}
	if got := readServerSettings(filepath.Join(home, ".claude.json"), "example"); !reflect.DeepEqual(got, want) {
		t.Errorf("remote: %v", got)
	}
}

func TestPluginServerFiles(t *testing.T) {
	home := isolate(t)
	fakeAgents(t, "claude")
	root := filepath.Join(t.TempDir(), "repo")
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name": "tools", "mcpServers": "./servers.json"}`)
	writeFile(t, filepath.Join(root, "servers.json"), `{"mcpServers": {"local-tool": {"command": "node",
		"args": ["${CLAUDE_PLUGIN_ROOT}/server.js"], "env": {"CACHE": "${CLAUDE_PLUGIN_DATA}/cache"}}}}`)
	writeFile(t, filepath.Join(root, "server.js"), "console.log(1)")
	writeFile(t, filepath.Join(root, "broken", "plugin.json"), `{}`)
	writeFile(t, filepath.Join(root, "broken", "mcp.json"), `{not json`)

	code, out := output(t, "install", root, "local-tool")
	check(t, code, out, "broken/mcp.json: not valid JSON")
	payload := serverDir("local-tool")
	has(t, true, filepath.Join(payload, "server.js"), serverDataDir("local-tool"))
	entry := readServerSettings(filepath.Join(home, ".claude.json"), "local-tool")
	raw, _ := json.Marshal(entry)
	if !strings.Contains(string(raw), filepath.Join(payload, "server.js")) || !strings.Contains(string(raw), filepath.Join(serverDataDir("local-tool"), "cache")) {
		t.Errorf("the plugin's paths are not replaced: %s", raw)
	}
}

func TestRegistryName(t *testing.T) {
	for full, want := range map[string]string{
		"ai.perplexity/mcp-server":           "perplexity",
		"io.github.someone/weather":          "weather",
		"io.github.microsoft/playwright-mcp": "playwright",
		"io.github.github/github-mcp-server": "github",
		"io.example/mcp-server-fetch":        "fetch",
		"com.example/Weather_Server":         "weather",
		"com.example/server":                 "example",
		"plain":                              "plain",
	} {
		if got := registryName(full); got != want {
			t.Errorf("registryName(%q) = %q, want %q", full, got, want)
		}
	}
}
