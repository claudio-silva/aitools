//go:build darwin || linux

package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func stateRoot() string {
	if base := os.Getenv("XDG_STATE_HOME"); base != "" {
		return expandHome(base)
	}
	return filepath.Join(homeDir(), ".local", "state")
}

func dataRoot() string {
	if base := os.Getenv("XDG_DATA_HOME"); base != "" {
		return expandHome(base)
	}
	return filepath.Join(homeDir(), ".local", "share")
}

// setupDirs are the directories setup considers for the aitools binary.
func setupDirs() []string {
	h := homeDir()
	return []string{filepath.Join(h, "bin"), filepath.Join(h, ".local", "bin")}
}

// selfExe is the absolute path of the running binary.
func selfExe() string {
	exe, err := os.Executable()
	if err != nil {
		die("cannot locate the running executable: %v", err)
	}
	return resolve(exe)
}

// hiddenPrompt reads a line with echo disabled, like Python's getpass.
// It uses /dev/tty when available so piped stdin still gets a prompt.
func hiddenPrompt(prompt string) string {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		fmt.Fprint(os.Stderr, prompt)
		return readLine(bufio.NewReader(os.Stdin))
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	orig, terr := tcGetAttr(tty.Fd())
	if terr == nil {
		noEcho := *orig
		noEcho.Lflag &^= termiosEcho
		if tcSetAttr(tty.Fd(), &noEcho) == nil {
			defer tcSetAttr(tty.Fd(), orig)
			defer fmt.Fprint(tty, "\n")
		}
	}
	return readLine(bufio.NewReader(tty))
}

func readLine(r *bufio.Reader) string {
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return ""
	}
	return strings.TrimRight(line, "\r\n")
}
