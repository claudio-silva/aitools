package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

// The target side of a sync: compare the bundle with this host's records,
// check every conflict, and only then change anything.

type syncMode string

const (
	modeOverwrite syncMode = "overwrite"
	modeMerge     syncMode = "merge"
	modeUpdate    syncMode = "update"
)

type syncPlan struct {
	Changes  []string `json:"changes"`
	Removals []string `json:"removals"`
	Skipped  []string `json:"skipped"`
	Current  int      `json:"current"` // items already identical
	Digest   string   `json:"digest"`
	restart  []string // MCP servers that running agents keep the old version of
	ops      []func()
	removeOp []func()
}

func (p *syncPlan) computeDigest() {
	h := sha256.New()
	for _, group := range [][]string{p.Changes, p.Removals, p.Skipped} {
		for _, line := range group {
			h.Write([]byte(line + "\n"))
		}
		h.Write([]byte{0})
	}
	p.Digest = hex.EncodeToString(h.Sum(nil))[:16]
}

func (p *syncPlan) empty() bool { return len(p.Changes) == 0 && len(p.Removals) == 0 }

// planner accumulates a plan and every conflict found.
type planner struct {
	mode      syncMode
	force     bool
	plan      *syncPlan
	conflicts []string
	claimed   map[string]string // destination → sha256
	foldCase  bool
}

func (pl *planner) conflict(format string, args ...any) {
	pl.conflicts = append(pl.conflicts, fmt.Sprintf(format, args...))
}

func (pl *planner) claimKey(dest string) string {
	if pl.foldCase {
		return strings.ToLower(dest)
	}
	return dest
}

// claim registers a destination; two items writing different content to one
// path (including paths that differ only by case on a case-insensitive
// filesystem) conflict. Returns false when the same content is already
// claimed, so the caller can skip the duplicate.
func (pl *planner) claim(dest, sha string) bool {
	key := pl.claimKey(dest)
	if prev, ok := pl.claimed[key]; ok {
		if prev != sha {
			pl.conflict("two synced items write different content to %s", displayLink(dest))
		}
		return false
	}
	pl.claimed[key] = sha
	return true
}

func hasContent(p, sha string) bool {
	if !isFile(p) || isSymlink(p) {
		return false
	}
	got, err := fileSHA256(p)
	return err == nil && got == sha
}

// syncScope returns the platforms the bundle covers that have an agent on
// this host, and notes the others as skipped.
func syncScope(m *bundleManifest, plan *syncPlan) []string {
	var scope []string
	for _, p := range platformOrder {
		if len(m.Platforms) > 0 && !contains(m.Platforms, p) {
			continue
		}
		if !agentInstalled(p) {
			plan.Skipped = append(plan.Skipped, fmt.Sprintf("%s: agent not installed on the target", p))
			continue
		}
		if !contains(m.CreatedBy.Agents, p) {
			plan.Skipped = append(plan.Skipped, fmt.Sprintf("%s: agent not installed on the source", p))
			continue
		}
		scope = append(scope, p)
	}
	return scope
}

func checkBundleVersion(m *bundleManifest) {
	theirs, ok1 := parseSemver(m.CreatedBy.Version)
	ours, ok2 := parseSemver(versionString())
	if ok1 && ok2 && !theirs.compatible(ours) {
		die("the bundle comes from aitools %s and this is aitools %s; both hosts need the same major and minor version", theirs, ours)
	}
}

// planSync builds the target-side plan for a verified bundle.
func planSync(m *bundleManifest, mode syncMode, force bool) *syncPlan {
	checkBundleVersion(m)
	pl := &planner{mode: mode, force: force, plan: &syncPlan{}, claimed: map[string]string{}}
	pl.foldCase = caseInsensitiveFS(homeDir())
	scope := syncScope(m, pl.plan)
	data := loadState()
	if contains(m.Kinds, "skill") {
		pl.planSkills(m, scope, data)
	}
	if contains(m.Kinds, "mcp") {
		pl.planMcps(m, scope, data)
	}
	if contains(m.Kinds, "rule") {
		pl.planRules(m, scope)
	}
	if len(pl.conflicts) > 0 {
		sort.Strings(pl.conflicts)
		die("sync stopped before changing anything:\n  %s", strings.Join(uniqueStrings(pl.conflicts), "\n  "))
	}
	pl.plan.computeDigest()
	return pl.plan
}

