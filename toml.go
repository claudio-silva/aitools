package main

import (
	"github.com/BurntSushi/toml"
)

// TOML agent configs (codex, grok) are read with a real parser; writing stays
// text-level (removeTomlServer + settingsToToml) so comments and formatting in
// the rest of the user's file survive.

// tomlServers decodes the [mcp_servers] table of a TOML config text.
func tomlServers(text, where string) map[string]any {
	var doc map[string]any
	if _, err := toml.Decode(text, &doc); err != nil {
		die("%s: %v", where, err)
	}
	servers, _ := doc["mcp_servers"].(map[string]any)
	if servers == nil {
		return map[string]any{}
	}
	return servers
}

// tomlServerTable returns the whole [mcp_servers.<name>] table, normalized to
// JSON-like values (numbers as float64 or int64, nested maps and slices).
func tomlServerTable(text, name string) map[string]any {
	table, _ := tomlServers(text, "TOML config")[name].(map[string]any)
	if table == nil {
		return nil
	}
	return normalizeTOML(table).(map[string]any)
}

func normalizeTOML(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, item := range t {
			out[k] = normalizeTOML(item)
		}
		return out
	case []map[string]any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = normalizeTOML(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = normalizeTOML(item)
		}
		return out
	}
	return v
}

func tomlServerNames(text string) []string {
	return sortedKeys(tomlServers(text, "TOML config"))
}

// tomlCommand returns the command of [mcp_servers.<name>], or "".
func tomlCommand(text, name string) string {
	command, _ := tomlServerTable(text, name)["command"].(string)
	return command
}

// tomlEnv returns the string entries of [mcp_servers.<name>.env].
func tomlEnv(text, name string) map[string]string {
	out := map[string]string{}
	env, _ := tomlServerTable(text, name)["env"].(map[string]any)
	for key, value := range env {
		if s, ok := value.(string); ok {
			out[key] = s
		}
	}
	return out
}
