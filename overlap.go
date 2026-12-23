package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// Agents load tools from each other's folders, so a tool installed for one
// agent can reach others, and removing it can take it away from them. This
// file holds the map of who reads what, and uses it to pick install locations
// that few other agents read, to say which other agents get a tool, and to
// keep a tool for the agents an uninstall was not meant for.
//
// A "place" is a skills folder or an MCP config file.

// places is the map for one kind of tool in one scope.
type places struct {
	kind    string // skill or mcp
	scope   string
	project string
}

// base is the directory the agents' own directories are in.
func (pl places) base() string {
	if pl.scope == "local" {
		return pl.project
	}
	return homeDir()
}

// homes lists where aitools can put a tool for an agent, the standard place
// first. It is the agent's own place: aitools never uses another agent's.
func (pl places) homes(platform string) []string {
	if pl.kind == "mcp" {
		if platform == "grok" {
			dir := grokHome()
			if pl.scope == "local" {
				dir = filepath.Join(pl.project, ".grok")
			}
			return grokMcpConfigs(dir, pl.base())
		}
		return []string{mcpConfigPath(platform, pl.scope, pl.project)}
	}
	standard, _ := platformPaths(platform, pl.scope, pl.project)
	if platform == "codex" && pl.scope == "local" {
		// Codex documents .agents/skills, which every agent but Claude Code
		// reads. It reads .codex/skills too, and fewer others do.
		return []string{standard, filepath.Join(pl.project, ".codex", "skills")}
	}
	return []string{standard}
}

// readers lists the places each part of an agent reads. Only Grok Build has
// two parts, its terminal agent and its desktop app, which read different
// places; an agent has a tool when all of its parts do.
//
// The lists come from running each agent with a marker tool in every candidate
// place (Codex 0.177, Claude Code 2.1, Devin 3000.16, Grok Build 1.0 and 2.0;
// for MCP servers also Antigravity 1.5 and the Cursor CLI). Antigravity's skills
// come from its documentation, and the desktop app's from the code of Cursor
// 3.31 and its CLI. Places aitools does not install to are left out, except
// the shared .agents/skills and Cursor's former skills folder.
func (pl places) readers(platform string) [][]string {
	b := pl.base()
	in := func(parts ...string) string { return filepath.Join(append([]string{b}, parts...)...) }
	homes := pl.homes(platform)
	if pl.kind == "mcp" {
		claude, cursor := in(".claude.json"), in(".cursor", "mcp.json")
		if pl.scope == "local" {
			claude = in(".mcp.json")
		}
		switch platform {
		case "devin":
			reads := homes
			if devinImports("claude", pl) {
				reads = append(reads, claude)
			}
			if devinImports("cursor", pl) {
				reads = append(reads, cursor)
			}
			return [][]string{reads}
		case "grok":
			own := mcpOwnGrokConfig(pl)
			terminal := []string{own}
			if grokImports("claude", "mcps") {
				terminal = append(terminal, claude)
			}
			if grokImports("cursor", "mcps") {
				terminal = append(terminal, cursor)
			}
			return grokParts(terminal, []string{cursor})
		}
		return [][]string{homes}
	}
	agents, claude, cursor, codex := in(".agents", "skills"), in(".claude", "skills"), in(".cursor", "skills"), in(".codex", "skills")
	switch platform {
	case "codex":
		return [][]string{append(homes, agents)}
	case "agy":
		return [][]string{append(homes, agents)}
	case "devin":
		reads := append(homes, agents)
		for _, from := range []struct{ name, dir string }{{"claude", claude}, {"cursor", cursor}, {"codex", codex}} {
			if devinImports(from.name, pl) {
				reads = append(reads, from.dir)
			}
		}
		return [][]string{reads}
	case "grok":
		terminal := append(homes, agents)
		if grokImports("claude", "skills") {
			terminal = append(terminal, claude)
		}
		if grokImports("cursor", "skills") {
			terminal = append(terminal, cursor)
		}
		return grokParts(terminal, []string{cursor, agents, claude, codex, in(".grok", "skills")})
	}
	return [][]string{homes}
}

func mcpOwnGrokConfig(pl places) string {
	if pl.scope == "local" {
		return filepath.Join(pl.project, ".grok", "config.toml")
	}
	return filepath.Join(grokHome(), "config.toml")
}

