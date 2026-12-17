package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// agentExecutables are the command names that show a platform's agent is
// installed. The bare `agent` is left out: the name is too generic.
var agentExecutables = map[string][]string{
	"codex":       {"codex"},
	"claude-code": {"claude"},
	"devin":       {"devin"},
	"agy":         {"agy"},
	"grok":        {"grok", "cursor-agent", "cursor", "grok-build"},
}

// classicPlatforms are installed to by default even when their agent is not
// detected, as before agent detection existed. Newer platforms are only
// default targets when their agent is installed, so aitools does not create
// ~/.gemini or ~/.grok for agents the user never installed.
var classicPlatforms = []string{"codex", "claude-code", "devin"}

var agentCache = map[string]bool{}

// agentSystemDirs and agentApps are variables so tests can isolate detection
// from what the machine running them has installed.
var (
	agentSystemDirs = []string{"/usr/local/bin", "/opt/homebrew/bin", "/usr/bin"}
	agentApps       = []string{
		"/Applications/Grok Build.app", "~/Applications/Grok Build.app",
		"/Applications/Cursor.app", "~/Applications/Cursor.app",
	}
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
	if platform == "grok" {
		return grokTerminal() || grokDesktop()
	}
	return detected(platform, func() bool {
		return len(findExecutables(platform, agentExecutables[platform]...)) > 0
	})
}

// detected remembers the result of a detection for the same home and PATH.
func detected(what string, detect func() bool) bool {
	key := what + "\x00" + homeDir() + "\x00" + os.Getenv("PATH")
	if found, ok := agentCache[key]; ok {
		return found
	}
	found := detect()
	agentCache[key] = found
	return found
}

// findExecutables returns where the first of each named executable is.
func findExecutables(platform string, names ...string) []string {
	var found []string
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			found = append(found, path)
			continue
		}
		for _, dir := range agentSearchDirs(platform) {
			if path := filepath.Join(dir, name); isExecutable(path) {
				found = append(found, path)
				break
			}
		}
	}
	return found
}

// grokTerminal reports whether Grok Build's terminal agent is installed.
func grokTerminal() bool {
	return detected("grok terminal", func() bool { return len(findExecutables("grok", "grok")) > 0 })
}

// grokDesktop reports whether Grok Build's desktop app is installed, under
// this name or its former one, Cursor. The former Cursor CLI counts too: both
// read the same folders. The current terminal agent also installs a
// `cursor-agent`, a link to its own executable, which does not count.
func grokDesktop() bool {
	return detected("grok desktop", func() bool {
		if runtime.GOOS == "darwin" {
			for _, app := range agentApps {
				if isDir(expandHome(app)) {
					return true
				}
			}
		}
		if len(findExecutables("grok", "cursor", "grok-build")) > 0 {
			return true
		}
		for _, path := range findExecutables("grok", "cursor-agent") {
			if !strings.HasPrefix(filepath.Base(resolve(path)), "agent-host") {
				return true
			}
		}
		return false
	})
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
