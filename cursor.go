package main

import (
	"path/filepath"
)

// Cursor is now Grok Build: its editor became Grok Build's desktop app, and
// its CLI was replaced by Grok Build's terminal agent. aitools manages both as
// the "grok" platform. The name "cursor" is still accepted, in options and in
// aitools.json files, and the installs made for Cursor are still managed.

const formerCursor = "cursor"

func canonicalPlatform(name string) string {
	if name == formerCursor {
		return "grok"
	}
	return name
}

// namesOnlyCursor reports whether a manifest's platforms list names cursor and
// not grok.
func namesOnlyCursor(v any) bool {
	items, _ := v.([]any)
	cursor := false
	for _, item := range items {
		if item == "grok" {
			return false
		}
		cursor = cursor || item == formerCursor
	}
	return cursor
}

// dropCursorVariants drops the files a manifest meant for Cursor alone when it
// also has files for Grok: they would be two variants of the same files.
func dropCursorVariants(entries []manifestEntry) []manifestEntry {
	forGrok := false
	for _, e := range entries {
		forGrok = forGrok || !e.forCursor && contains(e.platforms, "grok")
	}
	var out []manifestEntry
	for _, e := range entries {
		if forGrok && e.forCursor {
			if len(e.platforms) == 1 {
				continue
			}
			var others []string
			for _, p := range e.platforms {
				if p != "grok" {
					others = append(others, p)
				}
			}
			e.platforms = others
		}
		out = append(out, e)
	}
	return out
}

// grokMcpConfigs lists the configs Grok Build reads MCP servers from, the
// preferred one first. The desktop app reads only .cursor/mcp.json, which the
// terminal agent reads as well; without the desktop app, the terminal agent's
// own config is better, because fewer other agents read it.
func grokMcpConfigs(grokDir, base string) []string {
	own := filepath.Join(grokDir, "config.toml")
	shared := filepath.Join(base, ".cursor", "mcp.json")
	if grokDesktop() {
		return []string{shared, own}
	}
	return []string{own, shared}
}

// adoptCursorInstalls turns the records of installs made for Cursor into
// records of Grok Build, which still finds the tools where they are. When a
// tool was installed for both, the Cursor copy is set aside: it is removed the
// next time the tool is installed, updated, or uninstalled.
func adoptCursorInstalls(data *stateData) {
	kept := data.Installs[:0:0]
	for _, e := range data.Installs {
		if e.Platform != formerCursor {
			kept = append(kept, e)
			continue
		}
		key := e.key()
		key.platform = "grok"
		if findEntry(data.Installs, key, e.kind()) != nil {
			data.cursorCopies = append(data.cursorCopies, e)
			continue
		}
		e.Platform = "grok"
		kept = append(kept, e)
	}
	data.Installs = kept
}

// cursorCopiesOf lists the places that hold a Cursor copy of a tool.
func (data *stateData) cursorCopiesOf(kind string, key entryKey) []string {
	var places []string
	for i := range data.cursorCopies {
		e := &data.cursorCopies[i]
		k := e.key()
		k.platform = key.platform
		if e.kind() == kind && key.platform == "grok" && k == key {
			places = append(places, e.place())
		}
	}
	return places
}

func (data *stateData) dropCursorCopies(kind string, key entryKey) {
	var kept []installEntry
	for _, e := range data.cursorCopies {
		k := e.key()
		k.platform = key.platform
		if e.kind() != kind || k != key {
			kept = append(kept, e)
		}
	}
	data.cursorCopies = kept
}

// place is where an install's tool is: the skills folder or the MCP config.
func (e *installEntry) place() string {
	if e.kind() == "mcp" {
		return e.ConfigPath
	}
	return filepath.Dir(e.SkillDir)
}
