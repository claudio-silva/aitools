package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// A fingerprint identifies what a repository offered when a tool was
// installed. `update` reinstalls a tool when its fingerprint changes: file
// times alone would not do, because every file of a downloaded repository
// carries the time of the latest commit. Comparing with the source at install
// time, instead of with the installed copy, also leaves local edits of the
// installed copy alone.

var fileHashes = map[string]string{}

// fileHash identifies a file's content and whether it is executable.
func fileHash(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return "missing"
	}
	key := fmt.Sprintf("%s\x00%d\x00%d\x00%o", path, st.Size(), st.ModTime().UnixNano(), st.Mode().Perm())
	if sum, ok := fileHashes[key]; ok {
		return sum
	}
	f, err := os.Open(path)
	if err != nil {
		die("cannot read %s: %v", display(path), err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		die("cannot read %s: %v", display(path), err)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if st.Mode().Perm()&0o111 != 0 {
		sum += "+x"
	}
	fileHashes[key] = sum
	return sum
}

func hashLines(lines []string) string {
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:16])
}

func pairLines(pairs []filePair, root string) []string {
	var lines []string
	for _, p := range pairs {
		lines = append(lines, "file "+relIn(resolve(root), p.dest)+" "+fileHash(p.src))
	}
	return lines
}

// skillFingerprint covers the files a skill installs, where they go, and the
// paths it removes.
func skillFingerprint(skill Skill, target Target) string {
	lines := pairLines(expandInstall(skill, skill.Manifest, target), target.SkillDir)
	for _, path := range expandRemove(skill.Name, skill.Manifest, target) {
		lines = append(lines, "remove "+path)
	}
	return hashLines(lines)
}

// mcpFingerprint covers an MCP server's binary, files, and settings (with
// placeholders, not the secrets that fill them).
func mcpFingerprint(server *McpServer) string {
	settings, _ := json.Marshal(server.Settings)
	lines := []string{"settings " + string(settings)}
	if len(server.Defaults) > 0 {
		defaults, _ := json.Marshal(server.Defaults)
		lines = append(lines, "defaults "+string(defaults))
	}
	if server.Binary != "" {
		lines = append(lines, "binary "+strings.TrimSuffix(fileHash(server.Binary), "+x"))
	}
	if len(server.Files) > 0 {
		dir := serverDir(server.Name)
		lines = append(lines, pairLines(expandMcpFiles(server, dir), dir)...)
	}
	return hashLines(lines)
}

// skillIsNewer reports whether the repository's skill should replace the
// install: it changed since, or an installed file is missing.
func skillIsNewer(skill Skill, target Target, entry *installEntry) bool {
	if !isFile(filepath.Join(target.SkillDir, "SKILL.md")) {
		return false
	}
	pairs := expandInstall(skill, skill.Manifest, target)
	newer := false
	keep := map[string]bool{}
	for _, p := range pairs {
		src, srcErr := os.Stat(p.src)
		dest, err := os.Stat(p.dest)
		if err != nil || !dest.Mode().IsRegular() {
			return true
		}
		newer = newer || srcErr == nil && src.ModTime().After(dest.ModTime())
		keep[relIn(resolve(target.SkillDir), p.dest)] = true
	}
	if entry != nil && entry.Fingerprint != "" {
		return entry.Fingerprint != skillFingerprint(skill, target)
	}
	// Synced installs, and those of earlier versions, have no fingerprint. The
	// repository wins only when it is both newer and different: a synced copy
	// may be ahead of it.
	if !newer {
		return false
	}
	for _, p := range pairs {
		if fileHash(p.src) != fileHash(p.dest) {
			return true
		}
	}
	return len(staleFiles(target.SkillDir, keep)) > 0
}
