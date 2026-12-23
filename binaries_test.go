package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeELF is the smallest file debug/elf accepts: a bare 64-bit header.
func fakeELF(arch string) string {
	b := make([]byte, 64)
	copy(b, "\x7fELF\x02\x01\x01")
	machine := map[string]uint16{"amd64": 62, "arm64": 183}[arch]
	binary.LittleEndian.PutUint16(b[16:], 2)
	binary.LittleEndian.PutUint16(b[18:], machine)
	binary.LittleEndian.PutUint32(b[20:], 1)
	binary.LittleEndian.PutUint16(b[52:], 64)
	binary.LittleEndian.PutUint16(b[58:], 64)
	return string(b)
}

// fakeMachO is a bare 64-bit Mach-O header.
func fakeMachO(arch string) string {
	b := make([]byte, 32)
	binary.LittleEndian.PutUint32(b, 0xfeedfacf)
	binary.LittleEndian.PutUint32(b[4:], map[string]uint32{"amd64": 0x01000007, "arm64": 0x0100000c}[arch])
	binary.LittleEndian.PutUint32(b[12:], 2)
	return string(b)
}

// native and foreign are executables for this system and for another one.
func native() string {
	if runtime.GOOS == "darwin" {
		return fakeMachO(runtime.GOARCH)
	}
	return fakeELF(runtime.GOARCH)
}

func foreign() string {
	if runtime.GOOS == "darwin" {
		return fakeELF(runtime.GOARCH)
	}
	return fakeMachO(runtime.GOARCH)
}

// binaryRepo creates a repository with server srv (in srv/) and more files.
func binaryRepo(t *testing.T, manifest string, files map[string]string) (string, *McpServer) {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "srv", manifestName), manifest)
	for rel, content := range files {
		writeFile(t, filepath.Join(root, rel), content)
	}
	return root, discoverServer(t, root)
}

func discoverServer(t *testing.T, root string) *McpServer {
	t.Helper()
	_, mcps := discover(root, "", root)
	if len(mcps) != 1 {
		t.Fatalf("mcps = %+v", mcps)
	}
	return mcps[0]
}

const usesBinary = `{"settings": {"command": "$BINARY"}}`

func TestSystemOf(t *testing.T) {
	for label, want := range map[string]string{
		"-linux-amd64": "linux/amd64", "_Darwin_x86_64": "darwin/amd64", "-macos-aarch64": "darwin/arm64",
		"_linux_amd64_v1": "linux/amd64", "x86_64-unknown-linux-musl/release": "linux/amd64",
		"aarch64-apple-darwin/release": "darwin/arm64", "linux/arm64": "linux/arm64", "_2.0.1_linux_arm64": "linux/arm64",
		"-darwin-universal": "darwin/*", "-linux": "linux/", "": "/",
		"-linux-amd64.tar.gz": "", "-linux-amd64.sha256": "", "-notes.txt": "", "-linux-darwin": "", "-server-linux-amd64": "",
	} {
		goos, arch, ok := systemOf(label)
		got := goos + "/" + arch
		if !ok {
			got = ""
		}
		if got != want {
			t.Errorf("systemOf(%q) = %q, want %q", label, got, want)
		}
	}
}

