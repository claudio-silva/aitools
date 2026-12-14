package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// --- endpoint and quoting ---------------------------------------------------------------

func TestParseEndpoint(t *testing.T) {
	cases := []struct{ in, user, host, port string }{
		{"host", "", "host", ""},
		{"dev@host.example.com", "dev", "host.example.com", ""},
		{"host:2222", "", "host", "2222"},
		{"dev@host:2222", "dev", "host", "2222"},
		{"git@host:2222", "git", "host", "2222"},
		{"[::1]", "", "::1", ""},
		{"dev@[fe80::1]:22", "dev", "fe80::1", "22"},
	}
	for _, c := range cases {
		e := parseEndpoint(c.in)
		if e.User != c.user || e.Host != c.host || e.Port != c.port {
			t.Errorf("parseEndpoint(%q) = %+v", c.in, e)
		}
	}
	for _, bad := range []string{"", "@host", "host:0", "host:70000", "host:ab", "-oProxyCommand=x", "::1:22", "[::1", "[::1]x", "a b", "u$x@host"} {
		bad := bad
		mustDie(t, func() { parseEndpoint(bad) })
	}
	if got := strings.Join(sshArgs(parseEndpoint("dev@h:2222"), "true"), " "); got != "-p 2222 -l dev -- h sh -c 'true'" {
		t.Errorf("sshArgs = %s", got)
	}
}

func TestShQuoteRoundTrip(t *testing.T) {
	for _, s := range []string{"plain", "with space", "it's", `"dq"`, "$HOME", "`id`", "a\nb", `back\slash`, ""} {
		out, err := exec.Command("sh", "-c", "printf %s "+shQuote(s)).Output()
		if err != nil || string(out) != s {
			t.Errorf("round trip of %q = %q (%v)", s, out, err)
		}
	}
}

func TestSyncCLIValidation(t *testing.T) {
	ok := parseArgs([]string{"sync", "git@host:2222", "--outbound", "--merge"})
	s := validateSync(ok)
	if s.endpoint.Host != "host" || s.endpoint.Port != "2222" || s.mode != modeMerge || len(s.kinds) != 3 {
		t.Errorf("sync args = %+v", s)
	}
	only := validateSync(parseArgs([]string{"sync", "h", "--inbound", "--update", "--sync-rules", "--sync-mcp"}))
	if strings.Join(only.kinds, ",") != "mcp,rule" {
		t.Errorf("kinds = %v", only.kinds)
	}
	for _, argv := range [][]string{
		{"sync", "h", "--merge"},                              // no direction
		{"sync", "h", "--outbound", "--inbound", "--merge"},   // two directions
		{"sync", "h", "--outbound"},                           // no mode
		{"sync", "h", "--outbound", "--merge", "--overwrite"}, // two modes
		{"sync", "--outbound", "--merge"},                     // no host
		{"sync", "a", "b", "--outbound", "--merge"},           // two hosts
		{"sync", "h", "--outbound", "--merge", "--local"},     // foreign option
	} {
		argv := argv
		mustDie(t, func() { validateSync(parseArgs(argv)) })
	}
	mustDie(t, func() { parseArgs([]string{"sync", "h", "-o", "--merge"}) })
	mustDie(t, func() { validate(parseArgs([]string{"install", "x", "--yes"})) })
}

// --- hosts ----------------------------------------------------------------------------------

// host is a simulated machine: its own home and installed agents (platforms).
type host struct {
	t      *testing.T
	home   string
	agents []string
}

func newHost(t *testing.T, agents ...string) *host {
	h := &host{t: t, home: t.TempDir(), agents: agents}
	os.MkdirAll(filepath.Join(h.home, ".local", "bin"), 0o755)
	return h
}

