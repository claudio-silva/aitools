package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// An MCP server can ship one binary per OS and CPU as bin/<name>-<os>-<arch>
// (Go's names: darwin, linux; arm64, amd64), with bin/<name> as the fallback
// for older aitools versions. No manifest key is involved, so repositories
// using the convention stay readable by every aitools version.
//
// On install, aitools copies the binary for the running system to ~/bin or
// ~/.local/bin, and keeps every per-runtime variant in a stash
// (~/.local/share/ai-tools/binaries/<name>/). The stash is a snapshot of the
// installed version, so sync can give another host the binary matching what
// is installed here, without fetching a repository that may have moved on.

var runtimeSuffixRe = regexp.MustCompile(`^-([a-z0-9]+)-([a-z0-9]+)$`)

// runtimeBinaries lists bin/<name>-<os>-<arch> files, keyed by "os/arch".
func runtimeBinaries(dir, name string) map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(filepath.Join(dir, "bin"))
	if err != nil {
		return out
	}
	for _, e := range entries {
		file := e.Name()
		if len(file) <= len(name) || file[:len(name)] != name || !e.Type().IsRegular() {
			continue
		}
		if m := runtimeSuffixRe.FindStringSubmatch(file[len(name):]); m != nil {
			out[m[1]+"/"+m[2]] = filepath.Join(dir, "bin", file)
		}
	}
	return out
}

func binaryStashDir(name string) string {
	return filepath.Join(dataRoot(), "ai-tools", "binaries", name)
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
		copyFile(server.Binaries[key], filepath.Join(tmp, filepath.Base(server.Binaries[key])))
	}
	os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		die("cannot write %s: %v", display(dir), err)
	}
}

// stashedBinary returns the stashed binary of name for goos/goarch, or "".
func stashedBinary(name, goos, goarch string) string {
	p := filepath.Join(binaryStashDir(name), runtimeBinaryName(name, goos, goarch))
	if isFile(p) && !isSymlink(p) {
		return p
	}
	return ""
}

// dropStash removes name's stash once no install uses its binary.
func dropStash(name string) {
	if dir := binaryStashDir(name); present(dir) {
		os.RemoveAll(dir)
	}
}