func TestFileSystems(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	for content, want := range map[string]string{
		fakeELF("amd64"): "linux/amd64", fakeELF("arm64"): "linux/arm64",
		fakeMachO("arm64"): "darwin/arm64", fakeMachO("amd64"): "darwin/amd64", "#!/bin/sh\n": "",
	} {
		writeFile(t, p, content)
		if got := strings.Join(fileSystems(p), ","); got != want {
			t.Errorf("fileSystems = %q, want %q", got, want)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !contains(fileSystems(exe), currentSystem()) {
		t.Errorf("the test binary is %v, not %s", fileSystems(exe), currentSystem())
	}
}

func TestBinaryDetection(t *testing.T) {
	isolate(t)
	osArch := runtime.GOOS + "-" + runtime.GOARCH
	for _, rel := range []string{
		"srv/bin/srv-" + osArch,
		"srv/dist/srv-" + osArch,
		"srv/dist/bin/srv_" + runtime.GOOS + "_" + runtime.GOARCH,
		"srv/dist/srv_" + runtime.GOOS + "_" + runtime.GOARCH + "_v1/srv",
		"srv/build/" + osArch + "/srv",
		"srv/out/" + runtime.GOOS + "/" + runtime.GOARCH + "/srv",
		"srv/target/release/srv", // the header tells the system
		"srv/bin/srv",
		"dist/srv-" + osArch, // at the repository root
	} {
		_, server := binaryRepo(t, usesBinary, map[string]string{rel: native()})
		if got := filepath.ToSlash(relIn(server.Root, server.Binary)); got != rel || len(server.Binaries) != 1 {
			t.Errorf("%s: found %q, binaries %v", rel, got, server.Binaries)
		}
	}
	// a labelled file wins over an unlabelled one
	_, server := binaryRepo(t, usesBinary, map[string]string{"srv/bin/srv": native(), "srv/dist/srv-" + osArch: native()})
	if filepath.Base(server.Binary) != "srv-"+osArch {
		t.Errorf("binary = %s", server.Binary)
	}
	// scripts run anywhere
	_, server = binaryRepo(t, usesBinary, map[string]string{"srv/bin/srv": "#!/bin/sh\n"})
	if server.Binary == "" || server.Binaries["*/*"] != server.Binary {
		t.Errorf("script: %q %v", server.Binary, server.Binaries)
	}
	// another system's binary is never used here, whatever its name
	for _, rel := range []string{"srv/bin/srv", "srv/bin/srv-" + osArch, "srv/bin/srv-" + runtime.GOOS + "-universal"} {
		_, server = binaryRepo(t, usesBinary, map[string]string{rel: foreign()})
		if server.Binary != "" {
			t.Errorf("%s: foreign binary used", rel)
		}
	}
	// dist/ is not searched for servers that do not run $BINARY
	_, server = binaryRepo(t, `{"settings": {"command": "node"}}`, map[string]string{"srv/dist/srv": native()})
	if server.Binary != "" {
		t.Errorf("unused binary picked up: %s", server.Binary)
	}
}

func TestManifestBinaries(t *testing.T) {
	isolate(t)
	manifest := func(binaries string) string {
		return `{"settings": {"command": "$BINARY"}, "binaries": ` + binaries + `}`
	}
	files := map[string]string{"srv/bin/srv": native(), "artifacts/tool": native(), "artifacts/other": foreign()}
	for _, key := range []string{currentSystem(), runtime.GOOS + "/*", "*"} {
		_, server := binaryRepo(t, manifest(`{"`+key+`": "../artifacts/tool"}`), files)
		if filepath.Base(server.Binary) != "tool" || server.BinaryProblem != "" {
			t.Errorf("%s: %q, problem %q", key, server.Binary, server.BinaryProblem)
		}
	}
	// the manifest is authoritative: no guessing when it gives nothing usable
	for _, bad := range []string{`{"plan9/mips": "../artifacts/tool"}`, `{"*": "missing"}`, `{"*": "../artifacts/other"}`} {
		_, server := binaryRepo(t, manifest(bad), files)
		if server.Binary != "" || server.BinaryProblem == "" {
			t.Errorf("%s: %q, problem %q", bad, server.Binary, server.BinaryProblem)
		}
		mustDie(t, func() { prepareBinary(server, &cliArgs{}, true) })
		if prepareBinary(server, &cliArgs{}, false) {
			t.Error("unusable server not skipped")
		}
	}
	for _, bad := range []string{`["x"]`, `{"*": "../../outside"}`, `{"*": "/bin/sh"}`, `{"*": 3}`} {
		mustDie(t, func() { binaryRepo(t, manifest(bad), files) })
	}
}

// answering makes the prompts read the given answers.
func answering(t *testing.T, answers ...string) *int {
	t.Helper()
	asked := 0
	oldCan, oldAsk := canAsk, askLine
	canAsk = func() bool { return true }
	askLine = func(string) string {
		if asked >= len(answers) {
			t.Fatal("asked too many times")
		}
		asked++
		return answers[asked-1]
	}
	t.Cleanup(func() { canAsk, askLine = oldCan, oldAsk })
	return &asked
}

func TestChooseBinary(t *testing.T) {
	isolate(t)
	root, server := binaryRepo(t, usesBinary, map[string]string{"srv/tools/one": native(), "srv/tools/two": foreign()})
	if server.Binary != "" {
		t.Fatalf("guessed %s", server.Binary)
	}
	old := canAsk
	canAsk = func() bool { return false }
	mustDie(t, func() { prepareBinary(server, &cliArgs{}, true) })
	if prepareBinary(server, &cliArgs{}, false) {
		t.Error("not skipped without a terminal")
	}
	canAsk = old

	asked := answering(t, "x", "9", "2", "1") // two is foreign: refused
	if prepareBinary(server, &cliArgs{dryRun: true}, true) || *asked != 0 {
		t.Error("a dry run asked")
	}
	if !prepareBinary(server, &cliArgs{}, true) || filepath.Base(server.Binary) != "one" || *asked != 4 {
		t.Fatalf("binary %q after %d answers", server.Binary, *asked)
	}
	// the next discovery uses the saved choice, until asked to choose again
	server = discoverServer(t, root)
	if filepath.Base(server.Binary) != "one" || !prepareBinary(server, &cliArgs{}, true) {
		t.Errorf("choice not reused: %q", server.Binary)
	}
	writeFile(t, filepath.Join(root, "srv", "tools", "another"), native())
	answering(t, "1")
	if !prepareBinary(server, &cliArgs{chooseBinary: true}, true) || filepath.Base(server.Binary) != "another" {
		t.Errorf("not chosen again: %q", server.Binary)
	}
	// a choice whose file is gone is ignored
	os.Remove(server.Binary)
	if server = discoverServer(t, root); server.Binary != "" {
		t.Errorf("stale choice: %q", server.Binary)
	}
	answering(t, "")
	mustDie(t, func() { prepareBinary(server, &cliArgs{}, true) })
}

func TestStashWildcards(t *testing.T) {
	isolate(t)
	_, server := binaryRepo(t, `{"settings": {"command": "$BINARY"}, "binaries": {"linux/*": "a", "*": "b"}}`,
		map[string]string{"srv/a": "linux", "srv/b": "any"})
	stashBinaries(server)
	if readFile(stashedBinary("srv", "linux", "arm64")) != "linux" || readFile(stashedBinary("srv", "plan9", "mips")) != "any" {
		t.Error("wildcard stash lookup wrong")
	}
}

func TestSyncCarriesBinaryChoices(t *testing.T) {
	src, dst := newHost(t, "codex"), newHost(t, "codex")
	const repo = "https://github.com/o/r"
	src.use()
	bin := src.path(".local/bin/srv")
	writeFile(t, bin, "native")
	cfg := mcpConfigPath("codex", "global", "")
	writeServer("claude-code", cfg, "srv", map[string]any{"command": resolve(bin)})
	saveState(&stateData{Version: loadState().Version, Installs: []installEntry{{Kind: "mcp", Name: "srv", Platform: "codex",
		Scope: "global", Source: repo, ConfigPath: resolve(cfg), BinaryPath: resolve(bin)}}})
	saveChoice(choiceKey(repo, "srv"), "linux/amd64", "srv/tools/one")
	saveChoice(choiceKey(repo, "unrelated"), "linux/amd64", "x")
	bundle := export(src, dst, "mcp")
	plan := apply(dst, bundle, modeMerge, false)
	dst.use()
	got := loadConfig().Binaries
	if len(got) != 1 || got[repo+"#srv"]["linux/amd64"] != "srv/tools/one" {
		t.Errorf("choices = %v", got)
	}
	if !strings.Contains(strings.Join(plan.Changes, ";"), "binary choice for MCP server srv") {
		t.Errorf("not in the plan: %v", plan.Changes)
	}
	if plan = apply(dst, bundle, modeMerge, false); len(plan.Changes) != 0 {
		t.Errorf("second sync changes %v", plan.Changes)
	}
	// update leaves servers the target does not have alone
	other := newHost(t, "codex")
	apply(other, bundle, modeUpdate, false)
	other.use()
	if len(loadConfig().Binaries) != 0 {
		t.Error("update saved a choice for an absent server")
	}
}

func TestSyncRejectsUnsafeChoices(t *testing.T) {
	src, dst := newHost(t, "codex"), newHost(t, "codex")
	for _, c := range []binaryChoice{
		{"https://github.com/o/r", "srv", "linux/amd64", "../../etc/passwd"},
		{"https://github.com/o/r", "srv", "linux", "x"},
		{"https://github.com/o/r", "../srv", "linux/amd64", "x"},
		{"/home/x", "srv", "linux/amd64", "x"},
		{"ext::sh -c x", "srv", "linux/amd64", "x"},
	} {
		src.use()
		m := buildExport(syncSelection{Kinds: []string{"mcp"}, Target: runtimeInfo{OS: runtime.GOOS, Arch: runtime.GOARCH, Agents: dst.agents}})
		m.Choices = []binaryChoice{c}
		dst.use()
		pl := &planner{plan: &syncPlan{}, mode: modeMerge}
		pl.planChoices(m, loadState())
		if len(pl.plan.ops) != 0 {
			t.Errorf("accepted %+v", c)
		}
	}
}

func TestUnknownManifestFieldsWarn(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, manifestName), `{"future": 1, "skills": {}}`)
	writeFile(t, filepath.Join(root, "skills", "s", "SKILL.md"), skillMD("s"))
	writeFile(t, filepath.Join(root, "skills", "s", manifestName),
		`{"install": [], "platforms": ["vim", "cursor"], "files": [{"from": "SKILL.md", "mode": 1, "platforms": ["vim"], "to": "$HOME/x"}]}`)
	writeFile(t, filepath.Join(root, "srv", manifestName), `{"settings": {"command": "x"}, "platforms": ["vim"], "future": {}}`)
	skills, mcps := discover(root, "", root)
	if len(skills) != 1 || strings.Join(skills[0].Platforms, ",") != "grok" {
		t.Fatalf("skills = %+v", skills)
	}
	// only unknown platforms means none, not all
	if len(mcps) != 1 || len(platformsForMcp(mcps[0], nil, false)) != 0 {
		t.Fatalf("mcps = %+v", mcps)
	}
}

