package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// agentExecutables are the command names that show a platform's agent is
// installed. Cursor's bare `agent` is left out: Grok installs an executable
// with the same name.
var agentExecutables = map[string][]string{
	"cursor":      {"cursor-agent", "cursor"},
	"codex":       {"codex"},
	"claude-code": {"claude"},
	"devin":       {"devin"},
	"agy":         {"agy"},
	"grok":        {"grok"},
}

// classicPlatforms are installed to by default even when their agent is not
// detected, as before agent detection existed. Newer platforms are only
// default targets when their agent is installed, so aitools does not create
// ~/.gemini or ~/.grok for agents the user never installed.
var classicPlatforms = []string{"cursor", "codex", "claude-code", "devin"}

var agentCache = map[string]bool{}

// agentSystemDirs and agentApps are variables so tests can isolate detection
// from what the machine running them has installed.
var (
	agentSystemDirs = []string{"/usr/local/bin", "/opt/homebrew/bin", "/usr/bin"}
	agentApps       = []string{"/Applications/Cursor.app", "~/Applications/Cursor.app"}
)

// agentSearchDirs are searched after PATH: non-interactive shells (cron, ssh
// commands) often lack the user directories agents install into.
func agentSearchDirs(platform string) []string {
	h := homeDir()
	dirs := append([]string{filepath.Join(h, ".local", "bin"), filepath.Join(h, "bin")}, agentSystemDirs...)
	if platform == "grok" {
		dirs = append(dirs, filepath.Join(grokHome(), "bin"))
	}
	return dirs
}

// agentInstalled reports whether platform's agent is installed for this user.
func agentInstalled(platform string) bool {
	key := platform + "\x00" + homeDir() + "\x00" + os.Getenv("PATH")
	if found, ok := agentCache[key]; ok {
		return found
	}
	found := detectAgent(platform)
	agentCache[key] = found
	return found
}

func detectAgent(platform string) bool {
	for _, name := range agentExecutables[platform] {
		if _, err := exec.LookPath(name); err == nil {
			return true
		}
		for _, dir := range agentSearchDirs(platform) {
			if isExecutable(filepath.Join(dir, name)) {
				return true
			}
		}
	}
	if platform == "cursor" && runtime.GOOS == "darwin" {
		for _, app := range agentApps {
			if isDir(expandHome(app)) {
				return true
			}
		}
	}
	return false
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0
}

// installedAgents lists the platforms whose agent is installed, in order.
func installedAgents() []string {
	var out []string
	for _, p := range platformOrder {
		if agentInstalled(p) {
			out = append(out, p)
		}
	}
	return out
}

// defaultPlatform reports whether a tool goes to platform when the user
// names no --platform.
func defaultPlatform(platform string) bool {
	return contains(classicPlatforms, platform) || agentInstalled(platform)
}

func defaultPlatforms(supported []string) []string {
	var out []string
	for _, p := range supported {
		if defaultPlatform(p) {
			out = append(out, p)
		}
	}
	return out
}
