package main

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Reading repositories through the git command, with the user's credentials:
// SSH keys as configured in ~/.ssh/config, or Git's credential helpers for
// https addresses.

const gitTimeout = 10 * time.Minute

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// gitRepo is a temporary bare repository that objects are fetched into.
type gitRepo struct{ git, dir string }

func newGitRepo() gitRepo {
	git, err := exec.LookPath("git")
	if err != nil {
		die("git is required to read private repositories and other Git hosts")
	}
	dir, err := os.MkdirTemp("", "aitools-git-")
	if err != nil {
		die("cannot create a temporary directory: %v", err)
	}
	r := gitRepo{git, dir}
	if _, err := r.run("init", "-q", "--bare"); err != nil {
		r.close()
		die("git init failed: %v", err)
	}
	return r
}

func (r gitRepo) close() { os.RemoveAll(r.dir) }

func (r gitRepo) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.git, append([]string{"-C", r.dir}, args...)...)
	for _, kv := range os.Environ() {
		// set inside Git hooks, where they point at another repository
		switch name, _, _ := strings.Cut(kv, "="); name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR",
			"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX", "LC_ALL":
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https:http:ssh:file")
	return cmd
}

type gitError struct{ msg string }

func (e *gitError) Error() string { return e.msg }

func (r gitRepo) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := r.command(ctx, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", &gitError{gitFailure(stderr.String(), err)}
	}
	return string(out), nil
}

// gitFailure picks the line of Git's output that names the cause.
func gitFailure(stderr string, err error) string {
	var first string
	for _, line := range strings.Split(stderr, "\n") {
		line = cleanText(line)
		if line == "" || strings.HasPrefix(line, "Warning:") || strings.HasPrefix(line, "warning:") ||
			strings.HasPrefix(line, "remote:") && strings.Trim(line, "remote: ") == "" {
			continue
		}
		if first == "" {
			first = line
		}
		if strings.Contains(line, "ermission denied") || strings.Contains(line, "not found") ||
			strings.Contains(line, "verification failed") || strings.Contains(line, "Could not resolve") {
			return line
		}
	}
	if first == "" {
		return err.Error()
	}
	return first
}

// network adds settings for commands that contact the host. Without a
// terminal, ssh must fail instead of waiting for a passphrase.
func (r gitRepo) network(args ...string) (string, error) {
	if !isTTY(os.Stdin) && os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
		if custom, _ := r.run("config", "core.sshCommand"); strings.TrimSpace(custom) == "" {
			args = append([]string{"-c", "core.sshCommand=ssh -o BatchMode=yes"}, args...)
		}
	}
	return r.run(args...)
}

// head returns the default branch and its commit, or those of ref.
func (r gitRepo) head(address, ref string) (branch, commit string, err error) {
	if commitSHA.MatchString(ref) {
		return ref, ref, nil
	}
	if ref != "" {
		out, err := r.network("ls-remote", "--", address, "refs/heads/"+ref, "refs/tags/"+ref, "refs/tags/"+ref+"^{}")
		if err != nil {
			return "", "", err
		}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			sha, name, _ := strings.Cut(line, "\t")
			// a branch wins over a tag, and an annotated tag's commit over the tag
			if commit == "" || strings.HasSuffix(name, "^{}") && !strings.HasPrefix(branch, "refs/heads/") {
				branch, commit = name, sha
			}
		}
		if commit == "" {
			return "", "", &gitError{"no branch or tag named " + ref}
		}
		return ref, commit, nil
	}
	out, err := r.network("ls-remote", "--symref", "--", address, "HEAD")
	if err != nil {
		return "", "", err
	}
	for _, line := range strings.Split(out, "\n") {
		left, name, _ := strings.Cut(line, "\t")
		if name != "HEAD" {
			continue
		}
		if b, ok := strings.CutPrefix(left, "ref: refs/heads/"); ok {
			branch = b
		} else {
			commit = left
		}
	}
	if commit == "" {
		return "", "", &gitError{"the repository is empty"}
	}
	return branch, commit, nil
}

// export writes the files of a commit into dir. Their modification time is the
// commit's, as in the archives that the hosts serve.
func (r gitRepo) export(address, ref, commit, dir string) error {
	want := "HEAD"
	if ref != "" {
		want = ref
	}
	_, err := r.network("fetch", "-q", "--depth", "1", "--no-tags", "--", address, commit)
	if err != nil {
		// some servers only serve branches and tags
		if _, err = r.network("fetch", "-q", "--depth", "1", "--no-tags", "--", address, want); err != nil {
			return err
		}
		commit = "FETCH_HEAD^{commit}"
	}
	out, err := r.run("rev-parse", "--verify", "-q", commit)
	if err != nil {
		return err
	}
	commit = strings.TrimSpace(out)

	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := r.command(ctx, "-c", "tar.umask=0022", "archive", "--format=tar", "--prefix=repo/", commit)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	failed := attempt(func() { extractTarball(pipe, dir) })
	if failed != nil {
		cancel()
	}
	if err := cmd.Wait(); err != nil && failed == nil {
		return &gitError{gitFailure(stderr.String(), err)}
	}
	if failed != nil {
		return failed
	}
	return nil
}

