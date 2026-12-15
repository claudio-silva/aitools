package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// legacyName was the name of the repository and of the state and data
// directories up to 0.2.0.
const legacyName = "ai-tools"

// migrateDirs moves the state and data directories of older versions to their
// present names. Install records and agent configurations hold absolute paths
// of MCP payloads in the data directory, so those are updated too.
func migrateDirs() {
	move := func(root string) bool {
		from, to := filepath.Join(root, legacyName), filepath.Join(root, "aitools")
		if !isDir(from) || isSymlink(from) || present(to) {
			return false
		}
		if err := os.Rename(from, to); err != nil {
			die("cannot rename %s to %s: %v", display(from), display(to), err)
		}
		fmt.Fprintf(os.Stderr, "moved %s to %s\n", display(from), display(to))
		return true
	}
	oldPayloads := filepath.Join(dataRoot(), legacyName, "mcp")
	forms := uniqueStrings([]string{oldPayloads, resolve(oldPayloads)})
	move(stateRoot())
	if !move(dataRoot()) {
		return
	}
	newPayloads := filepath.Join(dataRoot(), "aitools", "mcp")
	relocate := func(text string) string {
		for _, form := range forms {
			text = strings.ReplaceAll(text, form+"/", newPayloads+"/")
		}
		return text
	}
	data := loadState()
	changed := false
	done := map[string]bool{}
	for i := range data.Installs {
		e := &data.Installs[i]
		if e.ServerDir == "" {
			continue
		}
		if dir := relocate(e.ServerDir); dir != e.ServerDir {
			e.ServerDir = dir
			changed = true
		}
		config := expandHome(e.ConfigPath)
		if e.ConfigPath == "" || done[config] || !isFile(config) {
			continue
		}
		done[config] = true
		old := readFile(config)
		if text := relocate(old); text != old {
			atomicWrite(config, text)
		}
	}
	if changed {
		saveState(data)
	}
}
