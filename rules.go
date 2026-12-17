package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The `rules` command points every agent at one central global rules file,
// through symbolic links or copies.

const defaultRulesFile = "~/AGENTS.md"

// primaryRules is the file each platform gets.
var primaryRules = map[string]string{
	"codex": "AGENTS.md", "claude-code": "CLAUDE.md", "devin": "AGENTS.md",
	"agy": "GEMINI.md", "grok": "AGENTS.md",
}

// ruleLink is the state of one agent's global rules file.
type ruleLink struct {
	platform string
	artifact ruleArtifact
	linked   bool // a symbolic link to the central file
	central  bool // the central file itself
	same     bool // a file with the central file's content
	managed  bool // unchanged since aitools wrote it
}

func rulesSHA(path string) string {
	sum, err := fileSHA256(path)
	if err != nil {
		die("cannot read %s: %v", displayLink(path), err)
	}
	return sum
}

// inspectRules finds the file to manage for a platform: one that already links
// to the central file, whichever of the names the agent accepts it has, or
// else the primary one, or else another that exists.
func inspectRules(platform, central string, rs *rulesState) ruleLink {
	var primary, other ruleArtifact
	target := resolve(central)
	for _, a := range ruleArtifacts(platform) {
		if a.Tree {
			continue
		}
		if a.ID == platform+":"+primaryRules[platform] {
			primary = a
		}
		if !exactNameExists(a.Path) {
			continue
		}
		to, _ := os.Readlink(a.Path) // names the central file even when that is missing
		if isSymlink(a.Path) && (resolve(a.Path) == target || to == central) && absPath(a.Path) != absPath(central) {
			return ruleLink{platform: platform, artifact: a, linked: true}
		}
		if absPath(a.Path) == absPath(central) || resolve(a.Path) == target {
			return ruleLink{platform: platform, artifact: a, central: true}
		}
		if other.ID == "" {
			other = a
		}
	}
	if !present(primary.Path) && other.ID != "" {
		primary = other
	}
	link := ruleLink{platform: platform, artifact: primary}
	if isFile(primary.Path) && !isSymlink(primary.Path) {
		sum := rulesSHA(primary.Path)
		link.same = isFile(central) && sum == rulesSHA(central)
		rec := rs.find(primary.Path)
		link.managed = rec != nil && rec.SHA256 == sum
	}
	return link
}

func (l ruleLink) describe() string {
	path := displayLink(l.artifact.Path)
	switch {
	case l.central:
		return path + "  (the central file)"
	case l.linked:
		return path + "  linked"
	case l.same:
		return path + "  copy, up to date"
	case l.managed:
		return path + "  copy, out of date"
	case isSymlink(l.artifact.Path):
		to, _ := os.Readlink(l.artifact.Path)
		return path + "  links to " + displayLink(to)
	case present(l.artifact.Path):
		return path + "  separate file"
	}
	return path + "  missing"
}

// rulesPlatforms selects the agents to manage: those named, or the installed
// ones. Grok also reads Claude Code's global rules, so unless named it is left
// out when Claude Code gets them, and would otherwise load them twice.
func rulesPlatforms(args *cliArgs) []string {
	named := selectedPlatforms(args.platforms)
	if named != nil {
		return named
	}
	var out []string
	for _, p := range installedAgents() {
		// Grok Build's desktop app reads a folder of rule files in its own
		// format, not one Markdown file; only its terminal agent does.
		if p != "grok" || grokTerminal() {
			out = append(out, p)
		}
	}
	return out
}

