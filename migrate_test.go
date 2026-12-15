package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateDirs(t *testing.T) {
	h := newHost(t, "codex", "claude-code")
	h.use()
	oldPayload := filepath.Join(dataRoot(), legacyName, "mcp", "srv")
	writeFile(t, filepath.Join(oldPayload, "main.py"), "print(1)")
	writeFile(t, filepath.Join(stateRoot(), legacyName, "config.json"), `{"source": "o/r"}`)
	codex := mcpConfigPath("codex", "global", "")
	claude := mcpConfigPath("claude-code", "global", "")
	writeFile(t, codex, "# comment\n[mcp_servers.srv]\ncommand = \"python3\"\nargs = [\""+oldPayload+"/main.py\"]\n")
	writeFile(t, claude, `{"mcpServers": {"srv": {"args": ["`+oldPayload+`/main.py"]}}, "keep": 1}`)
	writeFile(t, filepath.Join(stateRoot(), legacyName, "installs.json"), `{"version": 1, "installs": [
		{"kind": "mcp", "name": "srv", "platform": "codex", "scope": "global", "configPath": "`+codex+`", "serverDir": "`+oldPayload+`"},
		{"kind": "mcp", "name": "srv", "platform": "claude-code", "scope": "global", "configPath": "`+claude+`", "serverDir": "`+oldPayload+`"}]}`)
	migrateDirs()
	if loadConfig().Source != "o/r" || readFile(filepath.Join(serverDir("srv"), "main.py")) != "print(1)" {
		t.Fatal("directories not moved")
	}
	for _, e := range loadState().Installs {
		if e.ServerDir != serverDir("srv") {
			t.Errorf("recorded payload = %s", e.ServerDir)
		}
	}
	for _, p := range []string{codex, claude} {
		text := readFile(p)
		if strings.Contains(text, oldPayload) || !strings.Contains(text, serverDir("srv")+"/main.py") {
			t.Errorf("%s not updated:\n%s", p, text)
		}
	}
	if !strings.HasPrefix(readFile(codex), "# comment\n") {
		t.Error("config rewritten beyond the path")
	}
	// present directories are never overwritten, and a second run does nothing
	os.MkdirAll(filepath.Join(stateRoot(), legacyName), 0o755)
	migrateDirs()
	if loadConfig().Source != "o/r" {
		t.Error("new state replaced")
	}
}