func TestManifestVersion(t *testing.T) {
	isolate(t)
	oldVersion := version
	t.Cleanup(func() { version, skipManifestVersion = oldVersion, false })
	repo := func(v string) func() {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, manifestName), `{"aitoolsVersion": `+v+`}`)
		writeFile(t, filepath.Join(root, "skills", "s", "SKILL.md"), skillMD("s"))
		return func() {
			if skills, _ := discover(root, "", root); len(skills) != 1 {
				t.Errorf("%s: skills = %v", v, skills)
			}
		}
	}
	version = "0.3.0"
	for _, v := range []string{`"0.3"`, `"0.3.0"`, `"0.2.9"`, `"soon"`, `7`} {
		repo(v)()
	}
	for _, v := range []string{`"0.4"`, `"0.3.1"`, `"1.0.0"`} {
		mustDie(t, repo(v))
	}
	skipManifestVersion = true
	repo(`"9.0.0"`)()
	skipManifestVersion = false
	version = "dev"
	repo(`"9.0.0"`)()
}

func TestBinaryFlags(t *testing.T) {
	validate(parseArgs([]string{"install", "srv", "--choose-binary", "--no-version-check"}))
	for _, argv := range [][]string{
		{"install", "--all", "--choose-binary"}, {"list", "--choose-binary"}, {"self-update", "--no-version-check"},
	} {
		mustDie(t, func() { validate(parseArgs(argv)) })
	}
}