// use makes h the current machine.
func (h *host) use() {
	t := h.t
	t.Setenv("HOME", h.home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(h.home, ".local", "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(h.home, ".local", "share"))
	t.Setenv("CODEX_HOME", "")
	t.Setenv("GROK_HOME", "")
	trashRun.started = false
	var exes []string
	for _, p := range h.agents {
		exes = append(exes, agentExecutables[p][0])
	}
	fakeAgents(t, exes...)
}

func (h *host) path(rel string) string { return filepath.Join(h.home, rel) }

// installSkill puts a managed skill on the current host.
func installSkill(t *testing.T, platform, name string, files map[string]string, external map[string]string) {
	t.Helper()
	target := makeTarget(platform, "global", "", name)
	for rel, content := range files {
		writeFile(t, filepath.Join(target.SkillDir, rel), content)
	}
	var ext []string
	for p, content := range external {
		writeFile(t, p, content)
		ext = append(ext, resolve(p))
	}
	data := loadState()
	dropInstall(data, name, target, "skill")
	data.Installs = append(data.Installs, installEntry{Kind: "skill", Skill: name, Platform: platform, Scope: "global",
		SkillDir: resolve(target.SkillDir), ExternalFiles: ext, Source: "test/repo"})
	saveState(data)
}

// export builds a bundle on src for dst's runtime and agents.
func export(src, dst *host, kinds ...string) []byte {
	src.use()
	sel := syncSelection{Kinds: kinds, Target: runtimeInfo{OS: runtime.GOOS, Arch: runtime.GOARCH, Agents: dst.agents}}
	var buf bytes.Buffer
	if err := writeBundle(&buf, buildExport(sel)); err != nil {
		src.t.Fatal(err)
	}
	return buf.Bytes()
}

// apply plans and applies a bundle on dst.
func apply(dst *host, bundle []byte, mode syncMode, force bool) *syncPlan {
	dst.use()
	m := readBundle(bytes.NewReader(bundle), dst.t.TempDir())
	plan := planSync(m, mode, force)
	runPlan(plan)
	return plan
}

// --- skills -------------------------------------------------------------------------------

func TestSyncSkillModes(t *testing.T) {
	src := newHost(t, "claude-code", "codex")
	dst := newHost(t, "claude-code", "codex")
	src.use()
	installSkill(t, "claude-code", "alpha", map[string]string{"SKILL.md": "a1", "lib/x.py": "x"},
		map[string]string{src.path(".claude/agents/alpha.md"): "agent"})
	installSkill(t, "codex", "beta", map[string]string{"SKILL.md": "b1"}, nil)

	// update mode does not install what the target lacks
	plan := apply(dst, export(src, dst, "skill"), modeUpdate, false)
	if len(plan.Changes) != 0 || present(dst.path(".claude/skills/alpha")) {
		t.Fatalf("update installed: %+v", plan)
	}
	// merge installs, with records and external files
	plan = apply(dst, export(src, dst, "skill"), modeMerge, false)
	if len(plan.Changes) != 2 {
		t.Fatalf("changes = %v", plan.Changes)
	}
	if readFile(dst.path(".claude/skills/alpha/lib/x.py")) != "x" || readFile(dst.path(".claude/agents/alpha.md")) != "agent" {
		t.Error("files not installed")
	}
	dst.use()
	rec := findEntry(loadState().Installs, entryKey{"alpha", "claude-code", "global", ""}, "skill")
	if rec == nil || rec.SkillDir != resolve(dst.path(".claude/skills/alpha")) || len(rec.ExternalFiles) != 1 ||
		!strings.HasPrefix(rec.ExternalFiles[0], resolve(dst.home)) {
		t.Fatalf("record = %+v", rec)
	}
	// a second run has nothing to do
	if plan = apply(dst, export(src, dst, "skill"), modeMerge, false); !plan.empty() || plan.Current != 2 {
		t.Errorf("second run = %+v", plan)
	}
	// changed source and a stale file on the target: update replaces both
	src.use()
	installSkill(t, "claude-code", "alpha", map[string]string{"SKILL.md": "a2"},
		map[string]string{src.path(".claude/agents/alpha.md"): "agent"})
	os.RemoveAll(src.path(".claude/skills/alpha/lib"))
	plan = apply(dst, export(src, dst, "skill"), modeUpdate, false)
	if len(plan.Changes) != 1 || readFile(dst.path(".claude/skills/alpha/SKILL.md")) != "a2" || present(dst.path(".claude/skills/alpha/lib/x.py")) {
		t.Errorf("update = %+v", plan)
	}
	// merge keeps target-only managed skills; overwrite removes them
	dst.use()
	installSkill(t, "codex", "gamma", map[string]string{"SKILL.md": "g"}, nil)
	if plan = apply(dst, export(src, dst, "skill"), modeMerge, false); len(plan.Removals) != 0 {
		t.Errorf("merge removals = %v", plan.Removals)
	}
	plan = apply(dst, export(src, dst, "skill"), modeOverwrite, false)
	if len(plan.Removals) != 1 || present(dst.path(".codex/skills/gamma")) {
		t.Errorf("overwrite = %+v", plan)
	}
	if findEntry(loadState().Installs, entryKey{"gamma", "codex", "global", ""}, "skill") != nil {
		t.Error("gamma record kept")
	}
}

func TestSyncForeignAndUnselected(t *testing.T) {
	src := newHost(t, "claude-code", "codex")
	dst := newHost(t, "claude-code", "codex")
	src.use()
	installSkill(t, "claude-code", "alpha", map[string]string{"SKILL.md": "a"}, nil)
	dst.use()
	writeFile(t, dst.path(".claude/skills/alpha/SKILL.md"), "foreign")
	writeFile(t, dst.path(".claude/skills/other/SKILL.md"), "unmanaged")
	installSkill(t, "codex", "keepme", map[string]string{"SKILL.md": "k"}, nil)

	bundle := export(src, dst, "skill")
	dst.use()
	mustDie(t, func() { planSync(readBundle(bytes.NewReader(bundle), t.TempDir()), modeOverwrite, false) })
	if readFile(dst.path(".claude/skills/alpha/SKILL.md")) != "foreign" {
		t.Fatal("foreign skill changed by a failed sync")
	}
	// --force replaces the conflicting foreign skill; unmanaged others survive
	src.use()
	srcBundle := func() []byte {
		src.use()
		sel := syncSelection{Kinds: []string{"skill"}, Platforms: []string{"claude-code"},
			Target: runtimeInfo{OS: runtime.GOOS, Arch: runtime.GOARCH, Agents: dst.agents}}
		var buf bytes.Buffer
		writeBundle(&buf, buildExport(sel))
		return buf.Bytes()
	}
	apply(dst, srcBundle(), modeOverwrite, true)
	if readFile(dst.path(".claude/skills/alpha/SKILL.md")) != "a" || !present(dst.path(".claude/skills/other")) {
		t.Error("force replace wrong")
	}
	// codex was not selected: its managed skill survives overwrite
	if !present(dst.path(".codex/skills/keepme")) {
		t.Error("unselected platform touched")
	}
}

func TestSyncSkipsAbsentAgents(t *testing.T) {
	src := newHost(t, "claude-code", "codex")
	dst := newHost(t, "claude-code") // no codex here
	src.use()
	installSkill(t, "codex", "beta", map[string]string{"SKILL.md": "b"}, nil)
	dst.use()
	installSkill(t, "codex", "local", map[string]string{"SKILL.md": "l"}, nil)
	// the source skips codex when told the target has no codex agent
	if b := export(src, dst, "skill"); bytes.Contains(b, []byte("beta")) {
		t.Error("exported a platform the target lacks")
	}
	// and the target never prunes a platform whose agent is absent
	all := export(src, &host{agents: []string{"claude-code", "codex"}}, "skill")
	plan := apply(dst, all, modeOverwrite, false)
	if !present(dst.path(".codex/skills/local")) || present(dst.path(".codex/skills/beta")) {
		t.Errorf("absent agent touched: %+v", plan)
	}
	if len(plan.Skipped) == 0 || !strings.Contains(strings.Join(plan.Skipped, ";"), "codex") {
		t.Errorf("skipped = %v", plan.Skipped)
	}
}

func TestSyncNeverMirrorsPlatformAbsentOnSource(t *testing.T) {
	src := newHost(t, "claude-code") // no cursor here
	dst := newHost(t, "claude-code", "cursor")
	dst.use()
	installSkill(t, "cursor", "mine", map[string]string{"SKILL.md": "m"}, nil)
	plan := apply(dst, export(src, dst, "skill"), modeOverwrite, false)
	if !present(dst.path(".cursor/skills/mine")) || len(plan.Removals) != 0 {
		t.Errorf("overwrite pruned a platform the source lacks: %+v", plan)
	}
	if !strings.Contains(strings.Join(plan.Skipped, ";"), "cursor: agent not installed on the source") {
		t.Errorf("skipped = %v", plan.Skipped)
	}
}

func TestSyncRejectsSymlinkInSkill(t *testing.T) {
	src := newHost(t, "claude-code")
	src.use()
	installSkill(t, "claude-code", "alpha", map[string]string{"SKILL.md": "a"}, nil)
	os.Symlink("/etc/passwd", src.path(".claude/skills/alpha/link"))
	mustDie(t, func() {
		buildExport(syncSelection{Kinds: []string{"skill"}, Target: runtimeInfo{OS: runtime.GOOS, Arch: runtime.GOARCH, Agents: []string{"claude-code"}}})
	})
}

// --- bundle security ------------------------------------------------------------------------

func craftBundle(t *testing.T, m bundleManifest, entries map[string]string, extra func(*tar.Writer)) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	raw, _ := json.Marshal(m)
	tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(raw)), Typeflag: tar.TypeReg})
	tw.Write(raw)
	for name, content := range entries {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg})
		tw.Write([]byte(content))
	}
	if extra != nil {
		extra(tw)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func sha(s string) string {
	f := filepath.Join(os.TempDir(), "aitools-sha-probe")
	os.WriteFile(f, []byte(s), 0o600)
	defer os.Remove(f)
	sum, _ := fileSHA256(f)
	return sum
}

func skillBundle(rel, root, content string) bundleManifest {
	return bundleManifest{Bundle: bundleFormat, CreatedBy: runtimeInfo{Agents: platformOrder}, Kinds: []string{"skill"}, Items: []bundleItem{{
		Kind: "skill", Name: "evil", Platform: "claude-code", Scope: "global",
		Files: []bundleFile{
			{Archive: "files/00001", Root: rootSkill, Rel: "SKILL.md", SHA256: sha("s"), Mode: 0o644},
			{Archive: "files/00002", Root: root, Rel: rel, SHA256: sha(content), Mode: 0o644},
		},
	}}}
}

func TestBundleRejectsUnsafeInput(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"files/00001": "s", "files/00002": "x"}
	mustDie(t, func() {
		readBundle(bytes.NewReader(craftBundle(t, skillBundle("../x", rootHome, "x"), files, nil)), dir)
	})
	mustDie(t, func() {
		readBundle(bytes.NewReader(craftBundle(t, skillBundle("/etc/x", rootHome, "x"), files, nil)), t.TempDir())
	})
	// checksum mismatch
	mustDie(t, func() {
		readBundle(bytes.NewReader(craftBundle(t, skillBundle("ok", rootHome, "y"), files, nil)), t.TempDir())
	})
	// an entry the manifest does not list, and a symlink entry
	mustDie(t, func() {
		readBundle(bytes.NewReader(craftBundle(t, skillBundle("ok", rootHome, "x"), files, func(tw *tar.Writer) {
			tw.WriteHeader(&tar.Header{Name: "files/99999", Size: 0, Typeflag: tar.TypeReg})
		})), t.TempDir())
	})
	mustDie(t, func() {
		readBundle(bytes.NewReader(craftBundle(t, skillBundle("ok", rootHome, "x"), map[string]string{"files/00001": "s"}, func(tw *tar.Writer) {
			tw.WriteHeader(&tar.Header{Name: "files/00002", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink})
		})), t.TempDir())
	})
	// a valid bundle extracts privately with the recorded mode
	m := readBundle(bytes.NewReader(craftBundle(t, skillBundle("ok", rootHome, "x"), files, nil)), dir)
	if readFile(m.Items[0].Files[1].src) != "x" {
		t.Error("valid bundle not extracted")
	}
}