// runPlan applies a plan: installs and replacements first, removals last, so
// a file shared by two items is never removed before its new owner lands.
func runPlan(plan *syncPlan) {
	for _, op := range plan.ops {
		op()
	}
	for _, op := range plan.removeOp {
		op()
	}
	printRestart(plan.restart)
}

// --- skills ------------------------------------------------------------------------

// bundleDest maps a skill file's logical destination to a path on this host.
func bundleDest(f bundleFile, target Target) string {
	rel := filepath.FromSlash(f.Rel)
	switch f.Root {
	case rootSkill:
		return filepath.Join(target.SkillDir, rel)
	case rootPlatform:
		return filepath.Join(target.PlatformHome, rel)
	case rootCodex:
		return filepath.Join(codexHome(), rel)
	case rootGrok:
		return filepath.Join(grokHome(), rel)
	case rootHome:
		return filepath.Join(homeDir(), rel)
	}
	die("sync bundle: unexpected root %q for a skill", f.Root)
	return ""
}

func (pl *planner) planSkills(m *bundleManifest, scope []string, data *stateData) {
	synced := map[entryKey]bool{}
	for _, item := range m.Items {
		if item.Kind != "skill" || !contains(scope, item.Platform) {
			continue
		}
		target := makeTarget(item.Platform, "global", "", item.Name)
		key := target.key(item.Name)
		synced[key] = true
		pl.planSkill(item, target, data)
	}
	if pl.mode != modeOverwrite {
		return
	}
	for _, e := range data.Installs {
		if e.kind() != "skill" || e.Scope != "global" || !contains(scope, e.Platform) || synced[e.key()] {
			continue
		}
		name, platform := e.toolName(), e.Platform
		target := makeTarget(platform, "global", "", name)
		pl.plan.Removals = append(pl.plan.Removals, fmt.Sprintf("skill %s (%s)", name, platform))
		pl.plan.removeOp = append(pl.plan.removeOp, func() {
			skip := map[entryKey]bool{target.key(name): true}
			if plan := planUninstall(name, target, nil, data, skip, false); plan != nil {
				applyPlan(plan, false)
			}
			dropInstall(data, name, target, "skill")
			saveState(data)
		})
	}
}

func (pl *planner) planSkill(item bundleItem, target Target, data *stateData) {
	label := fmt.Sprintf("skill %s (%s)", item.Name, item.Platform)
	rec := findEntry(data.Installs, target.key(item.Name), "skill")
	if pl.mode == modeUpdate && rec == nil {
		pl.plan.Skipped = append(pl.plan.Skipped, label+": not installed here")
		return
	}
	skillDir := target.SkillDir
	if isSymlink(skillDir) {
		pl.conflict("%s: %s is a symlink", label, displayLink(skillDir))
		return
	}
	replaceForeign := false
	if (rec == nil || !samePlace(rec.place(), target.SkillsDir)) && present(skillDir) && !skillDirRecorded(data, skillDir) {
		if !pl.force {
			pl.conflict("%s: %s exists and was not installed by aitools (use --force to replace it)", label, displayLink(skillDir))
			return
		}
		replaceForeign = true
	}
	plan := &Plan{Skill: Skill{Name: item.Name, Path: "."}, Target: target}
	keep := map[string]bool{}
	var external []string
	differs := rec == nil || replaceForeign
	// an install in another folder (one made for Cursor) moves to this one
	old := data.cursorCopiesOf("skill", target.key(item.Name))
	if rec != nil && !samePlace(rec.place(), target.SkillsDir) {
		old = append(old, rec.place())
	}
	differs = differs || len(old) > 0
	for _, f := range item.Files {
		dest := bundleDest(f, target)
		if isDir(dest) && !isSymlink(dest) {
			pl.conflict("%s: %s is a directory", label, displayLink(dest))
			continue
		}
		if f.Root == rootSkill {
			keep[f.Rel] = true
		} else {
			dest = resolveAllowed(dest, target, label+": cannot install")
			external = append(external, dest)
			owned := rec != nil && contains(rec.ExternalFiles, dest)
			if present(dest) && !owned && !stillNeeded(data.Installs, dest, nil) && !hasContent(dest, f.SHA256) && !pl.force {
				pl.conflict("%s: %s exists and was not installed by aitools (use --force to replace it)", label, displayLink(dest))
				continue
			}
		}
		if !pl.claim(dest, f.SHA256) {
			continue
		}
		if !hasContent(dest, f.SHA256) {
			differs = true
		}
		plan.Actions = append(plan.Actions, Action{Kind: "copy", Path: dest, Src: f.src})
	}
	if replaceForeign {
		plan.Actions = append([]Action{{Kind: "remove", Path: skillDir}}, plan.Actions...)
	} else {
		for _, stale := range staleFiles(skillDir, keep) {
			plan.Actions = append(plan.Actions, Action{Kind: "remove", Path: stale})
			differs = true
		}
		for _, dir := range emptyDirs(skillDir, keep) {
			plan.Actions = append(plan.Actions, Action{Kind: "remove", Path: dir})
		}
	}
	if rec != nil {
		skip := map[entryKey]bool{target.key(item.Name): true}
		for _, old := range rec.ExternalFiles {
			if contains(external, old) {
				continue
			}
			differs = true
			if present(old) && !stillNeeded(data.Installs, old, skip) {
				plan.Actions = append(plan.Actions, Action{Kind: "remove", Path: resolveAllowed(old, target, label+": cannot remove")})
			}
		}
	}
	if !differs {
		pl.plan.Current++
		if rec.Source != item.Source {
			pl.plan.ops = append(pl.plan.ops, func() {
				if r := findEntry(data.Installs, target.key(item.Name), "skill"); r != nil {
					r.Source = item.Source
					saveState(data)
				}
			})
		}
		return
	}
	verb := "update"
	switch {
	case replaceForeign:
		verb = "replace foreign"
	case rec == nil:
		verb = "install"
	}
	pl.plan.Changes = append(pl.plan.Changes, verb+" "+label)
	sort.Strings(external)
	pl.plan.ops = append(pl.plan.ops, func() {
		applyPlan(plan, false)
		dropInstall(data, item.Name, target, "skill")
		data.Installs = append(data.Installs, installEntry{
			Kind: "skill", Skill: item.Name, Platform: target.Platform, Scope: "global",
			SkillDir: resolve(skillDir), ExternalFiles: external, Source: item.Source,
		})
		saveState(data)
		places{"skill", "global", ""}.retire(data, item.Name, target.Platform, old, platformOrder, []string{target.Platform}, false)
	})
}

