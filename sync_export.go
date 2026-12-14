package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// syncSelection is what a sync covers: kinds, platforms, and the target's
// runtime and installed agents (platforms without an agent there are skipped).
type syncSelection struct {
	Kinds     []string
	Platforms []string // empty: every platform
	Target    runtimeInfo
}

func (s syncSelection) wantsKind(kind string) bool { return contains(s.Kinds, kind) }

// wantsPlatform: selected, and the agent is installed on both hosts. A
// platform the source lacks is never mirrored: in overwrite mode, "nothing
// to export" would otherwise remove everything on the target.
func (s syncSelection) wantsPlatform(p string) bool {
	return (len(s.Platforms) == 0 || contains(s.Platforms, p)) && contains(s.Target.Agents, p) && agentInstalled(p)
}

func localRuntime() runtimeInfo {
	host, _ := os.Hostname()
	return runtimeInfo{Version: versionString(), OS: runtime.GOOS, Arch: runtime.GOARCH, Host: host, Agents: installedAgents()}
}

// buildExport collects this host's managed skills and MCP servers, and its
// rules files, for the selection. Problems that would make the copy unfaithful
// (missing files, symlinks in payloads, binaries for another runtime) abort.
func buildExport(sel syncSelection) *bundleManifest {
	m := &bundleManifest{
		Bundle:    bundleFormat,
		CreatedBy: localRuntime(),
		Target:    sel.Target,
		Kinds:     sel.Kinds,
		Platforms: sel.Platforms,
	}
	data := loadState()
	var problems []string
	for _, e := range data.Installs {
		if e.Scope != "global" || !sel.wantsPlatform(e.Platform) || !sel.wantsKind(e.kind()) {
			continue
		}
		var item bundleItem
		var err error
		switch e.kind() {
		case "skill":
			item, err = exportSkill(e)
		case "mcp":
			item, err = exportMcp(e, sel.Target)
		}
		var w *withheld
		if errors.As(err, &w) {
			m.Withheld = append(m.Withheld, withheldItem{Kind: e.kind(), Name: e.toolName(), Platform: e.Platform, Reason: w.reason})
			continue
		}
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		m.Items = append(m.Items, item)
	}
	if sel.wantsKind("rule") {
		for _, p := range platformOrder {
			if sel.wantsPlatform(p) {
				m.Items = append(m.Items, exportRules(p)...)
			}
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		die("cannot export:\n  %s", strings.Join(problems, "\n  "))
	}
	sort.SliceStable(m.Items, func(i, j int) bool {
		a, b := m.Items[i], m.Items[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Platform < b.Platform
	})
	return m
}

// withheld marks an item the source cannot send, which is not an error.
type withheld struct{ reason string }

func (w *withheld) Error() string { return w.reason }

// portableSource makes a recorded source meaningful on another host: a local
// checkout becomes its origin URL, or "" when it has none (the target then
// gets updates through sync only).
func portableSource(source string) (out string) {
	if source == "" || !strings.HasPrefix(source, "/") {
		return source
	}
	defer func() {
		if recover() != nil {
			out = ""
		}
	}()
	raw, err := exec.Command("git", "-C", source, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	src := parseSource(strings.TrimSpace(string(raw)))
	if src.Kind != "remote" {
		return ""
	}
	return src.URL
}

// regularFilesUnder lists the regular files below dir, as slash paths
// relative to it. A symlink anywhere in a payload is an error: following it
// would copy something other than what was installed.
func regularFilesUnder(dir string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink; sync copies regular files only", display(p))
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", display(p))
		}
		rel, _ := filepath.Rel(dir, p)
		files[filepath.ToSlash(rel)] = p
		return nil
	})
	return files, err
}