// Repositories may ship binaries without execute bits; installed, stashed,
// and synced copies get them.
func TestBinariesAreMadeExecutable(t *testing.T) {
	src, dst := newHost(t, "codex"), newHost(t, "codex")
	src.use()
	_, server := binaryRepo(t, usesBinary, map[string]string{"srv/bin/srv-" + runtime.GOOS + "-" + runtime.GOARCH: native()})
	bin := src.path(".local/bin/srv")
	copyBinary(server, bin, false, "installed")
	stashed := stashedBinary("srv", runtime.GOOS, runtime.GOARCH)
	if isExecutable(server.Binary) || !isExecutable(bin) || !isExecutable(stashed) {
		t.Fatal("wrong execute bits after install")
	}
	cfg := mcpConfigPath("codex", "global", "")
	writeServer("claude-code", cfg, "srv", map[string]any{"command": resolve(bin)})
	data := loadState()
	data.Installs = append(data.Installs, installEntry{Kind: "mcp", Name: "srv", Platform: "codex", Scope: "global",
		ConfigPath: resolve(cfg), BinaryPath: resolve(bin)})
	saveState(data)
	os.Chmod(bin, 0o644) // as sent by a host with the wrong mode
	os.Chmod(stashed, 0o644)
	bundle := export(src, dst, "mcp")
	apply(dst, bundle, modeMerge, false)
	dst.use()
	got := dst.path(".local/bin/srv")
	if !isExecutable(got) || !isExecutable(stashedBinary("srv", runtime.GOOS, runtime.GOARCH)) {
		t.Error("synced binaries not executable")
	}
	// a copy that lost the bits is repaired
	os.Chmod(got, 0o644)
	if plan := apply(dst, bundle, modeMerge, false); len(plan.Changes) != 1 || !isExecutable(got) {
		t.Errorf("not repaired: %v", plan.Changes)
	}
}