// --- MCP servers -----------------------------------------------------------------------

// normalizedJSON compares settings across JSON and TOML number types.
func normalizedJSON(v any) any {
	raw, _ := json.Marshal(v)
	var out any
	json.Unmarshal(raw, &out)
	return out
}

func (pl *planner) planMcps(m *bundleManifest, scope []string, data *stateData) {
	synced := map[entryKey]bool{}
	for _, w := range m.Withheld {
		if w.Kind != "mcp" || !contains(scope, w.Platform) {
			continue
		}
		// keep the target's copy, if any: the source still has it
		synced[makeTarget(w.Platform, "global", "", w.Name).key(w.Name)] = true
		pl.plan.Skipped = append(pl.plan.Skipped, fmt.Sprintf("MCP server %s (%s): %s", w.Name, w.Platform, w.Reason))
	}
	for _, item := range m.Items {
		if item.Kind != "mcp" || !contains(scope, item.Platform) {
			continue
		}
		target := makeTarget(item.Platform, "global", "", item.Name)
		synced[target.key(item.Name)] = true
		pl.planMcp(item, target, scope, data)
	}
	pl.planChoices(m, data)
	if pl.mode != modeOverwrite {
		return
	}
	for _, e := range data.Installs {
		if e.kind() != "mcp" || e.Scope != "global" || !contains(scope, e.Platform) || synced[e.key()] {
			continue
		}
		e := e
		target := makeTarget(e.Platform, "global", "", e.Name)
		if e.ConfigPath != "" && jsonHasComments(e.ConfigPath) && !pl.force {
			pl.conflict("MCP server %s (%s): %s contains comments, which aitools would drop (use --force)", e.Name, e.Platform, displayLink(e.ConfigPath))
			continue
		}
		pl.plan.Removals = append(pl.plan.Removals, fmt.Sprintf("MCP server %s (%s)", e.Name, e.Platform))
		pl.plan.removeOp = append(pl.plan.removeOp, func() {
			skip := map[entryKey]bool{target.key(e.Name): true}
			if e.ConfigPath != "" {
				removeServer(e.ConfigPath, e.Name)
			}
			if e.BinaryPath != "" && copiedToHomeBin(e.BinaryPath) && present(e.BinaryPath) && !binaryStillNeeded(data, e.BinaryPath, skip) {
				trashPath(e.BinaryPath)
				dropStash(e.Name)
			}
			if e.ServerDir != "" && isInside(resolve(e.ServerDir), resolve(filepath.Join(dataRoot(), "aitools", "mcp"))) &&
				present(e.ServerDir) && !serverDirStillNeeded(data, e.ServerDir, skip) {
				trashPath(e.ServerDir)
			}
			dropInstall(data, e.Name, target, "mcp")
			saveState(data)
		})
	}
}