// logicalDest maps an absolute path of an external skill file to a logical
// root, from the most to the least specific.
func logicalDest(p string, target Target) (root, rel string, ok bool) {
	rp := resolve(p)
	for _, r := range []struct{ root, dir string }{
		{rootSkill, target.SkillDir},
		{rootPlatform, target.PlatformHome},
		{rootCodex, codexHome()},
		{rootGrok, grokHome()},
		{rootHome, homeDir()},
	} {
		dir := resolve(r.dir)
		if isInside(rp, dir) && rp != dir {
			rel, _ := filepath.Rel(dir, rp)
			return r.root, filepath.ToSlash(rel), true
		}
	}
	return "", "", false
}

func exportSkill(e installEntry) (bundleItem, error) {
	name := e.toolName()
	item := bundleItem{Kind: "skill", Name: name, Platform: e.Platform, Scope: "global", Source: portableSource(e.Source)}
	where := fmt.Sprintf("skill %s (%s)", name, e.Platform)
	target := makeTarget(e.Platform, "global", "", name)
	if e.SkillDir == "" || !isDir(e.SkillDir) || isSymlink(e.SkillDir) {
		return item, fmt.Errorf("%s: %s is missing; run aitools update to restore it", where, display(e.SkillDir))
	}
	// the record's directory is authoritative even if paths moved since
	target.SkillDir = e.SkillDir
	files, err := regularFilesUnder(e.SkillDir)
	if err != nil {
		return item, fmt.Errorf("%s: %v", where, err)
	}
	for _, rel := range sortedKeys(files) {
		item.Files = append(item.Files, bundleFile{Root: rootSkill, Rel: rel, src: files[rel]})
	}
	for _, ext := range e.ExternalFiles {
		if !isFile(ext) || isSymlink(ext) {
			return item, fmt.Errorf("%s: recorded file %s is missing or not a regular file", where, display(ext))
		}
		root, rel, ok := logicalDest(ext, target)
		if !ok {
			return item, fmt.Errorf("%s: %s is outside the directories sync can map", where, display(ext))
		}
		item.Files = append(item.Files, bundleFile{Root: root, Rel: rel, src: ext})
	}
	return item, nil
}

// readServerSettings returns the current config entry of an MCP server.
func readServerSettings(config, name string) map[string]any {
	if strings.HasSuffix(config, ".toml") {
		return tomlServerTable(readFile(config), name)
	}
	entry, _ := jsonServers(config)[name].(map[string]any)
	if entry == nil {
		return nil
	}
	return deepCopy(entry).(map[string]any)
}

// reversePlaceholders turns host-specific paths back into $BINARY and
// $SERVER_DIR so the target can substitute its own.
func reversePlaceholders(value any, mapping [][2]string) any {
	switch v := value.(type) {
	case string:
		for _, m := range mapping {
			if m[0] != "" {
				v = strings.ReplaceAll(v, m[0], m[1])
			}
		}
		return v
	case map[string]any:
		out := map[string]any{}
		for k, item := range v {
			out[k] = reversePlaceholders(item, mapping)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = reversePlaceholders(item, mapping)
		}
		return out
	}
	return value
}