func TestSyncRejectsDestinationsOutsideAgentDirs(t *testing.T) {
	dst := newHost(t, "claude-code")
	dst.use()
	files := map[string]string{"files/00001": "s", "files/00002": "ssh-rsa attacker"}
	for _, rel := range []string{".ssh/authorized_keys", ".bashrc"} {
		b := craftBundle(t, skillBundle(rel, rootHome, "ssh-rsa attacker"), files, nil)
		mustDie(t, func() { planSync(readBundle(bytes.NewReader(b), t.TempDir()), modeMerge, true) })
		if present(dst.path(rel)) {
			t.Errorf("%s written", rel)
		}
	}
	// control: the same bundle shape with a destination inside ~/.claude works
	ok := craftBundle(t, skillBundle(".claude/agents/evil.md", rootHome, "ssh-rsa attacker"), files, nil)
	runPlan(planSync(readBundle(bytes.NewReader(ok), t.TempDir()), modeMerge, true))
	if !present(dst.path(".claude/agents/evil.md")) {
		t.Error("allowed destination not written")
	}
}

// --- rules -----------------------------------------------------------------------------------

func TestSyncRules(t *testing.T) {
	src := newHost(t, "claude-code", "cursor")
	dst := newHost(t, "claude-code", "cursor")
	src.use()
	writeFile(t, src.path("shared-rules.md"), "rules v1")
	os.MkdirAll(src.path(".claude"), 0o755)
	os.Symlink(src.path("shared-rules.md"), src.path(".claude/AGENTS.md")) // source symlink is followed
	os.Symlink(src.path("missing.md"), src.path(".claude/CLAUDE.md"))      // broken: skipped
	writeFile(t, src.path(".cursor/rules/a.mdc"), "A")
	writeFile(t, src.path(".cursor/rules/sub/b.mdc"), "B")

	dst.use()
	writeFile(t, dst.path("mine.md"), "target's own")
	os.MkdirAll(dst.path(".claude"), 0o755)
	os.Symlink(dst.path("mine.md"), dst.path(".claude/AGENTS.md")) // target symlink: never replaced
	writeFile(t, dst.path(".cursor/rules/a.mdc"), "foreign A")
	writeFile(t, dst.path(".cursor/rules/local.mdc"), "foreign only")

	bundle := export(src, dst, "rule")
	dst.use()
	// a foreign file at a destination stops the sync without --force
	mustDie(t, func() { planSync(readBundle(bytes.NewReader(bundle), t.TempDir()), modeMerge, false) })
	plan := apply(dst, bundle, modeOverwrite, true)
	if readFile(dst.path("mine.md")) != "target's own" || !isSymlink(dst.path(".claude/AGENTS.md")) {
		t.Error("target symlink replaced")
	}
	if readFile(dst.path(".cursor/rules/a.mdc")) != "A" || readFile(dst.path(".cursor/rules/sub/b.mdc")) != "B" {
		t.Error("tree not synced")
	}
	if readFile(dst.path(".cursor/rules/local.mdc")) != "foreign only" {
		t.Error("foreign target-only rules file removed")
	}
	if !strings.Contains(strings.Join(plan.Skipped, ";"), "symlink") {
		t.Errorf("skipped = %v", plan.Skipped)
	}
	// a recorded file gone from the source is removed by overwrite only
	src.use()
	os.Remove(src.path(".cursor/rules/sub/b.mdc"))
	plan = apply(dst, export(src, dst, "rule"), modeMerge, false)
	if !present(dst.path(".cursor/rules/sub/b.mdc")) {
		t.Error("merge removed a rules file")
	}
	plan = apply(dst, export(src, dst, "rule"), modeOverwrite, false)
	if present(dst.path(".cursor/rules/sub/b.mdc")) || len(plan.Removals) != 1 {
		t.Errorf("overwrite = %+v", plan)
	}
	// update mode leaves files without a record alone
	src.use()
	writeFile(t, src.path(".cursor/rules/new.mdc"), "N")
	apply(dst, export(src, dst, "rule"), modeUpdate, false)
	if present(dst.path(".cursor/rules/new.mdc")) {
		t.Error("update installed a new rules file")
	}
}

