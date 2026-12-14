package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// isolate points every aitools location at temporary directories.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("CODEX_HOME", "")
	t.Setenv("GROK_HOME", "")
	trashRun.started = false
	t.Cleanup(func() { trashRun.started = false })
	return home
}

func readManifest(t *testing.T) trashManifest {
	t.Helper()
	var m trashManifest
	raw, err := os.ReadFile(filepath.Join(trashDir(), "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// --- trash ---------------------------------------------------------------------

func TestTrashKeepsOneRun(t *testing.T) {
	home := isolate(t)
	first := filepath.Join(home, "a.txt")
	writeFile(t, first, "one")
	trashPath(first)
	if present(first) {
		t.Fatal("file still present")
	}
	if got := readManifest(t); len(got.Items) != 1 || got.Items[0].Original != first || got.Items[0].Reason != "removed" {
		t.Fatalf("manifest = %+v", got)
	}

	// next run: the first use empties the previous trash
	trashRun.started = false
	second := filepath.Join(home, "dir")
	writeFile(t, filepath.Join(second, "b.txt"), "two")
	trashPath(second)
	m := readManifest(t)
	if len(m.Items) != 1 || m.Items[0].Kind != "dir" {
		t.Fatalf("manifest = %+v", m)
	}
	if !isFile(filepath.Join(m.Items[0].Stored, "b.txt")) {
		t.Error("directory contents not kept")
	}
	entries, _ := os.ReadDir(filepath.Join(trashDir(), "items"))
	if len(entries) != 1 {
		t.Errorf("previous run's items survive: %d entries", len(entries))
	}
}

func TestRunWithoutDeletionsKeepsTrash(t *testing.T) {
	home := isolate(t)
	f := filepath.Join(home, "a.txt")
	writeFile(t, f, "one")
	trashPath(f)
	trashRun.started = false
	// a run that never touches the trash leaves it alone
	if len(readManifest(t).Items) != 1 {
		t.Fatal("trash emptied by a run that deleted nothing")
	}
}

func TestWriteKeptSavesPreviousVersionOnce(t *testing.T) {
	home := isolate(t)
	cfg := filepath.Join(home, ".cursor", "mcp.json")
	writeFile(t, cfg, "v1")
	os.Chmod(cfg, 0o600)
	writeKept(cfg, "v2")
	writeKept(cfg, "v3")
	m := readManifest(t)
	if len(m.Items) != 1 || m.Items[0].Reason != "replaced" {
		t.Fatalf("manifest = %+v", m)
	}
	if got, _ := os.ReadFile(m.Items[0].Stored); string(got) != "v1" {
		t.Errorf("saved version = %q, want v1", got)
	}
	if st, _ := os.Stat(cfg); st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600 kept", st.Mode().Perm())
	}
	// unchanged content: no write, no trash
	trashRun.started = false
	writeKept(cfg, "v3")
	if trashRun.started {
		t.Error("unchanged write used the trash")
	}
}

// --- JSON with comments ----------------------------------------------------------

func TestStripJSONC(t *testing.T) {
	in := "{\n  // note\n  \"a\": \"x // not a comment\", /* block */\n  \"b\": [1, 2,],\n}\n"
	out, had := stripJSONC(in)
	if !had {
		t.Error("comments not detected")
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, out)
	}
	if v["a"] != "x // not a comment" {
		t.Errorf("string altered: %v", v["a"])
	}
	if _, had := stripJSONC(`{"a": "/* x */"}`); had {
		t.Error("comment inside a string detected")
	}
}

func TestLoadJSONObjectEmptyAndCommented(t *testing.T) {
	home := isolate(t)
	empty := filepath.Join(home, "empty.json")
	writeFile(t, empty, "  \n")
	if got := loadJSONObject(empty); len(got) != 0 {
		t.Errorf("empty file = %v", got)
	}
	commented := filepath.Join(home, "c.json")
	writeFile(t, commented, "{ // c\n \"mcpServers\": {\"x\": {\"command\": \"/x\"},},\n}")
	if !configHasServer(commented, "x") {
		t.Error("server in commented file not found")
	}
	rewriteCommented = false
	mustDie(t, func() { writeJSONServer(commented, "y", map[string]any{"command": "/y"}) })
	rewriteCommented = true
	defer func() { rewriteCommented = false }()
	writeJSONServer(commented, "y", map[string]any{"command": "/y"})
	if !configHasServer(commented, "x") || !configHasServer(commented, "y") {
		t.Error("rewrite lost servers")
	}
}

// --- TOML ------------------------------------------------------------------------

func TestTomlServerTableFull(t *testing.T) {
	text := `# user comment
model = "o3"

[mcp_servers.srv]
command = "/bin/srv"
args = ["--a", "b c"]
startup_timeout_sec = 30
env = { KEY = "v\"q" }

[mcp_servers.srv.headers]
Authorization = "Bearer x"

[mcp_servers.other]
url = "https://x"
`
	table := tomlServerTable(text, "srv")
	if table["command"] != "/bin/srv" || table["startup_timeout_sec"] != int64(30) {
		t.Fatalf("table = %v", table)
	}
	if env := table["env"].(map[string]any); env["KEY"] != `v"q` {
		t.Errorf("env = %v", env)
	}
	// write back and read again: same table, other content kept
	out := removeTomlServer(text, "srv") + "\n" + settingsToToml("srv", table)
	again := tomlServerTable(out, "srv")
	if again["command"] != "/bin/srv" || len(again["args"].([]any)) != 2 ||
		again["headers"].(map[string]any)["Authorization"] != "Bearer x" {
		t.Errorf("round trip = %v", again)
	}
	if !strings.Contains(out, "# user comment") || tomlServerTable(out, "other")["url"] != "https://x" {
		t.Errorf("unrelated content lost:\n%s", out)
	}
}

func TestTomlStringEscapesControl(t *testing.T) {
	got := tomlString("a\nb\tc\x01")
	if got != `"a\nb\tc\u0001"` {
		t.Errorf("tomlString = %s", got)
	}
	if v := tomlServerTable("[mcp_servers.s]\nk = "+got+"\n", "s")["k"]; v != "a\nb\tc\x01" {
		t.Errorf("parsed back = %q", v)
	}
}

func TestTomlParseErrorNamesFile(t *testing.T) {
	home := isolate(t)
	cfg := filepath.Join(home, ".codex", "config.toml")
	writeFile(t, cfg, "[mcp_servers.x\n")
	defer func() {
		r := recover()
		ue, ok := r.(*userError)
		if !ok || !strings.Contains(ue.msg, "config.toml") {
			t.Fatalf("got %v", r)
		}
	}()
	configHasServer(cfg, "x")
}

// --- runtime binaries ---------------------------------------------------------------

func TestRuntimeBinaryPreferred(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "bin", "srv"), "legacy")
	if got := runtimeBinary(dir, "srv"); filepath.Base(got) != "srv" {
		t.Errorf("legacy only: %s", got)
	}
	own := runtimeBinaryName("srv", runtime.GOOS, runtime.GOARCH)
	writeFile(t, filepath.Join(dir, "bin", own), "native")
	writeFile(t, filepath.Join(dir, "bin", "srv-plan9-mips"), "other")
	if got := runtimeBinary(dir, "srv"); filepath.Base(got) != own {
		t.Errorf("got %s, want %s", got, own)
	}
	if got := runtimeBinary(t.TempDir(), "srv"); got != "" {
		t.Errorf("no binary: %s", got)
	}
}