func grokParts(terminal, desktop []string) [][]string {
	switch {
	case !grokDesktop():
		return [][]string{terminal}
	case !grokTerminal():
		return [][]string{desktop}
	}
	return [][]string{terminal, desktop}
}

// devinImports reports whether Devin loads another agent's skills and MCP
// servers: the read_config_from setting, on unless it is turned off.
func devinImports(from string, pl places) bool {
	files := []string{filepath.Join(homeDir(), ".config", "devin", "config.json")}
	if pl.scope == "local" {
		files = append(files, filepath.Join(pl.project, ".devin", "config.json"))
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		clean, _ := stripJSONC(string(raw))
		var cfg struct {
			Read map[string]any `json:"read_config_from"`
		}
		if json.Unmarshal([]byte(clean), &cfg) == nil && cfg.Read[from] == false {
			return false
		}
	}
	return true
}

// grokImports reports whether Grok Build's terminal agent loads another
// agent's tools: the [compat.<agent>] settings, on unless they are turned off.
func grokImports(from, what string) bool {
	switch strings.ToLower(os.Getenv("GROK_" + strings.ToUpper(from+"_"+what) + "_ENABLED")) {
	case "0", "false":
		return false
	case "1", "true":
		return true
	}
	raw, err := os.ReadFile(filepath.Join(grokHome(), "config.toml"))
	if err != nil {
		return true
	}
	var cfg struct {
		Compat map[string]map[string]any `toml:"compat"`
	}
	if _, err := toml.Decode(string(raw), &cfg); err != nil {
		return true
	}
	return cfg.Compat[from][what] != false
}

func samePlace(a, b string) bool { return resolve(a) == resolve(b) }

func hasPlace(list []string, place string) bool {
	for _, p := range list {
		if samePlace(p, place) {
			return true
		}
	}
	return false
}

// reads reports whether any part of the agent reads a place.
func (pl places) reads(platform, place string) bool {
	return pl.reach(platform, place) > 0
}

// reach counts the parts of an agent that read a place.
func (pl places) reach(platform, place string) int {
	n := 0
	for _, part := range pl.readers(platform) {
		if hasPlace(part, place) {
			n++
		}
	}
	return n
}

// others lists the installed agents that read a place, besides the given ones.
func (pl places) others(place string, besides []string) []string {
	var out []string
	for _, p := range installedAgents() {
		if !contains(besides, p) && pl.reads(p, place) {
			out = append(out, p)
		}
	}
	return out
}

// best picks where to install a tool for an agent: the home most of its parts
// read, and then the one the fewest agents outside chosen read.
func (pl places) best(platform string, chosen []string) string {
	best, reach, exposed := "", -1, 0
	for _, home := range pl.homes(platform) {
		r, e := pl.reach(platform, home), len(pl.others(home, append([]string{platform}, chosen...)))
		if r > reach || r == reach && e < exposed {
			best, reach, exposed = home, r, e
		}
	}
	return best
}

// settled reports whether an install can stay where it is: in one of the
// agent's homes, read by as many parts of the agent as any other.
func (pl places) settled(platform, place string) bool {
	homes := pl.homes(platform)
	if !hasPlace(homes, place) {
		return false
	}
	for _, home := range homes {
		if pl.reach(platform, home) > pl.reach(platform, place) {
			return false
		}
	}
	return true
}

// choose picks the place of a tool for each of the platforms it is being
// installed for. Installs stay where they are, unless an agent would then find
// the tool twice.
func (pl places) choose(data *stateData, name string, platforms []string) map[string]string {
	chosen := map[string]string{}
	for _, p := range platforms {
		if homes := pl.homes(p); len(homes) == 1 {
			chosen[p] = homes[0]
		}
	}
	for _, p := range platforms {
		if chosen[p] != "" {
			continue
		}
		for _, home := range pl.homes(p) {
			for _, taken := range chosen {
				if samePlace(home, taken) {
					chosen[p] = home
				}
			}
		}
		if chosen[p] != "" {
			continue
		}
		if e := pl.entry(data, name, p); e != nil && pl.settled(p, e.place()) {
			chosen[p] = pl.named(p, e.place())
			continue
		}
		chosen[p] = pl.best(p, platforms)
	}
	return chosen
}

// named returns a recorded place, which has its symbolic links resolved, the
// way the map writes it.
func (pl places) named(platform, place string) string {
	for _, part := range pl.readers(platform) {
		for _, p := range part {
			if samePlace(p, place) {
				return p
			}
		}
	}
	for _, p := range pl.homes(platform) {
		if samePlace(p, place) {
			return p
		}
	}
	return place
}