const maxSubmoduleDepth = 8

// exportSubmodules adds the submodules of commit to its exported files in dir.
// Only submodules on the repository's own host are read, so a repository
// cannot make ssh offer the user's keys to a host of its choosing.
func (r gitRepo) exportSubmodules(address, commit, dir string, depth int) {
	modules := filepath.Join(dir, ".gitmodules")
	if depth > maxSubmoduleDepth || !isFile(modules) || isSymlink(modules) {
		return
	}
	config, err := r.run("config", "-z", "-f", modules, "--get-regexp", `^submodule\..*\.(path|url)$`)
	tree, treeErr := r.run("ls-tree", "-r", "-z", commit)
	if err != nil || treeErr != nil {
		return
	}
	urls, paths := map[string]string{}, map[string]string{}
	for _, entry := range strings.Split(config, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		key = strings.TrimPrefix(key, "submodule.")
		if name, ok := strings.CutSuffix(key, ".url"); ok {
			urls[name] = value
		} else if name, ok := strings.CutSuffix(key, ".path"); ok {
			paths[value] = name
		}
	}
	for _, line := range strings.Split(tree, "\x00") {
		info, p, _ := strings.Cut(line, "\t")
		fields := strings.Fields(info)
		if len(fields) != 3 || fields[0] != "160000" {
			continue
		}
		dest := filepath.Join(dir, filepath.FromSlash(p))
		raw := urls[paths[p]]
		if raw == "" || !isInside(resolve(dest), resolve(dir)) {
			continue
		}
		subURL := submoduleURL(address, raw)
		var src *Source
		if failed := attempt(func() { src = parseSource(subURL) }); failed != nil || src.Kind != "remote" {
			warn("submodule %s: unsupported address %s; skipped", cleanText(p), cleanText(raw))
			continue
		}
		if addressHost(src.gitAddresses()[0]) != addressHost(address) {
			warn("submodule %s is on another host (%s); skipped", cleanText(p), src.URL)
			continue
		}
		if err := exportSubmodule(src, fields[2], dest, depth); err != nil {
			warn("submodule %s: %v; skipped", cleanText(p), err)
		}
	}
}

func exportSubmodule(src *Source, commit, dest string, depth int) (err error) {
	for _, address := range src.gitAddresses() {
		err = func() error {
			sub := newGitRepo()
			defer sub.close()
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			if err := sub.export(address, commit, commit, dest); err != nil {
				return err
			}
			sub.exportSubmodules(address, commit, dest, depth+1)
			return nil
		}()
		if err == nil {
			return nil
		}
	}
	return err
}

// submoduleURL resolves the ./ and ../ forms against the parent's address.
func submoduleURL(parent, raw string) string {
	if !strings.HasPrefix(raw, "./") && !strings.HasPrefix(raw, "../") {
		return raw
	}
	base := strings.TrimSuffix(parent, "/")
	for {
		if rest, ok := strings.CutPrefix(raw, "./"); ok {
			raw = rest
		} else if rest, ok := strings.CutPrefix(raw, "../"); ok {
			raw = rest
			i := strings.LastIndexAny(base, "/:")
			if i == -1 {
				return raw
			}
			if base[i] == ':' {
				return base[:i+1] + raw
			}
			base = base[:i]
		} else {
			return base + "/" + raw
		}
	}
}

// addressHost returns the real host name of a Git address: ssh host aliases
// are looked up in ~/.ssh/config.
func addressHost(address string) string {
	if m := scpLike.FindStringSubmatch(address); m != nil {
		return sshHostName(m[2])
	}
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	if u.Scheme == "ssh" {
		return sshHostName(u.Hostname())
	}
	return strings.ToLower(u.Hostname())
}

func sshHostName(host string) string {
	if strings.HasPrefix(host, "-") {
		return host
	}
	out, err := exec.Command("ssh", "-G", "--", host).Output()
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if name, ok := strings.CutPrefix(line, "hostname "); ok {
				return strings.ToLower(strings.TrimSpace(name))
			}
		}
	}
	return strings.ToLower(host)
}