func cmdRules(args *cliArgs) {
	action, file := "", ""
	if len(args.names) > 0 {
		action = args.names[0]
	}
	if len(args.names) > 1 {
		file = args.names[1]
	}
	if !contains([]string{"", "link", "unlink", "copy"}, action) || len(args.names) > 2 || args.repo != "" ||
		action == "unlink" && file != "" {
		die("expected: aitools rules [link [file] | copy [file] | unlink]")
	}
	cfg := loadConfig()
	central := file
	if central == "" {
		central = cfg.RulesFile
	}
	if central == "" {
		central = defaultRulesFile
	}
	central = absPath(expandHome(central))
	if isDir(central) {
		die("%s is a directory; name the central rules file", displayLink(central))
	}
	platforms := rulesPlatforms(args)
	rs := loadRules()
	var links []ruleLink
	for _, p := range platforms {
		links = append(links, inspectRules(p, central, rs))
	}

	if action == "" {
		state := ""
		if !isFile(central) {
			state = "  (missing)"
		}
		fmt.Printf("central file  %s%s\n", displayLink(central), state)
		for _, l := range links {
			fmt.Printf("  %-12s %s\n", l.platform, l.describe())
		}
		return
	}
	if len(links) == 0 {
		die("no agent with a global rules file is installed; name one with --platform")
	}
	if args.dryRun {
		fmt.Println("dry-run: no files will be changed")
	}
	if action == "unlink" {
		unlinkRules(links, central, args.dryRun)
		return
	}

	if !isFile(central) {
		die("%s does not exist; create it, or name another file: aitools rules %s <file>", displayLink(central), action)
	}
	if args.platforms == nil && contains(platforms, "claude-code") {
		kept := links[:0]
		for _, l := range links {
			if l.platform == "grok" && !l.linked && !l.managed {
				fmt.Println("grok: skipped, because it also reads Claude Code's global rules (use -p grok to include it)")
				continue
			}
			kept = append(kept, l)
		}
		links = kept
	}
	// check everything before changing anything
	var conflicts []string
	for _, l := range links {
		ours := l.linked || l.central || l.same || l.managed
		if isDir(l.artifact.Path) {
			die("%s is a directory", displayLink(l.artifact.Path))
		}
		if !ours && present(l.artifact.Path) && !args.force {
			conflicts = append(conflicts, l.describe())
		}
	}
	if len(conflicts) > 0 {
		die("these files differ from %s:\n  %s\nMerge what you want to keep into the central file, then use --force to replace them. The replaced files are kept in the trash until the next run that changes something.",
			displayLink(central), strings.Join(conflicts, "\n  "))
	}
	if file != "" && !args.dryRun {
		cfg.RulesFile = central
		saveConfig(cfg)
	}
	for _, l := range links {
		path := l.artifact.Path
		shown := l.platform + "  " + displayLink(path)
		if l.central || action == "link" && l.linked || action == "copy" && l.same {
			fmt.Printf("%s  unchanged\n", shown)
			if l.same && !args.dryRun {
				rs.set(ruleRecord{Platform: l.platform, Artifact: l.artifact.ID, Path: path, SHA256: rulesSHA(path)})
				saveRules(rs)
			}
			continue
		}
		verb := map[string]string{"link": "linked to", "copy": "copied from"}[action]
		fmt.Printf("%s  %s %s\n", shown, verb, displayLink(central))
		if args.dryRun {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			die("cannot create %s: %v", displayLink(filepath.Dir(path)), err)
		}
		if present(path) {
			trashPath(path)
		}
		if action == "link" {
			if err := os.Symlink(central, path); err != nil {
				die("cannot link %s: %v", displayLink(path), err)
			}
			rs.drop(path)
		} else {
			copyFile(central, path)
			rs.set(ruleRecord{Platform: l.platform, Artifact: l.artifact.ID, Path: path, SHA256: rulesSHA(path)})
		}
		saveRules(rs)
	}
}

func unlinkRules(links []ruleLink, central string, dryRun bool) {
	removed := 0
	for _, l := range links {
		if !l.linked {
			continue
		}
		removed++
		fmt.Printf("%s  removed the link %s\n", l.platform, displayLink(l.artifact.Path))
		if !dryRun {
			if err := os.Remove(l.artifact.Path); err != nil {
				die("cannot remove %s: %v", displayLink(l.artifact.Path), err)
			}
		}
	}
	if removed == 0 {
		fmt.Printf("no agent's global rules file links to %s\n", displayLink(central))
		return
	}
	fmt.Println("these agents have no global rules now; 'aitools rules copy' gives each one a copy")
}