func TestSyncRulesCaseCollision(t *testing.T) {
	dst := newHost(t, "grok")
	dst.use()
	if !caseInsensitiveFS(dst.home) {
		t.Skip("filesystem is case-sensitive")
	}
	m := bundleManifest{Bundle: bundleFormat, CreatedBy: runtimeInfo{Agents: platformOrder}, Kinds: []string{"rule"}, Items: []bundleItem{
		{Kind: "rule", Name: "grok:AGENTS.md", Platform: "grok", Scope: "global", Files: []bundleFile{{Archive: "files/00001", Root: rootRule, SHA256: sha("one"), Mode: 0o644}}},
		{Kind: "rule", Name: "grok:Agents.md", Platform: "grok", Scope: "global", Files: []bundleFile{{Archive: "files/00002", Root: rootRule, SHA256: sha("two"), Mode: 0o644}}},
	}}
	b := craftBundle(t, m, map[string]string{"files/00001": "one", "files/00002": "two"}, nil)
	mustDie(t, func() { planSync(readBundle(bytes.NewReader(b), t.TempDir()), modeMerge, true) })
}

// --- MCP servers ---------------------------------------------------------------------------

func TestSyncMcpSettingsAndPayload(t *testing.T) {
	src := newHost(t, "claude-code", "codex")
	dst := newHost(t, "claude-code", "codex")
	src.use()
	bin := src.path(".local/bin/srv")
	writeFile(t, bin, "binary")
	payload := serverDir("srv")
	writeFile(t, filepath.Join(payload, "main.py"), "print(1)")
	cfg := mcpConfigPath("codex", "global", "")
	writeServer(cfg, "srv", map[string]any{
		"command": resolve(bin),
		"args":    []any{filepath.Join(payload, "main.py")},
		"env":     map[string]any{"API_KEY": "sk-secret", "OTHER": "$UNSET"},
	})
	data := loadState()
	data.Installs = append(data.Installs, installEntry{Kind: "mcp", Name: "srv", Platform: "codex", Scope: "global",
		ConfigPath: resolve(cfg), BinaryPath: resolve(bin), ServerDir: payload})
	saveState(data)

	dst.use()
	dcfg := mcpConfigPath("codex", "global", "")
	writeFile(t, dcfg, "model = \"x\"\n\n[mcp_servers.other]\ncommand = \"/o\"\n")
	plan := apply(dst, export(src, dst, "mcp"), modeMerge, false)
	if strings.Contains(strings.Join(plan.Changes, ";"), "sk-secret") {
		t.Error("secret in plan output")
	}
	got := tomlServerTable(readFile(dcfg), "srv")
	if got["command"] != filepath.Join(dst.home, ".local", "bin", "srv") {
		t.Errorf("command = %v", got["command"])
	}
	if args := got["args"].([]any); args[0] != filepath.Join(serverDir("srv"), "main.py") {
		t.Errorf("args = %v", args)
	}
	env := got["env"].(map[string]any)
	if env["API_KEY"] != "sk-secret" || env["OTHER"] != "$UNSET" {
		t.Errorf("env = %v", env)
	}
	if tomlCommand(readFile(dcfg), "other") != "/o" || !strings.Contains(readFile(dcfg), `model = "x"`) {
		t.Error("unrelated config lost")
	}
	if readFile(filepath.Join(dst.home, ".local", "bin", "srv")) != "binary" {
		t.Error("binary not copied")
	}
	// another target system: the stashed variant is sent when there is one
	src.use()
	other := runtimeInfo{OS: "plan9", Arch: "mips", Agents: dst.agents}
	m := buildExport(syncSelection{Kinds: []string{"mcp"}, Target: other})
	if len(m.Items) != 0 || len(m.Withheld) != 1 || m.Withheld[0].Reason != "no binary for plan9/mips" {
		t.Fatalf("without a stash: items %d, withheld %+v", len(m.Items), m.Withheld)
	}
	writeFile(t, filepath.Join(binaryStashDir("srv"), "srv-plan9-mips"), "plan9 binary")
	m = buildExport(syncSelection{Kinds: []string{"mcp"}, Target: other})
	if len(m.Items) != 1 || readFile(m.Items[0].Files[0].src) != "plan9 binary" {
		t.Fatalf("with a stash: %+v", m.Items)
	}
	// a withheld server is noted, and overwrite keeps the target's copy
	os.RemoveAll(binaryStashDir("srv"))
	src.use()
	var buf bytes.Buffer
	withheldOnly := buildExport(syncSelection{Kinds: []string{"mcp"}, Target: other})
	withheldOnly.Target = runtimeInfo{OS: runtime.GOOS, Arch: runtime.GOARCH}
	writeBundle(&buf, withheldOnly)
	plan = apply(dst, buf.Bytes(), modeOverwrite, false)
	if len(plan.Removals) != 0 || tomlCommand(readFile(dcfg), "srv") == "" {
		t.Errorf("withheld server pruned: %+v", plan)
	}
	if !strings.Contains(strings.Join(plan.Skipped, ";"), "MCP server srv (codex): no binary for plan9/mips") {
		t.Errorf("skipped = %v", plan.Skipped)
	}
}