func exportMcp(e installEntry, target runtimeInfo) (bundleItem, error) {
	item := bundleItem{Kind: "mcp", Name: e.Name, Platform: e.Platform, Scope: "global", Source: portableSource(e.Source)}
	where := fmt.Sprintf("MCP server %s (%s)", e.Name, e.Platform)
	settings := map[string]any(nil)
	if e.ConfigPath != "" && exists(e.ConfigPath) {
		settings = readServerSettings(e.ConfigPath, e.Name)
	}
	if settings == nil {
		return item, fmt.Errorf("%s: no entry in %s; run aitools update to restore it", where, display(e.ConfigPath))
	}
	var mapping [][2]string
	// longest paths first, so a binary inside the payload maps to $BINARY
	for _, pair := range [][2]string{{e.BinaryPath, "$BINARY"}, {e.ServerDir, "$SERVER_DIR"}} {
		if pair[0] == "" {
			continue
		}
		for _, form := range uniqueStrings([]string{pair[0], resolve(pair[0]), expandHome(pair[0])}) {
			mapping = append(mapping, [2]string{form, pair[1]})
		}
	}
	sort.SliceStable(mapping, func(i, j int) bool { return len(mapping[i][0]) > len(mapping[j][0]) })
	item.Settings = reversePlaceholders(settings, mapping).(map[string]any)
	if e.BinaryPath != "" {
		if !isFile(e.BinaryPath) {
			return item, fmt.Errorf("%s: binary %s is missing", where, display(e.BinaryPath))
		}
		src := e.BinaryPath
		if target.OS != runtime.GOOS || target.Arch != runtime.GOARCH {
			// the installed binary is for this system; use the stashed
			// variant for the target's, taken from the same install
			src = stashedBinary(e.Name, target.OS, target.Arch)
			if src == "" {
				return item, &withheld{fmt.Sprintf("no binary for %s/%s", target.OS, target.Arch)}
			}
		}
		item.Files = append(item.Files, bundleFile{Root: rootBinary, src: src})
		// the per-system variants travel too, so the target can sync onward
		if entries, err := os.ReadDir(binaryStashDir(e.Name)); err == nil {
			for _, s := range entries {
				p := filepath.Join(binaryStashDir(e.Name), s.Name())
				if s.Type().IsRegular() && runtimeSuffixRe.MatchString(strings.TrimPrefix(s.Name(), e.Name)) {
					item.Files = append(item.Files, bundleFile{Root: rootStash, Rel: s.Name(), src: p})
				}
			}
		}
	}
	if e.ServerDir != "" {
		if !isDir(e.ServerDir) {
			return item, fmt.Errorf("%s: payload %s is missing", where, display(e.ServerDir))
		}
		files, err := regularFilesUnder(e.ServerDir)
		if err != nil {
			return item, fmt.Errorf("%s: %v", where, err)
		}
		for _, rel := range sortedKeys(files) {
			item.Files = append(item.Files, bundleFile{Root: rootServer, Rel: rel, src: files[rel]})
		}
	}
	return item, nil
}

// exportRules collects the platform's rules artifacts that exist. Symlinks
// are followed (their content is copied); broken ones are skipped.
func exportRules(platform string) []bundleItem {
	var items []bundleItem
	for _, a := range ruleArtifacts(platform) {
		if !exactNameExists(a.Path) {
			continue
		}
		item := bundleItem{Kind: "rule", Name: a.ID, Platform: platform, Scope: "global"}
		st, err := os.Stat(a.Path)
		switch {
		case err != nil:
			warn("skipping %s: broken symlink", displayLink(a.Path))
			continue
		case a.Tree && st.IsDir():
			for _, f := range ruleTreeFiles(a.Path) {
				item.Files = append(item.Files, f)
			}
		case !a.Tree && st.Mode().IsRegular():
			item.Files = append(item.Files, bundleFile{Root: rootRule, src: a.Path})
		default:
			warn("skipping %s: unexpected file type", displayLink(a.Path))
			continue
		}
		items = append(items, item)
	}
	return items
}

// ruleTreeFiles lists the files of a rules folder, following symlinks to
// files; broken links and links to directories are skipped with a warning.
func ruleTreeFiles(dir string) []bundleFile {
	var files []bundleFile
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.Type()&fs.ModeSymlink != 0 {
			st, err := os.Stat(p)
			switch {
			case err != nil:
				warn("skipping %s: broken symlink", displayLink(p))
			case st.Mode().IsRegular():
				files = append(files, bundleFile{Root: rootRule, Rel: rel, src: p})
			default:
				warn("skipping %s: symlink to a directory", displayLink(p))
			}
			return nil
		}
		if d.Type().IsRegular() {
			files = append(files, bundleFile{Root: rootRule, Rel: rel, src: p})
		}
		return nil
	})
	return files
}
