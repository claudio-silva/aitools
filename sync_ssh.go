package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// The remote side of a sync is reached with the system ssh, so keys, agents,
// jump hosts, aliases, and control sockets all come from the user's OpenSSH
// configuration. aitools only passes user, host, and port.

type endpoint struct {
	User, Host, Port string
}

func (e endpoint) String() string {
	host := e.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if e.User != "" {
		host = e.User + "@" + host
	}
	if e.Port != "" {
		host += ":" + e.Port
	}
	return host
}

// parseEndpoint accepts [user@]host[:port], with IPv6 literals in brackets:
// [user@][addr][:port].
func parseEndpoint(s string) endpoint {
	var e endpoint
	rest := s
	if user, host, ok := strings.Cut(s, "@"); ok {
		if user == "" {
			die("%q: the user before @ is empty", s)
		}
		e.User, rest = user, host
	}
	if strings.HasPrefix(rest, "[") {
		end := strings.Index(rest, "]")
		if end < 0 {
			die("%q: missing ] after the IPv6 address", s)
		}
		e.Host = rest[1:end]
		rest = rest[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				die("%q: unexpected text after ]", s)
			}
			e.Port = rest[1:]
		}
	} else {
		host, port, hasPort := strings.Cut(rest, ":")
		if hasPort && strings.Contains(port, ":") {
			die("%q: write IPv6 addresses in brackets, e.g. [::1]:22", s)
		}
		e.Host = host
		if hasPort {
			e.Port = port
		}
	}
	if e.Host == "" || strings.HasPrefix(e.Host, "-") || strings.ContainsAny(e.Host, " \t\n/\\'\"`$") {
		die("%q is not a valid host", s)
	}
	if e.User != "" && (strings.HasPrefix(e.User, "-") || strings.ContainsAny(e.User, " \t\n/\\'\"`$:")) {
		die("%q is not a valid user", e.User)
	}
	if e.Port != "" {
		n, err := strconv.Atoi(e.Port)
		if err != nil || n < 1 || n > 65535 {
			die("%q: the port must be a number from 1 to 65535", s)
		}
	}
	return e
}

// shQuote quotes a value for POSIX sh.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// sshCommand is the ssh program; a variable so tests can substitute a fake.
var sshCommand = "ssh"

// sshArgs builds the ssh argument list. The remote command is a single
// `sh -c '<script>'` string, so whatever the login shell (bash, zsh, fish),
// the script itself always runs in POSIX sh.
func sshArgs(e endpoint, script string) []string {
	var args []string
	if e.Port != "" {
		args = append(args, "-p", e.Port)
	}
	if e.User != "" {
		args = append(args, "-l", e.User)
	}
	return append(args, "--", e.Host, "sh -c "+shQuote(script))
}

// peerScript runs `aitools sync-peer <args>` on the remote host.
func peerScript(args ...string) string {
	return aitoolsScript(append([]string{"sync-peer"}, args...)...)
}

// aitoolsScript runs `aitools <args>` on the remote host, finding the binary
// even when a non-interactive session lacks ~/.local/bin on PATH.
func aitoolsScript(args ...string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shQuote(a)
	}
	return `p=$(command -v aitools 2>/dev/null)
if [ -z "$p" ]; then
  for c in "$HOME/.local/bin/aitools" "$HOME/bin/aitools"; do
    if [ -x "$c" ]; then p=$c; break; fi
  done
fi
if [ -z "$p" ]; then echo "aitools-sync: peer not found" >&2; exit 127; fi
exec "$p" ` + strings.Join(quoted, " ")
}

var (
	errPeerMissing = errors.New("aitools is not installed on the remote host")
	errPeerOld     = errors.New("the remote aitools has no sync support")
)

// remoteRun runs script over ssh. Remote stderr is shown live (and kept for
// error messages) unless quiet.
func remoteRun(e endpoint, script string, stdin io.Reader, stdout io.Writer, quiet bool) error {
	cmd := exec.Command(sshCommand, sshArgs(e, script)...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	var stderr bytes.Buffer
	if quiet {
		cmd.Stderr = &stderr
	} else {
		cmd.Stderr = io.MultiWriter(&stderr, os.Stderr)
	}
	err := cmd.Run()
	if err == nil {
		return nil
	}
	text := stderr.String()
	switch {
	case strings.Contains(text, "aitools-sync: peer not found"):
		return errPeerMissing
	case strings.Contains(text, "unknown command sync-peer"):
		return errPeerOld
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 255 {
		return fmt.Errorf("cannot connect to %s: %s", e, strings.TrimSpace(text))
	}
	if errors.As(err, &exit) {
		msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lastLine(text)), "error: "))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("on %s: %s", e, msg)
	}
	return fmt.Errorf("cannot run ssh: %v", err)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