func TestStashBinaries(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "srv", manifestName), `{"settings": {"command": "$BINARY"}}`)
	writeFile(t, filepath.Join(root, "srv", "bin", "srv"), "legacy")
	writeFile(t, filepath.Join(root, "srv", "bin", "srv-linux-amd64"), "linux")
	writeFile(t, filepath.Join(root, "srv", "bin", "srv-darwin-arm64"), "mac")
	writeFile(t, filepath.Join(root, "srv", "bin", "srv-notes.txt"), "not a binary")
	_, mcps := discover(root, root)
	if len(mcps[0].Binaries) != 2 {
		t.Fatalf("binaries = %v", mcps[0].Binaries)
	}
	stashBinaries(mcps[0])
	if readFile(stashedBinary("srv", "linux", "amd64")) != "linux" || stashedBinary("srv", "linux", "arm64") != "" {
		t.Error("stash lookup wrong")
	}
	dropStash("srv")
	if stashedBinary("srv", "linux", "amd64") != "" {
		t.Error("stash not dropped")
	}
}

func TestSyncCarriesStashOnward(t *testing.T) {
	src := newHost(t, "claude-code", "codex")
	dst := newHost(t, "claude-code", "codex")
	src.use()
	bin := src.path(".local/bin/srv")
	writeFile(t, bin, "native")
	writeFile(t, filepath.Join(binaryStashDir("srv"), "srv-plan9-mips"), "plan9 binary")
	data := loadState()
	for _, p := range []string{"claude-code", "codex"} {
		cfg := mcpConfigPath(p, "global", "")
		writeServer(cfg, "srv", map[string]any{"command": resolve(bin)})
		data.Installs = append(data.Installs, installEntry{Kind: "mcp", Name: "srv", Platform: p, Scope: "global",
			ConfigPath: resolve(cfg), BinaryPath: resolve(bin)})
	}
	saveState(data)

	bundle := export(src, dst, "mcp")
	// two items share the binary and the stash file: each is stored once
	tr := tar.NewReader(mustGzip(t, bundle))
	entries := 0
	for {
		if _, err := tr.Next(); err != nil {
			break
		}
		entries++
	}
	if entries != 3 { // manifest, binary, stash file
		t.Errorf("archive entries = %d, want 3", entries)
	}
	apply(dst, bundle, modeMerge, false)
	// the target can now sync the server to a plan9 machine
	dst.use()
	m := buildExport(syncSelection{Kinds: []string{"mcp"}, Target: runtimeInfo{OS: "plan9", Arch: "mips", Agents: []string{"codex"}}})
	if len(m.Items) != 1 || len(m.Withheld) != 0 || readFile(m.Items[0].Files[0].src) != "plan9 binary" {
		t.Errorf("onward export: items %+v withheld %+v", m.Items, m.Withheld)
	}
}

func mustGzip(t *testing.T, b []byte) *gzip.Reader {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return r
}