func isRemoteSource(s string) (remote bool) {
	attempt(func() { remote = parseSource(s).Kind == "remote" })
	return remote
}

// planChoices copies the source's binary choices for the synced servers, so
// an update on this host does not ask again.
func (pl *planner) planChoices(m *bundleManifest, data *stateData) {
	saved := loadConfig().Binaries
	for _, c := range m.Choices {
		c := c
		system, ok := parseSystem(c.System)
		if !ok || system != c.System || !mcpNameRe.MatchString(c.Name) || !cleanRel(c.Path, false) ||
			!isRemoteSource(c.Repo) {
			pl.conflict("MCP server %q: invalid binary choice in the bundle", c.Name)
			continue
		}
		key := c.Repo + "#" + c.Name
		if saved[key][c.System] == c.Path {
			continue
		}
		if pl.mode == modeUpdate {
			managed := false
			for _, e := range data.Installs {
				managed = managed || e.kind() == "mcp" && e.Scope == "global" && e.Name == c.Name
			}
			if !managed {
				continue
			}
		}
		pl.plan.Changes = append(pl.plan.Changes, fmt.Sprintf("save the binary choice for MCP server %s on %s", c.Name, c.System))
		pl.plan.ops = append(pl.plan.ops, func() { saveChoice(key, c.System, c.Path) })
	}
}