type helloInfo struct {
	Version string   `json:"version"`
	OS      string   `json:"os"`
	Arch    string   `json:"arch"`
	Host    string   `json:"host"`
	User    string   `json:"user"`
	UID     int      `json:"uid"`
	Agents  []string `json:"agents"`
}

func remoteHello(e endpoint) (*helloInfo, error) {
	var out bytes.Buffer
	if err := remoteRun(e, peerScript("hello"), nil, &out, true); err != nil {
		return nil, err
	}
	var h helloInfo
	if err := json.Unmarshal(out.Bytes(), &h); err != nil {
		return nil, fmt.Errorf("unexpected reply from aitools on %s", e)
	}
	return &h, nil
}

const installScriptURL = "https://raw.githubusercontent.com/" + releaseRepo + "/main/install.sh"

// bootstrapPeer installs aitools for the remote user with the release
// installer. Never sudo: it installs into ~/.local/bin or ~/bin.
func bootstrapPeer(e endpoint) error {
	env := ""
	if v, ok := parseSemver(version); ok {
		env = "AITOOLS_VERSION=" + v.String() + " "
	}
	script := `PATH="$HOME/.local/bin:$HOME/bin:$PATH"; export PATH
command -v curl >/dev/null 2>&1 || { echo "error: bootstrapping needs curl on the remote host" >&2; exit 1; }
curl -fsSL ` + shQuote(installScriptURL) + ` | ` + env + `sh`
	fmt.Printf("installing aitools on %s\n", e)
	return remoteRun(e, script, nil, os.Stdout, false)
}

// updatePeer runs `aitools self-update <version>` on the remote host.
func updatePeer(e endpoint, v semver) error {
	script := aitoolsScript("self-update", v.String())
	fmt.Printf("updating aitools on %s to %s\n", e, v)
	return remoteRun(e, script, nil, os.Stdout, false)
}

// connectPeer says hello, installing or updating the peer when allowed, and
// enforces version compatibility.
func connectPeer(e endpoint, bootstrap, autoUpdate, dryRun bool) *helloInfo {
	h, err := remoteHello(e)
	if errors.Is(err, errPeerMissing) {
		switch {
		case dryRun:
			die("aitools is not installed on %s; a real run with --bootstrap would install it", e)
		case !bootstrap:
			die("aitools is not installed on %s; rerun with --bootstrap to install it there", e)
		}
		if err := bootstrapPeer(e); err != nil {
			die("%v", err)
		}
		h, err = remoteHello(e)
	}
	if errors.Is(err, errPeerOld) {
		die("aitools on %s is too old for sync; run `aitools self-update` there (or rerun with --auto-update after updating it once by hand)", e)
	}
	if err != nil {
		die("%v", err)
	}
	ours, okOurs := parseSemver(version)
	theirs, okTheirs := parseSemver(h.Version)
	if autoUpdate && !okOurs {
		die("--auto-update needs a release build of aitools; this is %s", versionString())
	}
	if !okOurs || !okTheirs {
		warn("skipping the version check: local aitools %s, remote %s", versionString(), h.Version)
		return h
	}
	if ours.compatible(theirs) {
		return h
	}
	if theirs.compare(ours) > 0 {
		die("aitools on %s is %s, newer than this %s; run `aitools self-update` here", e, theirs, ours)
	}
	if dryRun {
		die("aitools on %s is %s and this is %s; a real run with --auto-update would update it", e, theirs, ours)
	}
	if !autoUpdate {
		die("aitools on %s is %s and this is %s; rerun with --auto-update, or run `aitools self-update %s` there", e, theirs, ours, ours)
	}
	if err := updatePeer(e, ours); err != nil {
		die("%v", err)
	}
	h, err = remoteHello(e)
	if err != nil {
		die("%v", err)
	}
	if v, ok := parseSemver(h.Version); !ok || !v.compatible(ours) {
		die("aitools on %s is still %s after the update", e, h.Version)
	}
	return h
}