func (pl places) key(name, platform string) entryKey {
	project := ""
	if pl.scope == "local" {
		project = resolve(pl.project)
	}
	return entryKey{name, platform, pl.scope, project}
}

func (pl places) entry(data *stateData, name, platform string) *installEntry {
	return findEntry(data.Installs, pl.key(name, platform), pl.kind)
}

// current is where a tool is for an agent: the recorded place, or the
// standard one when there is no record.
func (pl places) current(data *stateData, name, platform string) string {
	if e := pl.entry(data, name, platform); e != nil && e.place() != "" && e.place() != "." {
		place := pl.named(platform, e.place())
		if pl.reads(platform, place) || hasPlace(pl.homes(platform), place) {
			return place
		}
	}
	return pl.homes(platform)[0]
}

// installedTarget is makeTarget for a skill that may be recorded elsewhere
// than in the agent's standard folder.
func installedTarget(data *stateData, platform, scope, project, name string) Target {
	t := makeTarget(platform, scope, project, name)
	return t.at(places{"skill", scope, project}.current(data, name, platform))
}

// holds reports whether a place has a tool, installed by aitools or not.
func (pl places) holds(place, name string) (found bool) {
	if pl.kind == "mcp" {
		// another agent's broken config must not stop this command
		attempt(func() { found = configHasServer(place, name) })
		return found
	}
	return isFile(filepath.Join(place, name, "SKILL.md"))
}

// --- keeping a tool for other agents ------------------------------------------

// move copies a tool to another place for an agent that would lose it.
type move struct {
	platform, from, to string
	recorded           bool // the agent has its own record of the tool, at from
}

// removal is what removing a tool from some places means for the agents.
type removal struct {
	places
	name  string
	moves []move
	// lost are agents the removal takes the tool from, and the place they
	// loaded it from.
	lost []move
	// still are agents that keep finding a tool uninstalled for them, and where.
	still []move
	// gone are the places the tool is removed from.
	gone    []string
	leaving []string
	listed  []string // places whose removal is already reported per record
}

// planRemoval works out what happens when a tool is removed from the gone
// places, for the agents in leaving, who should no longer find it, and for the
// rest, who should. supported lists the agents the tool is for.
func (pl places) planRemoval(data *stateData, name string, gone, leaving, supported []string) *removal {
	r := &removal{places: pl, name: name, leaving: leaving}
	var staying []string
	for _, p := range installedAgents() {
		if !contains(leaving, p) && (supported == nil || contains(supported, p)) {
			staying = append(staying, p)
		}
	}
	holding := []string{}
	consider := func(place string) {
		if !hasPlace(holding, place) && pl.holds(place, name) {
			holding = append(holding, place)
		}
	}
	for _, place := range gone {
		consider(place)
	}
	for _, p := range append(append([]string{}, leaving...), staying...) {
		for _, part := range pl.readers(p) {
			for _, place := range part {
				consider(place)
			}
		}
	}
	readByLeaving := func(place string) bool {
		for _, p := range leaving {
			if pl.reads(p, place) {
				return true
			}
		}
		return false
	}

	// Other agents' installs in a place that is going, or that a leaving agent
	// also reads, can move to a place it does not read. They only do when that
	// hides the tool from the leaving agents for good.
	effective := true
	var moves []move
	var shared []string
	for _, place := range holding {
		going := hasPlace(gone, place)
		if !going && !readByLeaving(place) {
			continue
		}
		owned := false
		for _, p := range staying {
			e := pl.entry(data, name, p)
			if e == nil || !samePlace(e.place(), place) {
				continue
			}
			owned = true
			if going {
				shared = append(shared, place)
			}
			if to := pl.refuge(p, name, place, leaving); to != "" && len(leaving) > 0 {
				moves = append(moves, move{p, place, to, true})
			} else {
				effective = false
			}
		}
		if !owned && !going {
			effective = false
		}
	}
	for _, place := range gone {
		if effective || !hasPlace(shared, place) {
			r.gone = append(r.gone, place)
		}
	}
	if effective {
		r.moves = moves
		for _, m := range moves {
			if !hasPlace(r.gone, m.from) {
				r.gone = append(r.gone, m.from)
			}
		}
	}

	after := []string{}
	for _, place := range holding {
		if !hasPlace(r.gone, place) {
			after = append(after, place)
		}
	}
	for _, m := range r.moves {
		after = append(after, m.to)
	}
	for _, p := range staying {
		from, lostParts := "", [][]string{}
		for _, part := range pl.readers(p) {
			had, has := "", false
			for _, place := range part {
				if had == "" && hasPlace(holding, place) {
					had = place
				}
				has = has || hasPlace(after, place)
			}
			if had != "" && !has {
				from = had
				lostParts = append(lostParts, part)
			}
		}
		if len(lostParts) == 0 {
			continue
		}
		to := ""
		for _, home := range pl.homes(p) {
			covers := true
			for _, part := range lostParts {
				covers = covers && hasPlace(part, home)
			}
			if to == "" && covers && !readByLeaving(home) && pl.free(home, name) {
				to = home
			}
		}
		if to == "" {
			r.lost = append(r.lost, move{platform: p, from: from})
			continue
		}
		r.moves = append(r.moves, move{platform: p, from: from, to: to})
		after = append(after, to)
	}
	for _, p := range leaving {
		for _, place := range after {
			if agentInstalled(p) && pl.reads(p, place) {
				r.still = append(r.still, move{platform: p, from: place})
				break
			}
		}
	}
	return r
}