func (pl *planner) planMcp(item bundleItem, target Target, scope []string, data *stateData) {
	label := fmt.Sprintf("MCP server %s (%s)", item.Name, item.Platform)
	rec := findEntry(data.Installs, target.key(item.Name), "mcp")
	where := places{"mcp", "global", ""}
	config := where.current(data, item.Name, item.Platform)
	old := data.cursorCopiesOf("mcp", target.key(item.Name))
	if rec != nil && !where.settled(item.Platform, config) {
		old = append(old, config)
		config = where.best(item.Platform, scope)
	}
	if pl.mode == modeUpdate && rec == nil {
		pl.plan.Skipped = append(pl.plan.Skipped, label+": not installed here")
		return
	}
	if jsonHasComments(config) && !pl.force {
		pl.conflict("%s: %s contains comments, which aitools would drop (use --force)", label, displayLink(config))
		return
	}
	if rec == nil && len(old) == 0 && configHasServer(config, item.Name) && !pl.force {
		pl.conflict("%s: %s already has an entry not installed by aitools (use --force to replace it)", label, displayLink(config))
		return
	}
	var binFile *bundleFile
	var payloadFiles, stashFiles []bundleFile
	for i := range item.Files {
		switch item.Files[i].Root {
		case rootBinary:
			binFile = &item.Files[i]
		case rootServer:
			payloadFiles = append(payloadFiles, item.Files[i])
		case rootStash:
			f := item.Files[i]
			if strings.Contains(f.Rel, "/") || !runtimeSuffixRe.MatchString(strings.TrimPrefix(f.Rel, item.Name)) || !strings.HasPrefix(f.Rel, item.Name) {
				pl.conflict("%s: unexpected binary name %q", label, f.Rel)
				return
			}
			stashFiles = append(stashFiles, f)
		default:
			pl.conflict("%s: unexpected file root %q", label, item.Files[i].Root)
			return
		}
	}
	differs := rec == nil || len(old) > 0
	mapping := map[string]string{}
	dest := ""
	if binFile != nil {
		dest = filepath.Join(binaryDir(), item.Name)
		mapping["BINARY"] = dest
		switch {
		case isSymlink(dest) || isDir(dest):
			pl.conflict("%s: %s is a symlink or directory", label, displayLink(dest))
			return
		case exists(dest) && !binaryRecorded(data, dest) && !hasContent(dest, binFile.SHA256) && !pl.force:
			pl.conflict("%s: %s exists and was not installed by aitools (use --force to replace it)", label, displayLink(dest))
			return
		}
		if !hasContent(dest, binFile.SHA256) || !isExecutable(dest) {
			differs = true
		}
		pl.claim(dest, binFile.SHA256)
	}
	payload := ""
	payloadForeign := false
	var stale []string
	if len(payloadFiles) > 0 {
		payload = serverDir(item.Name)
		mapping["SERVER_DIR"] = payload
		if isSymlink(payload) {
			pl.conflict("%s: %s is a symlink", label, displayLink(payload))
			return
		}
		if isDir(payload) && !serverDirRecorded(data, payload) {
			if !pl.force {
				pl.conflict("%s: %s exists and was not installed by aitools (use --force to replace it)", label, displayLink(payload))
				return
			}
			payloadForeign = true
			differs = true
		}
		keep := map[string]bool{}
		for _, f := range payloadFiles {
			keep[f.Rel] = true
			p := filepath.Join(payload, filepath.FromSlash(f.Rel))
			pl.claim(p, f.SHA256)
			if !hasContent(p, f.SHA256) {
				differs = true
			}
		}
		if !payloadForeign {
			stale = staleFiles(payload, keep)
			if len(stale) > 0 {
				differs = true
			}
		}
	}
	stashKeep := map[string]bool{}
	for _, f := range stashFiles {
		stashKeep[f.Rel] = true
		if !hasContent(filepath.Join(binaryStashDir(item.Name), f.Rel), f.SHA256) {
			differs = true
		}
	}
	settings := replacePlaceholders(deepCopy(item.Settings), mapping).(map[string]any)
	if !differs {
		current := map[string]any(nil)
		if exists(config) {
			current = readServerSettings(config, item.Name)
		}
		differs = !reflect.DeepEqual(normalizedJSON(current), normalizedJSON(settings))
	}
	if !differs {
		pl.plan.Current++
		if rec.Source != item.Source {
			pl.plan.ops = append(pl.plan.ops, func() {
				if r := findEntry(data.Installs, target.key(item.Name), "mcp"); r != nil {
					r.Source = item.Source
					saveState(data)
				}
			})
		}
		return
	}
	verb := "update"
	if rec == nil {
		verb = "install"
	} else {
		pl.plan.restart = append(pl.plan.restart, item.Name)
	}
	pl.plan.Changes = append(pl.plan.Changes, verb+" "+label)
	pl.plan.ops = append(pl.plan.ops, func() {
		if binFile != nil && !hasContent(dest, binFile.SHA256) {
			copyFile(binFile.src, dest)
		}
		if binFile != nil {
			makeExecutable(dest)
		}
		if payload != "" {
			if payloadForeign && present(payload) && !serverDirRecorded(data, payload) {
				trashPath(payload)
			}
			for _, s := range stale {
				if present(s) {
					trashPath(s)
				}
			}
			for _, f := range payloadFiles {
				p := filepath.Join(payload, filepath.FromSlash(f.Rel))
				if hasContent(p, f.SHA256) {
					continue
				}
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					die("cannot create %s: %v", displayLink(filepath.Dir(p)), err)
				}
				copyFile(f.src, p)
			}
		}
		if len(stashFiles) > 0 {
			dir := binaryStashDir(item.Name)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				die("cannot create %s: %v", displayLink(dir), err)
			}
			if entries, err := os.ReadDir(dir); err == nil {
				for _, e := range entries {
					if !stashKeep[e.Name()] {
						os.RemoveAll(filepath.Join(dir, e.Name()))
					}
				}
			}
			for _, f := range stashFiles {
				p := filepath.Join(dir, f.Rel)
				if !hasContent(p, f.SHA256) {
					copyFile(f.src, p)
				}
				makeExecutable(p)
			}
		}
		writeServer(target.Platform, config, item.Name, settings)
		dropInstall(data, item.Name, target, "mcp")
		data.Installs = append(data.Installs, installEntry{
			Kind: "mcp", Name: item.Name, Platform: target.Platform, Scope: "global",
			ConfigPath: resolve(config), BinaryPath: resolveOrEmpty(dest), ServerDir: payload, Source: item.Source,
		})
		saveState(data)
		where.retire(data, item.Name, item.Platform, old, platformOrder, []string{item.Platform}, false)
	})
}

// --- rules ---------------------------------------------------------------------------