func TestDiscoverRuntimeBinaryOnly(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "srv", manifestName), `{"settings": {"command": "$BINARY"}}`)
	writeFile(t, filepath.Join(root, "srv", "bin", runtimeBinaryName("srv", runtime.GOOS, runtime.GOARCH)), "x")
	_, mcps := discover(root, root)
	if len(mcps) != 1 || mcps[0].Binary == "" {
		t.Fatalf("mcps = %+v", mcps)
	}
}

// --- versions and self-update --------------------------------------------------------

func TestSemver(t *testing.T) {
	a, ok := parseSemver("v1.2.3")
	if !ok || a != (semver{1, 2, 3}) {
		t.Fatalf("parse = %v %v", a, ok)
	}
	for _, bad := range []string{"dev", "dev (abc)", "1.2", "1.2.x", ""} {
		if _, ok := parseSemver(bad); ok {
			t.Errorf("parseSemver(%q) accepted", bad)
		}
	}
	b, _ := parseSemver("1.2.9")
	c, _ := parseSemver("1.3.0")
	if !a.compatible(b) || a.compatible(c) || a.compare(b) >= 0 || c.compare(b) <= 0 {
		t.Error("compare/compatible wrong")
	}
}

func fakeRelease(t *testing.T, ver string, binary []byte, corrupt bool) {
	t.Helper()
	asset := "aitools-" + runtime.GOOS + "-" + runtime.GOARCH
	sum := sha256.Sum256(binary)
	hash := hex.EncodeToString(sum[:])
	if corrupt {
		hash = strings.Repeat("0", 64)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			w.Write([]byte(`{"tag_name": "v` + ver + `"}`))
		case "/download/v" + ver + "/" + asset:
			w.Write(binary)
		case "/download/v" + ver + "/checksums.txt":
			w.Write([]byte(hash + "  " + asset + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	oldBase, oldAPI := releaseBaseURL, releaseAPIURL
	releaseBaseURL, releaseAPIURL = srv.URL, srv.URL+"/latest"
	t.Cleanup(func() { releaseBaseURL, releaseAPIURL = oldBase, oldAPI })
}

func TestSelfUpdateReplacesCopy(t *testing.T) {
	home := isolate(t)
	copyPath := filepath.Join(home, ".local", "bin", "aitools")
	writeFile(t, copyPath, "old")
	fakeRelease(t, "9.9.9", []byte("new-binary"), false)
	oldVersion := version
	version = "0.1.0"
	defer func() { version = oldVersion }()
	cmdSelfUpdate(&cliArgs{command: "self-update"})
	if got, _ := os.ReadFile(copyPath); string(got) != "new-binary" {
		t.Errorf("copy = %q", got)
	}
	if st, _ := os.Stat(copyPath); st.Mode().Perm()&0o100 == 0 {
		t.Error("not executable")
	}
}

func TestSelfUpdateRejectsBadChecksum(t *testing.T) {
	home := isolate(t)
	copyPath := filepath.Join(home, "bin", "aitools")
	writeFile(t, copyPath, "old")
	fakeRelease(t, "9.9.9", []byte("new-binary"), true)
	mustDie(t, func() { cmdSelfUpdate(&cliArgs{command: "self-update"}) })
	if got, _ := os.ReadFile(copyPath); string(got) != "old" {
		t.Error("copy replaced despite checksum mismatch")
	}
}

func TestSelfUpdateNoDowngrade(t *testing.T) {
	home := isolate(t)
	copyPath := filepath.Join(home, "bin", "aitools")
	writeFile(t, copyPath, "old")
	fakeRelease(t, "0.1.0", []byte("older"), false)
	oldVersion := version
	version = "0.5.0"
	defer func() { version = oldVersion }()
	cmdSelfUpdate(&cliArgs{command: "self-update"})
	if got, _ := os.ReadFile(copyPath); string(got) != "old" {
		t.Error("downgraded without an explicit version")
	}
	// an explicit version installs exactly that
	cmdSelfUpdate(&cliArgs{command: "self-update", names: []string{"0.1.0"}})
	if got, _ := os.ReadFile(copyPath); string(got) != "older" {
		t.Error("explicit version not installed")
	}
}

func chmodX(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}