// refuge is another home for an agent's install, which the leaving agents do
// not read and the agent itself reads as well as the present one.
func (pl places) refuge(platform, name, from string, leaving []string) string {
	for _, home := range pl.homes(platform) {
		if samePlace(home, from) || pl.reach(platform, home) < pl.reach(platform, from) || !pl.free(home, name) {
			continue
		}
		hidden := true
		for _, p := range leaving {
			hidden = hidden && !pl.reads(p, home)
		}
		if hidden {
			return home
		}
	}
	return ""
}

// free reports whether a tool can be added to a place.
func (pl places) free(place, name string) bool {
	if pl.kind == "mcp" {
		ok := false
		attempt(func() {
			ok = !configHasServer(place, name) && (rewriteCommented || !strings.HasSuffix(place, ".json") || !jsonHasComments(place))
		})
		return ok
	}
	return !present(filepath.Join(place, name))
}

// keep copies the tool for the agents that would lose it and records the
// copies. A dry run updates only the records in memory, so that what follows
// is reported as it would happen.
func (r *removal) keep(data *stateData, dryRun bool) {
	for _, m := range r.moves {
		verb := "kept"
		if dryRun {
			verb = "would keep"
		}
		fmt.Printf("%s %s for %s (%s): copied from %s to %s\n", verb, r.name, m.platform, r.scope, display(m.from), display(m.to))
		source := installEntry{}
		for _, e := range append(append([]installEntry{}, data.Installs...), data.cursorCopies...) {
			if e.kind() == r.kind && e.toolName() == r.name && e.Scope == r.scope && samePlace(e.place(), m.from) {
				source = e
				break
			}
		}
		entry := installEntry{
			Kind: r.kind, Platform: m.platform, Scope: r.scope, Project: r.key(r.name, m.platform).project,
			Source: source.Source, Fingerprint: source.Fingerprint,
		}
		if own := r.entry(data, r.name, m.platform); own != nil && m.recorded {
			entry = *own
		}
		if r.kind == "mcp" {
			entry.Name, entry.ConfigPath = r.name, resolve(m.to)
			entry.BinaryPath, entry.ServerDir = source.BinaryPath, source.ServerDir
			if !dryRun {
				writeServer(m.platform, m.to, r.name, readServerSettings(m.from, r.name))
			}
		} else {
			from, to := filepath.Join(m.from, r.name), filepath.Join(m.to, r.name)
			entry.Skill, entry.SkillDir = r.name, resolve(to)
			if !dryRun {
				if err := copyTree(from, to); err != nil {
					die("cannot copy %s to %s: %v", display(from), display(to), err)
				}
			}
		}
		dropInstall(data, r.name, Target{Platform: m.platform, Scope: r.scope, Project: r.project}, r.kind)
		data.Installs = append(data.Installs, entry)
		if !dryRun {
			saveState(data)
		}
	}
}

