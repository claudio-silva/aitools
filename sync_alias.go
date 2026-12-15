package main

import (
	"fmt"
	"regexp"
	"strings"
)

// syncAlias is a host with the sync options to use for it, saved in
// config.json by --save-alias. It stays on this host: sync never copies it.
type syncAlias struct {
	Host       string   `json:"host"`
	Direction  string   `json:"direction"` // outbound or inbound
	Mode       string   `json:"mode"`
	Kinds      []string `json:"kinds,omitempty"`     // empty: all
	Platforms  []string `json:"platforms,omitempty"` // empty: all
	Bootstrap  bool     `json:"bootstrap,omitempty"`
	AutoUpdate bool     `json:"autoUpdate,omitempty"`
}

var aliasNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// String is the command line the alias stands for, without "aitools sync".
func (a syncAlias) String() string {
	parts := []string{a.Host, "--" + a.Direction, "--" + a.Mode}
	for _, kind := range a.Kinds {
		parts = append(parts, map[string]string{"skill": "--sync-skills", "mcp": "--sync-mcp", "rule": "--sync-rules"}[kind])
	}
	if len(a.Platforms) > 0 {
		parts = append(parts, "-p", strings.Join(a.Platforms, ","))
	}
	if a.Bootstrap {
		parts = append(parts, "--bootstrap")
	}
	if a.AutoUpdate {
		parts = append(parts, "--auto-update")
	}
	return strings.Join(parts, " ")
}

// expandAlias replaces an alias given as the host with what it stands for.
// Options on the command line win over the saved ones: a direction, a mode,
// kinds, or platforms given there replace the alias's.
func expandAlias(args *cliArgs) {
	if len(args.names) != 1 {
		return
	}
	name := args.names[0]
	alias, ok := loadConfig().SyncAliases[name]
	if !ok {
		bare := !args.outbound && !args.inbound && !args.overwrite && !args.merge && !args.updateMode
		if bare && aliasNameRe.MatchString(name) {
			die("no sync alias named %s (see aitools sync --list-alias); to sync with a host of that name, add a direction and a mode", name)
		}
		return
	}
	args.names = []string{alias.Host}
	if !args.outbound && !args.inbound {
		args.outbound, args.inbound = alias.Direction == "outbound", alias.Direction == "inbound"
	}
	if !args.overwrite && !args.merge && !args.updateMode {
		mode := syncMode(alias.Mode)
		args.overwrite, args.merge, args.updateMode = mode == modeOverwrite, mode == modeMerge, mode == modeUpdate
	}
	if !args.syncSkills && !args.syncMcp && !args.syncRules {
		args.syncSkills, args.syncMcp, args.syncRules =
			contains(alias.Kinds, "skill"), contains(alias.Kinds, "mcp"), contains(alias.Kinds, "rule")
	}
	if len(args.platforms) == 0 {
		args.platforms = alias.Platforms
	}
	args.bootstrap = args.bootstrap || alias.Bootstrap
	args.autoUpdate = args.autoUpdate || alias.AutoUpdate
}

// manageAliases handles --save-alias, --list-alias, and --delete-alias. It
// returns false when the command is a sync to run.
func manageAliases(args *cliArgs) bool {
	if !args.listAlias && args.saveAlias == nil && args.deleteAlias == nil {
		return false
	}
	if args.saveAlias != nil && !args.listAlias && args.deleteAlias == nil {
		saveSyncAlias(args, *args.saveAlias)
		return true
	}
	rest := *args
	rest.listAlias, rest.deleteAlias = false, nil
	if args.listAlias && args.deleteAlias != nil || len(args.names) > 0 || rest.syncFlagsUsed() ||
		len(args.platforms) > 0 || args.dryRun || args.force {
		die("--list-alias and --delete-alias are used on their own")
	}
	cfg := loadConfig()
	if args.listAlias {
		if len(cfg.SyncAliases) == 0 {
			fmt.Println("no sync aliases; save one with aitools sync <host> <options> --save-alias <name>")
			return true
		}
		width := 0
		for name := range cfg.SyncAliases {
			width = max(width, len(name))
		}
		for _, name := range sortedKeys(cfg.SyncAliases) {
			fmt.Printf("%-*s  %s\n", width, name, cfg.SyncAliases[name])
		}
		return true
	}
	name := *args.deleteAlias
	if _, ok := cfg.SyncAliases[name]; !ok {
		die("no sync alias named %s (see aitools sync --list-alias)", name)
	}
	delete(cfg.SyncAliases, name)
	saveConfig(cfg)
	fmt.Printf("deleted sync alias %s\n", name)
	return true
}

func saveSyncAlias(args *cliArgs, name string) {
	if !aliasNameRe.MatchString(name) {
		die("%q is not a valid alias: use letters, digits, dots, hyphens, and underscores", name)
	}
	// these decide about one run, so they are given each time
	if args.dryRun || args.force || args.yes {
		die("--dry-run, --force, and --yes are not saved in an alias; add them when you run aitools sync %s", name)
	}
	s := validateSync(args)
	alias := syncAlias{Host: s.endpoint.String(), Direction: "inbound", Mode: string(s.mode), Platforms: s.platforms,
		Bootstrap: s.bootstrap, AutoUpdate: s.update}
	if s.outbound {
		alias.Direction = "outbound"
	}
	if args.syncSkills || args.syncMcp || args.syncRules {
		alias.Kinds = s.kinds
	}
	cfg := loadConfig()
	verb := "saved"
	if _, ok := cfg.SyncAliases[name]; ok {
		verb = "replaced"
	}
	if cfg.SyncAliases == nil {
		cfg.SyncAliases = map[string]syncAlias{}
	}
	cfg.SyncAliases[name] = alias
	saveConfig(cfg)
	fmt.Printf("%s sync alias %s: %s\nrun it with: aitools sync %s\n", verb, name, alias, name)
}
