package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// retiredTool is an installed tool that the repository it came from no longer
// offers, because it was removed or renamed there.
type retiredTool struct {
	kind, name, source string
	platforms          []string
}

// retiredTools lists the retired tools among the installs that `update` covers.
// A tool counts only when every repository it was installed from could be read,
// and no other repository in cat offers it.
func retiredTools(args *cliArgs, cat *catalog, data *stateData) []retiredTool {
	scopes := selectedScopes(args, "global")
	platforms := selectedPlatforms(args.platforms)
	project := ""
	if contains(scopes, "local") {
		project = projectDir(args)
	}
	only := ""
	if args.repo != "" {
		only = parseSource(args.repo).URL
	}
	var found []*retiredTool
	offered := map[string]bool{} // or not known to be retired
	for i := range data.Installs {
		e := &data.Installs[i]
		name, kind := e.toolName(), e.kind()
		if !contains(scopes, e.Scope) || e.Scope == "local" && e.Project != project ||
			platforms != nil && !contains(platforms, e.Platform) || len(args.names) > 0 && !namesTool(args.names, name) {
			continue
		}
		id := kind + " " + name
		from := catalogs[e.Source]
		if from == nil || only != "" && e.Source != only || offers(from, kind, name) || offers(cat, kind, name) ||
			kind == "skill" && hasBrokenSkill(from.root, name) {
			offered[id] = true
			continue
		}
		known := false
		for _, r := range found {
			if r.kind == kind && r.name == name {
				r.platforms = uniqueStrings(append(r.platforms, e.Platform))
				known = true
			}
		}
		if !known {
			found = append(found, &retiredTool{kind, name, e.Source, []string{e.Platform}})
		}
	}
	var out []retiredTool
	for _, r := range found {
		if !offered[r.kind+" "+r.name] {
			out = append(out, *r)
		}
	}
	return out
}

// namesTool reports whether a tool is among the names given by the user.
func namesTool(names []string, tool string) bool {
	for _, name := range names {
		if name == tool || skillDirName(name) == tool {
			return true
		}
	}
	return false
}

func offers(cat *catalog, kind, name string) bool {
	if kind == "mcp" {
		_, ok := findMcp(cat, name)
		return ok
	}
	_, ok := findSkill(cat, name)
	return ok
}

// hasBrokenSkill reports whether the repository still has a skill in a folder
// of this name, which was skipped because its frontmatter is incomplete.
func hasBrokenSkill(root, name string) bool {
	broken := false
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if containerSkip[d.Name()] {
			return filepath.SkipDir
		}
		if d.Name() == name {
			if md := findSkillMD(p); md != "" {
				fields := parseFrontmatter(md).fields
				broken = broken || fields["name"] == "" || fields["description"] == ""
			}
		}
		return nil
	})
	return broken
}

// offerRemoval lists the retired tools and removes them if the user agrees.
func offerRemoval(retired []retiredTool, args *cliArgs, cat *catalog, data *stateData) {
	if len(retired) == 0 {
		return
	}
	var all, skills, mcps []string
	fmt.Println("no longer in the repository they were installed from:")
	for _, r := range retired {
		label := r.name
		if r.kind == "mcp" {
			label += " (mcp)"
			mcps = append(mcps, r.name)
		} else {
			skills = append(skills, r.name)
		}
		all = append(all, r.name)
		source := r.source
		if strings.HasPrefix(source, "/") {
			source = display(source)
		}
		fmt.Printf("  %s  %s  %s\n", label, strings.Join(r.platforms, ", "), source)
	}
	remove := args.yes
	if !remove && !args.dryRun && isTTY(os.Stdin) {
		fmt.Print("Uninstall them? [y/N] ")
		remove = strings.EqualFold(strings.TrimSpace(readLine(bufio.NewReader(os.Stdin))), "y")
	}
	if !remove {
		options := ""
		if args.scopeGlobal && args.local {
			options += " --global"
		}
		if args.local {
			options += " --local"
		}
		if args.directory != "" {
			options += " -C " + args.directory
		}
		for _, p := range args.platforms {
			options += " -p " + p
		}
		fmt.Printf("They may have been renamed. To remove them: aitools uninstall %s%s\n", strings.Join(uniqueStrings(all), " "), options)
		return
	}
	if len(skills) > 0 {
		skillCmdUninstall(args.with(skills, false), cat, skills, data, true)
	}
	if len(mcps) > 0 {
		mcpCmdUninstall(args.with(mcps, false), cat, mcps, data, true)
	}
}