// clear removes the tool from the places it is leaving that no record needs.
func (r *removal) clear(data *stateData, dryRun bool) {
	verb := "remove"
	if dryRun {
		verb = "would remove"
	}
	for _, place := range r.gone {
		if dryRun && hasPlace(r.listed, place) {
			continue
		}
		if r.kind == "mcp" {
			if r.holds(place, r.name) && !r.recordedAt(data, place) {
				fmt.Printf("  %s %s %s\n", verb, display(place), r.name)
				if !dryRun {
					removeServer(place, r.name)
				}
			}
			continue
		}
		dir := filepath.Join(place, r.name)
		if isDir(dir) && !isSymlink(dir) && !r.recordedAt(data, place) {
			fmt.Printf("  %s %s\n", verb, display(dir))
			if !dryRun {
				trashPath(dir)
			}
		}
	}
}

func (r *removal) recordedAt(data *stateData, place string) bool {
	for i := range data.Installs {
		e := &data.Installs[i]
		if e.kind() == r.kind && e.toolName() == r.name && e.Scope == r.scope && samePlace(e.place(), place) {
			return true
		}
	}
	return false
}

// retire removes the copies a reinstall or an update leaves behind: the place
// the tool was in before, and copies made for Cursor. Agents that loaded the
// tool from there keep it. installed lists the agents this command has just
// installed it for, or would have in a dry run.
func (pl places) retire(data *stateData, name, platform string, old, supported, installed []string, dryRun bool) {
	key := pl.key(name, platform)
	gone := append(old, data.cursorCopiesOf(pl.kind, key)...)
	var left []string
	for _, place := range gone {
		if e := pl.entry(data, name, platform); e == nil || !samePlace(e.place(), place) {
			left = append(left, place)
		}
	}
	if len(left) == 0 {
		return
	}
	var extra []string
	for _, e := range data.cursorCopies {
		k := e.key()
		k.platform = platform
		if e.kind() == pl.kind && k == key && platform == "grok" {
			extra = append(extra, e.ExternalFiles...)
		}
	}
	var rest []string
	for _, p := range supported {
		if !contains(installed, p) {
			rest = append(rest, p)
		}
	}
	r := pl.planRemoval(data, name, left, nil, append(rest, ""))
	for _, l := range r.lost {
		warn("%s is no longer available to %s, which loaded it from %s", name, l.platform, display(l.from))
	}
	r.keep(data, dryRun)
	r.clear(data, dryRun)
	for _, file := range extra {
		if file := resolveAllowed(file, makeTarget(platform, pl.scope, pl.project, name), "cannot remove"); present(file) && !stillNeeded(data.Installs, file, nil) && !dryRun {
			trashPath(file)
		}
	}
	if !dryRun {
		data.dropCursorCopies(pl.kind, key)
		saveState(data)
	}
}

// confirmLosses asks before an uninstall takes tools from agents it was not
// meant for.
func confirmLosses(plans []*removal, args *cliArgs) {
	var lines []string
	for _, r := range plans {
		for _, l := range r.lost {
			lines = append(lines, fmt.Sprintf("uninstalling %s also removes it from %s, which loads it from %s", r.name, l.platform, display(l.from)))
		}
	}
	if len(lines) == 0 {
		return
	}
	for _, line := range lines {
		warn("%s", line)
	}
	if args.dryRun || args.yes {
		return
	}
	if !isTTY(os.Stdin) {
		die("nothing was uninstalled; rerun with --yes to accept this without a prompt")
	}
	fmt.Print("Uninstall anyway? [y/N] ")
	if answer := readLine(bufio.NewReader(os.Stdin)); !strings.EqualFold(strings.TrimSpace(answer), "y") {
		die("nothing was uninstalled")
	}
}

// --- telling the user ----------------------------------------------------------

func joinAnd(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
}

