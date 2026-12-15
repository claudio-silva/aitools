package main

import (
	"strings"
	"testing"
)

func syncLine(line string) *cliArgs {
	return parseArgs(append([]string{"sync"}, strings.Fields(line)...))
}

// resolved is how a command line runs, aliases included.
func resolved(line string) *syncArgs {
	args := syncLine(line)
	expandAlias(args)
	return validateSync(args)
}

func TestSyncAliases(t *testing.T) {
	isolate(t)
	saveConfig(toolConfig{Source: "o/r"})
	const full = "u@h:2222 --outbound --overwrite --sync-skills --sync-rules -p codex,devin --auto-update"
	if !manageAliases(syncLine(full + " --save-alias dev")) {
		t.Fatal("not handled")
	}
	if got := loadConfig(); got.Source != "o/r" || got.SyncAliases["dev"].String() != full {
		t.Fatalf("config = %+v", got)
	}
	s := resolved("dev --dry-run")
	if s.endpoint.String() != "u@h:2222" || !s.outbound || s.mode != modeOverwrite || !s.dryRun || s.yes || s.force ||
		strings.Join(s.kinds, ",") != "skill,rule" || strings.Join(s.platforms, ",") != "codex,devin" || !s.update || s.bootstrap {
		t.Errorf("dev = %+v", s)
	}
	s = resolved("dev --inbound --merge --sync-mcp -p codex")
	if s.outbound || s.mode != modeMerge || strings.Join(s.kinds, ",") != "mcp" || strings.Join(s.platforms, ",") != "codex" || !s.update {
		t.Errorf("overridden = %+v", s)
	}
	// an alias can be derived from another one
	args := syncLine("dev --inbound --save-alias dev-in")
	expandAlias(args)
	manageAliases(args)
	if a := loadConfig().SyncAliases["dev-in"]; a.Host != "u@h:2222" || a.Direction != "inbound" {
		t.Errorf("derived = %+v", a)
	}
	// hosts still work without an alias
	if s = resolved("devbox --inbound --merge"); s.endpoint.Host != "devbox" || len(s.kinds) != 3 {
		t.Errorf("host = %+v", s)
	}
	for _, bad := range []string{
		"h --outbound --save-alias x",           // no mode
		"h --outbound --merge --save-alias a/b", // bad names
		"h --outbound --merge --save-alias -x",
		"h --outbound --merge --yes --save-alias x", // decides about one run
		"h --outbound --merge --dry-run --save-alias x",
		"--delete-alias nope",
		"--delete-alias dev --list-alias",
		"dev --list-alias",
		"--merge --delete-alias dev",
	} {
		mustDie(t, func() { manageAliases(syncLine(bad)) })
	}
	mustDie(t, func() { expandAlias(syncLine("nope")) })
	mustDie(t, func() { validate(parseArgs([]string{"list", "--list-alias"})) })
	manageAliases(syncLine("--list-alias"))
	manageAliases(syncLine("--delete-alias dev"))
	if got := loadConfig().SyncAliases; len(got) != 1 {
		t.Errorf("after delete: %v", got)
	}
}

func TestSyncDoesNotCopyAliases(t *testing.T) {
	src, dst := newHost(t, "codex"), newHost(t, "codex")
	src.use()
	manageAliases(syncLine("h --outbound --merge --save-alias dev"))
	apply(dst, export(src, dst, "skill", "mcp", "rule"), modeOverwrite, false)
	dst.use()
	if len(loadConfig().SyncAliases) != 0 {
		t.Error("aliases copied")
	}
}