// symlinkBetween reports whether p or any directory between base and p is a
// symlink.
func symlinkBetween(base, p string) bool {
	for cur := p; ; cur = filepath.Dir(cur) {
		if isSymlink(cur) {
			return true
		}
		if cur == base || filepath.Dir(cur) == cur || !isInside(cur, base) {
			return false
		}
	}
}

func (pl *planner) planRules(m *bundleManifest, scope []string) {
	rs := loadRules()
	source := m.CreatedBy.Host
	synced := map[string]bool{}
	for _, item := range m.Items {
		if item.Kind != "rule" || !contains(scope, item.Platform) {
			continue
		}
		a, ok := findRuleArtifact(item.Platform, item.Name)
		if !ok {
			pl.plan.Skipped = append(pl.plan.Skipped, fmt.Sprintf("global rules %s: unknown to this aitools version", item.Name))
			continue
		}
		if a.Tree {
			if isSymlink(a.Path) {
				pl.plan.Skipped = append(pl.plan.Skipped, fmt.Sprintf("global rules %s: is a symlink here", displayLink(a.Path)))
				continue
			}
			if present(a.Path) && !isDir(a.Path) {
				pl.conflict("global rules %s: exists and is not a directory", displayLink(a.Path))
				continue
			}
		}
		for _, f := range item.Files {
			dest := a.Path
			if a.Tree {
				if f.Rel == "" {
					pl.conflict("global rules %s: bad bundle entry", item.Name)
					continue
				}
				dest = filepath.Join(a.Path, filepath.FromSlash(f.Rel))
			} else if f.Rel != "" {
				pl.conflict("global rules %s: bad bundle entry", item.Name)
				continue
			}
			synced[dest] = true
			pl.planRuleFile(rs, item.Platform, a, dest, f, source)
		}
	}
	if pl.mode != modeOverwrite {
		return
	}
	for _, r := range rs.Rules {
		r := r
		if !contains(scope, r.Platform) || synced[r.Path] {
			continue
		}
		if isSymlink(r.Path) {
			pl.plan.Skipped = append(pl.plan.Skipped, fmt.Sprintf("global rules %s: is a symlink here; not removed", displayLink(r.Path)))
			continue
		}
		pl.plan.Removals = append(pl.plan.Removals, "global rules "+displayLink(r.Path))
		pl.plan.removeOp = append(pl.plan.removeOp, func() {
			if present(r.Path) {
				trashPath(r.Path)
			}
			rs.drop(r.Path)
			saveRules(rs)
		})
	}
}

func (pl *planner) planRuleFile(rs *rulesState, platform string, a ruleArtifact, dest string, f bundleFile, source string) {
	label := "global rules " + displayLink(dest)
	base := a.Path
	if !a.Tree {
		base = filepath.Dir(a.Path)
	}
	if symlinkBetween(base, dest) {
		pl.plan.Skipped = append(pl.plan.Skipped, label+": is a symlink here")
		return
	}
	if !pl.claim(dest, f.SHA256) {
		return
	}
	rec := rs.find(dest)
	if pl.mode == modeUpdate && rec == nil {
		pl.plan.Skipped = append(pl.plan.Skipped, label+": not managed by aitools here")
		return
	}
	if isDir(dest) {
		pl.conflict("%s: is a directory", label)
		return
	}
	record := ruleRecord{Platform: platform, Artifact: a.ID, Path: dest, SHA256: f.SHA256, SourceHost: source}
	if hasContent(dest, f.SHA256) {
		if rec == nil || *rec != record {
			// identical content: recording it changes no file
			pl.plan.ops = append(pl.plan.ops, func() { rs.set(record); saveRules(rs) })
		}
		pl.plan.Current++
		return
	}
	verb := "update"
	if present(dest) && rec == nil {
		if !pl.force {
			pl.conflict("%s: exists and was not synced by aitools (use --force to replace it)", label)
			return
		}
		verb = "replace foreign"
	} else if !present(dest) {
		verb = "install"
	} else if rec != nil && !hasContent(dest, rec.SHA256) {
		verb = "update (edited here since the last sync; the edit is kept in the trash)"
	}
	pl.plan.Changes = append(pl.plan.Changes, verb+" "+label)
	pl.plan.ops = append(pl.plan.ops, func() {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			die("cannot create %s: %v", displayLink(filepath.Dir(dest)), err)
		}
		saveVersion(dest)
		copyFile(f.src, dest)
		rs.set(record)
		saveRules(rs)
	})
}
