package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// aitools sync copies managed skills, MCP servers, and rules files between
// this host and another one over ssh. Each side runs aitools: the source
// exports a bundle (sync-peer export), the target plans and applies it
// (sync-peer apply).

type syncArgs struct {
	endpoint  endpoint
	outbound  bool
	mode      syncMode
	kinds     []string
	platforms []string
	bootstrap bool
	update    bool // --auto-update
	dryRun    bool
	force     bool
	yes       bool
}

// syncFlagsUsed reports whether any sync-only option is set.
func (a *cliArgs) syncFlagsUsed() bool {
	return a.outbound || a.inbound || a.overwrite || a.merge || a.updateMode || a.bootstrap ||
		a.autoUpdate || a.syncSkills || a.syncMcp || a.syncRules || a.yes ||
		a.listAlias || a.saveAlias != nil || a.deleteAlias != nil
}

func validateSync(args *cliArgs) *syncArgs {
	if args.scopeGlobal || args.local || args.directory != "" || args.all || args.raw ||
		args.keys || args.remove || args.showVersion || args.chooseBinary || args.noVersionCheck {
		die("sync takes an endpoint, a direction, a mode, and --platform, --sync-*, --bootstrap, --auto-update, --dry-run, --force, --yes")
	}
	positional := args.names
	if args.repo != "" {
		positional = append([]string{args.repo}, positional...)
	}
	if len(positional) != 1 {
		die("sync needs exactly one remote host: aitools sync [user@]host[:port] ...")
	}
	s := &syncArgs{
		endpoint:  parseEndpoint(positional[0]),
		outbound:  args.outbound,
		platforms: selectedPlatforms(args.platforms),
		bootstrap: args.bootstrap,
		update:    args.autoUpdate,
		dryRun:    args.dryRun,
		force:     args.force,
		yes:       args.yes,
	}
	if args.outbound == args.inbound {
		die("choose one direction: --outbound (this host to the remote) or --inbound (the remote to this host)")
	}
	var modes []syncMode
	if args.overwrite {
		modes = append(modes, modeOverwrite)
	}
	if args.merge {
		modes = append(modes, modeMerge)
	}
	if args.updateMode {
		modes = append(modes, modeUpdate)
	}
	if len(modes) != 1 {
		die("choose one mode: --overwrite, --merge, or --update")
	}
	s.mode = modes[0]
	if args.syncSkills {
		s.kinds = append(s.kinds, "skill")
	}
	if args.syncMcp {
		s.kinds = append(s.kinds, "mcp")
	}
	if args.syncRules {
		s.kinds = append(s.kinds, "rule")
	}
	if len(s.kinds) == 0 {
		s.kinds = []string{"skill", "mcp", "rule"}
	}
	return s
}

func printSyncPlan(plan *syncPlan, where string) {
	fmt.Printf("plan for %s:\n", where)
	for _, line := range plan.Changes {
		fmt.Printf("  %s\n", line)
	}
	for _, line := range plan.Removals {
		fmt.Printf("  remove %s\n", line)
	}
	for _, line := range plan.Skipped {
		fmt.Printf("  skip %s\n", line)
	}
	if plan.Current > 0 {
		fmt.Printf("  %d item(s) already up to date\n", plan.Current)
	}
	if plan.empty() {
		fmt.Println("  nothing to change")
	}
}

// confirmRemovals asks before the removals overwrite mode implies.
func confirmRemovals(plan *syncPlan, yes bool) {
	if len(plan.Removals) == 0 || yes {
		return
	}
	if !isTTY(os.Stdin) {
		die("the plan removes %d item(s); rerun with --yes to accept removals without a prompt", len(plan.Removals))
	}
	fmt.Printf("Remove %d item(s) listed above? [y/N] ", len(plan.Removals))
	answer := readLine(bufio.NewReader(os.Stdin))
	if !strings.EqualFold(strings.TrimSpace(answer), "y") {
		die("nothing changed")
	}
}

func cmdSync(args *cliArgs) {
	expandAlias(args)
	if manageAliases(args) {
		return
	}
	s := validateSync(args)
	peer := connectPeer(s.endpoint, s.bootstrap, s.update, s.dryRun)
	if peer.UID == 0 {
		fmt.Printf("connected as root on %s\n", s.endpoint)
	}
	if s.outbound {
		syncOutbound(s, peer)
	} else {
		syncInbound(s, peer)
	}
}

func applyArgs(s *syncArgs) []string {
	args := []string{"apply", "--mode=" + string(s.mode)}
	if s.force {
		args = append(args, "--force")
	}
	return args
}