func are(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (pl places) tools() string {
	if pl.kind == "mcp" {
		return "MCP servers"
	}
	return "skills"
}

// spread collects which other agents tools also reach, so that many tools
// installed at once give one note.
type spread struct {
	notes []string
	names map[string][]string
}

func (s *spread) add(note, name string) {
	if s.names == nil {
		s.names = map[string][]string{}
	}
	if s.names[note] == nil {
		s.notes = append(s.notes, note)
	}
	if !contains(s.names[note], name) {
		s.names[note] = append(s.names[note], name)
	}
}

// installed notes the agents that also load a tool just installed for the
// chosen ones. Agents with their own install of the tool are left out.
func (s *spread) installed(pl places, data *stateData, name, place string, chosen []string) {
	var also []string
	for _, p := range pl.others(place, chosen) {
		if pl.entry(data, name, p) == nil {
			also = append(also, p)
		}
	}
	if len(also) > 0 {
		s.add(fmt.Sprintf("also available to %s, because %s from %s", joinAnd(also),
			are(len(also), "it also loads "+pl.tools(), "they also load "+pl.tools()), display(place)), name)
	}
}

// uninstalled notes the agents that still find a tool uninstalled for them.
func (s *spread) uninstalled(r *removal) {
	for _, l := range r.still {
		s.add(fmt.Sprintf("still available to %s, because it also loads %s from %s", l.platform, r.tools(), display(l.from)), r.name)
	}
}

func (s *spread) print() {
	for _, note := range s.notes {
		names := s.names[note]
		fmt.Printf("note: %s %s %s\n", joinAnd(names), are(len(names), "is", "are"), note)
	}
}

// elsewhere describes the tools an agent finds outside its own place, for
// `installed`. names are those already listed.
func (pl places) elsewhere(platform, location string, names []string, filter map[string]bool) []string {
	if !agentInstalled(platform) {
		return nil
	}
	var rows []string
	seen := append([]string{}, names...)
	done := []string{location}
	for _, part := range pl.readers(platform) {
		for _, place := range part {
			if hasPlace(done, place) {
				continue
			}
			done = append(done, place)
			var found []string
			if pl.kind == "skill" {
				found = scanSkillNames(place)
			} else {
				attempt(func() { found = serverNames(place) })
			}
			var more []string
			for _, name := range found {
				if !contains(seen, name) && (len(filter) == 0 || filter[name]) {
					more = append(more, name)
				}
			}
			if len(more) > 0 {
				seen = append(seen, more...)
				rows = append(rows, fmt.Sprintf("+ from %s: %s", display(place), strings.Join(more, ", ")))
			}
		}
	}
	return rows
}

// --- uninstalling --------------------------------------------------------------

// leavingTool is one tool and the agents it is being uninstalled for.
type leavingTool struct {
	places
	name                     string
	gone, leaving, supported []string
	listed                   []string
}

// addLeaving adds an install to the tools being uninstalled. Without named
// platforms, the tool goes away for every agent.
func addLeaving(tools []leavingTool, data *stateData, pl places, name, platform, place string, named, supported []string) []leavingTool {
	i := 0
	for ; i < len(tools); i++ {
		if tools[i].name == name && tools[i].scope == pl.scope && tools[i].project == pl.project {
			break
		}
	}
	if i == len(tools) {
		leaving := named
		if named == nil {
			leaving = platformOrder
		}
		tools = append(tools, leavingTool{places: pl, name: name, leaving: leaving, supported: supported})
	}
	t := &tools[i]
	t.listed = append(t.listed, place)
	t.gone = append(append(t.gone, place), data.cursorCopiesOf(pl.kind, pl.key(name, platform))...)
	return tools
}

func planRemovals(data *stateData, tools []leavingTool) []*removal {
	var out []*removal
	for _, t := range tools {
		r := t.planRemoval(data, t.name, t.gone, t.leaving, t.supported)
		r.listed = t.listed
		out = append(out, r)
	}
	return out
}

// finishRemovals removes what the uninstall of each record left: copies made
// for Cursor, and places other agents' installs moved out of.
func finishRemovals(data *stateData, removals []*removal, dryRun bool) {
	var still spread
	for _, r := range removals {
		r.clear(data, dryRun)
		if !dryRun && contains(r.leaving, "grok") {
			data.dropCursorCopies(r.kind, r.key(r.name, "grok"))
			saveState(data)
		}
		still.uninstalled(r)
	}
	still.print()
}

// explainAbsent says why an agent finds a tool that is not installed for it,
// and reports whether it does.
func (pl places) explainAbsent(data *stateData, name, platform string) bool {
	if !agentInstalled(platform) {
		return false
	}
	for _, part := range pl.readers(platform) {
		for _, place := range part {
			if !pl.holds(place, name) {
				continue
			}
			var owners []string
			for _, p := range platformOrder {
				if e := pl.entry(data, name, p); e != nil && samePlace(e.place(), place) {
					owners = append(owners, p)
				}
			}
			if len(owners) == 0 {
				return false
			}
			fmt.Printf("%s is not installed for %s (%s), which loads it from %s, where it is installed for %s\n",
				name, platform, pl.scope, display(place), joinAnd(owners))
			return true
		}
	}
	return false
}