func syncOutbound(s *syncArgs, peer *helloInfo) {
	sel := syncSelection{
		Kinds: s.kinds, Platforms: s.platforms,
		Target: runtimeInfo{OS: peer.OS, Arch: peer.Arch, Agents: peer.Agents},
	}
	m := buildExport(sel)
	dir := privateTempDir()
	defer os.RemoveAll(dir)
	bundle := filepath.Join(dir, "bundle.tgz")
	f, err := os.OpenFile(bundle, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		die("cannot create the sync bundle: %v", err)
	}
	if err := writeBundle(f, m); err != nil {
		f.Close()
		die("cannot create the sync bundle: %v", err)
	}
	f.Close()
	send := func(extra ...string) []byte {
		in, err := os.Open(bundle)
		if err != nil {
			die("%v", err)
		}
		defer in.Close()
		var out bytes.Buffer
		if err := remoteRun(s.endpoint, peerScript(append(applyArgs(s), extra...)...), in, &out, false); err != nil {
			die("%v", err)
		}
		return out.Bytes()
	}
	var plan syncPlan
	if err := json.Unmarshal(send("--plan-only"), &plan); err != nil {
		die("unexpected plan from aitools on %s", s.endpoint)
	}
	printSyncPlan(&plan, s.endpoint.String())
	if s.dryRun {
		return
	}
	confirmRemovals(&plan, s.yes)
	os.Stdout.Write(send("--expect=" + plan.Digest))
}

func syncInbound(s *syncArgs, peer *helloInfo) {
	local := localRuntime()
	args := []string{"export", "--kinds=" + strings.Join(s.kinds, ","),
		"--target=" + local.OS + "/" + local.Arch, "--agents=" + strings.Join(local.Agents, ",")}
	if len(s.platforms) > 0 {
		args = append(args, "--platforms="+strings.Join(s.platforms, ","))
	}
	dir := privateTempDir()
	defer os.RemoveAll(dir)
	bundle := filepath.Join(dir, "bundle.tgz")
	f, err := os.OpenFile(bundle, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		die("cannot create the sync bundle: %v", err)
	}
	err = remoteRun(s.endpoint, peerScript(args...), nil, f, false)
	f.Close()
	if err != nil {
		die("%v", err)
	}
	in, err := os.Open(bundle)
	if err != nil {
		die("%v", err)
	}
	defer in.Close()
	m := readBundle(in, filepath.Join(dir, "files"))
	plan := planSync(m, s.mode, s.force)
	printSyncPlan(plan, "this host")
	if s.dryRun {
		return
	}
	confirmRemovals(plan, s.yes)
	runPlan(plan)
	if !plan.empty() {
		fmt.Println("sync complete")
	}
}

// --- sync-peer: the remote half ------------------------------------------------------

func peerFlags(argv []string) map[string]string {
	flags := map[string]string{}
	for _, a := range argv {
		if !strings.HasPrefix(a, "--") {
			die("sync-peer: unexpected argument %q", a)
		}
		name, value, _ := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		flags[name] = value
	}
	return flags
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// cmdSyncPeer implements the internal commands the local aitools runs on
// the remote host. Not a stable interface.
func cmdSyncPeer(argv []string) {
	if len(argv) == 0 {
		die("sync-peer needs a subcommand")
	}
	flags := peerFlags(argv[1:])
	switch argv[0] {
	case "hello":
		info := localRuntime()
		h := helloInfo{Version: info.Version, OS: info.OS, Arch: info.Arch, Host: info.Host, UID: os.Getuid(), Agents: info.Agents}
		if u, err := user.Current(); err == nil {
			h.User = u.Username
		}
		raw, _ := json.Marshal(h)
		fmt.Println(string(raw))
	case "export":
		goos, goarch, ok := strings.Cut(flags["target"], "/")
		if !ok {
			die("sync-peer export: --target=os/arch is required")
		}
		sel := syncSelection{
			Kinds:     splitList(flags["kinds"]),
			Platforms: splitList(flags["platforms"]),
			Target:    runtimeInfo{OS: goos, Arch: goarch, Agents: splitList(flags["agents"])},
		}
		for _, p := range sel.Platforms {
			if !contains(platformOrder, p) {
				die("unknown platform %q; this aitools knows %s", p, strings.Join(platformOrder, ", "))
			}
		}
		w := bufio.NewWriter(os.Stdout)
		if err := writeBundle(w, buildExport(sel)); err != nil {
			die("cannot write the sync bundle: %v", err)
		}
		if err := w.Flush(); err != nil {
			die("cannot write the sync bundle: %v", err)
		}
	case "apply":
		mode := syncMode(flags["mode"])
		if mode != modeOverwrite && mode != modeMerge && mode != modeUpdate {
			die("sync-peer apply: unknown mode %q", flags["mode"])
		}
		_, force := flags["force"]
		rewriteCommented = force
		dir := privateTempDir()
		defer os.RemoveAll(dir)
		m := readBundle(bufio.NewReader(os.Stdin), dir)
		plan := planSync(m, mode, force)
		if _, planOnly := flags["plan-only"]; planOnly {
			raw, _ := json.Marshal(plan)
			fmt.Println(string(raw))
			return
		}
		if plan.Digest != flags["expect"] {
			die("the files on this host changed after the plan was shown; run the sync again")
		}
		runPlan(plan)
		if !plan.empty() {
			fmt.Println("sync complete")
		}
	default:
		die("sync-peer: unknown subcommand %q", argv[0])
	}
}
