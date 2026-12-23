package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Source is a repository aitools reads tools from: a local directory or a
// remote repository.
type Source struct {
	Raw       string // as typed by the user
	Kind      string // "local" or "remote"
	URL       string // normalized; parseSource(URL) gives the same source
	Host      string // github | gitlab | bitbucket, or git for any other host (remote only)
	RepoPath  string // owner/repo (or group/sub/repo)
	LocalPath string // local only
	Ref       string // branch, tag, or commit; "" for the default branch
	SubPath   string // directory searched for tools; "" for the whole repository
	Address   string // the repository alone: https://host/path, or what git is given
}

type sourceMeta struct {
	URL       string `json:"url"`
	Ref       string `json:"ref,omitempty"`
	Commit    string `json:"commit,omitempty"`
	FetchedAt string `json:"fetchedAt"`
}

var hostPrefixes = map[string]string{
	"@gh/":    "https://github.com/",
	"@bb/":    "https://bitbucket.org/",
	"@gl/":    "https://gitlab.com/",
	"github:": "https://github.com/",
	"gitlab:": "https://gitlab.com/",
}

var knownHosts = map[string]string{
	"github.com": "github", "gitlab.com": "gitlab", "bitbucket.org": "bitbucket",
}

var (
	scpLike   = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_.-]*)@([^:/\s]+):([^\s]+)$`)
	shorthand = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*/[A-Za-z0-9][A-Za-z0-9_./-]*(#\S*)?$`)
	refName   = regexp.MustCompile(`^[^-\s~^:?*\[\\][^\s~^:?*\[\\]*$`)
)

// looksLikeSource reports whether a positional argument is a repo source
// rather than a tool name.
func looksLikeSource(arg string, bareDir bool) bool {
	if arg == "" {
		return false
	}
	for prefix := range hostPrefixes {
		if strings.HasPrefix(arg, prefix) {
			return true
		}
	}
	if strings.HasPrefix(arg, "http://") || strings.HasPrefix(arg, "https://") ||
		strings.HasPrefix(arg, "ssh://") || scpLike.MatchString(arg) {
		return true
	}
	if strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "~") ||
		strings.HasPrefix(arg, ".") {
		return true
	}
	if shorthand.MatchString(arg) {
		return true
	}
	if bareDir && isDir(arg) {
		return true
	}
	return false
}

// parseSource normalizes a source argument into a Source. A remote address may
// end in #ref, or #ref:directory to use only that directory.
func parseSource(arg string) *Source {
	src := &Source{Raw: arg}
	if strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "~") || strings.HasPrefix(arg, ".") {
		return localSource(src)
	}
	address, fragment, _ := strings.Cut(arg, "#")
	src.Ref, src.SubPath, _ = strings.Cut(fragment, ":")
	for prefix, base := range hostPrefixes {
		if strings.HasPrefix(address, prefix) {
			return webSource(src, base+strings.TrimPrefix(address, prefix), true)
		}
	}
	if m := scpLike.FindStringSubmatch(address); m != nil {
		if m[1] == "git" && knownHosts[strings.ToLower(m[2])] != "" {
			return webSource(src, "https://"+m[2]+"/"+strings.TrimPrefix(m[3], "/"), false)
		}
		return gitSource(src, address, m[3])
	}
	if strings.HasPrefix(address, "ssh://") {
		u, err := url.Parse(address)
		if err != nil || u.Hostname() == "" || strings.Trim(u.Path, "/") == "" {
			die("%s: cannot parse repo URL", arg)
		}
		if knownHosts[strings.ToLower(u.Hostname())] != "" && (u.Port() == "" || u.Port() == "22") &&
			(u.User == nil || u.User.Username() == "git") {
			return webSource(src, "https://"+u.Hostname()+u.EscapedPath(), false)
		}
		return gitSource(src, address, u.Path)
	}
	if strings.HasPrefix(address, "http://") || strings.HasPrefix(address, "https://") {
		return webSource(src, address, false)
	}
	if isDir(arg) {
		return localSource(src)
	}
	if shorthand.MatchString(arg) {
		return webSource(src, "https://github.com/"+address, true)
	}
	die("%s is not a repo source (expected a path, URL, or @gh/@bb/@gl prefix)", arg)
	return nil
}

func localSource(src *Source) *Source {
	src.Kind = "local"
	src.LocalPath = resolve(src.Raw)
	src.URL = src.LocalPath
	return src
}

// webSource reads an http(s) address, which may be that of a web page:
// /tree/<ref>/<directory> selects a ref and directory, and any other page
// stands for its repository. In the short forms (owner/repo/directory), what
// follows the repository is a directory.
func webSource(src *Source, rawURL string, short bool) *Source {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		die("%s: cannot parse repo URL", src.Raw)
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	known := knownHosts[host]
	var parts []string
	for _, p := range strings.Split(u.EscapedPath(), "/") {
		if text, err := url.PathUnescape(p); err == nil && p != "" {
			parts = append(parts, text)
		}
	}
	// split the repository from the page
	var page []string
	switch known {
	case "github", "bitbucket":
		if len(parts) > 2 {
			parts, page = parts[:2], parts[2:]
		}
	default: // GitLab, whose groups nest, also on other hosts
		for i, p := range parts {
			if p == "-" {
				parts, page = parts[:i], parts[i+1:]
				break
			}
		}
	}
	if len(parts) < 2 && (known != "" || len(parts) == 0) {
		die("%s: expected an owner/repo URL", src.Raw)
	}
	marker := map[string]string{"bitbucket": "src"}[known]
	if marker == "" {
		marker = "tree"
	}
	switch {
	case short && len(page) > 0 && src.SubPath == "":
		src.SubPath = strings.Join(page, "/")
	case len(page) > 1 && page[0] == marker && src.Ref == "" && src.SubPath == "":
		src.Ref, src.SubPath = page[1], strings.Join(page[2:], "/")
	}
	path := strings.Join(parts, "/")
	if known == "" {
		if _, secret := u.User.Password(); secret {
			die("the address contains a password, which aitools would save; let a Git credential helper provide it instead")
		}
		clean := url.URL{Scheme: u.Scheme, User: u.User, Host: strings.ToLower(u.Host), Path: "/" + path}
		return gitSource(src, clean.String(), path)
	}
	src.Host = known
	src.RepoPath = strings.TrimSuffix(path, ".git")
	src.Address = "https://" + host + "/" + src.RepoPath
	return src.finish()
}

func gitSource(src *Source, address, path string) *Source {
	src.Host = "git"
	src.RepoPath = strings.Trim(strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git"), "/")
	src.Address = strings.TrimSuffix(address, "/")
	return src.finish()
}

// finish checks the ref and directory, and builds the normalized URL.
func (s *Source) finish() *Source {
	s.Kind = "remote"
	if s.Ref != "" && (!refName.MatchString(s.Ref) || strings.Contains(s.Ref, "..")) {
		die("%s: invalid branch, tag, or commit %q", s.Raw, s.Ref)
	}
	if s.SubPath != "" {
		if contains(strings.Split(s.SubPath, "/"), "..") || strings.Contains(s.SubPath, `\`) {
			die("%s: the directory must be inside the repository", s.Raw)
		}
		s.SubPath = strings.Trim(pathpkg.Clean("/"+s.SubPath), "/")
	}
	s.URL = s.Address
	if s.Ref != "" || s.SubPath != "" {
		s.URL += "#" + s.Ref
	}
	if s.SubPath != "" {
		s.URL += ":" + s.SubPath
	}
	return s
}

// gitAddresses lists what to give git for this repository, in order. https
// comes first because it fails without asking anything when Git has no
// credentials for the host, while ssh may ask to trust the host's key.
func (s *Source) gitAddresses() []string {
	if s.Host == "git" {
		return []string{s.Address}
	}
	host := strings.SplitN(s.Address, "/", 4)[2]
	return []string{s.Address + ".git", "git@" + host + ":" + s.RepoPath + ".git"}
}

// cacheKey names the snapshot, which sources that differ only in their
// directory share.
func (s *Source) cacheKey() string {
	id := s.Address
	if s.Ref != "" {
		id += "#" + s.Ref
	}
	sum := sha1.Sum([]byte(id))
	slug := strings.NewReplacer("/", "-", "_", "-", "~", "-", ":", "-").Replace(s.RepoPath)
	return slug + "-" + hex.EncodeToString(sum[:4])
}

func (s *Source) cacheDir() string {
	return filepath.Join(cacheRoot(), s.cacheKey())
}

// root returns the directory aitools reads the repo from: the local path, or
// the cached snapshot (fetching on first use).
func (s *Source) root() string {
	if s.Kind == "local" {
		if !isDir(s.LocalPath) {
			die("repo not found: %s", display(s.LocalPath))
		}
		return s.LocalPath
	}
	dir := s.cacheDir()
	if !isDir(dir) {
		fetchSnapshot(s)
	}
	return dir
}

// httpGet fetches a URL, dying with a friendly message on failure.
func httpGet(rawURL string) []byte {
	client := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		die("cannot fetch %s: %v", rawURL, err)
	}
	req.Header.Set("User-Agent", "aitools")
	resp, err := client.Do(req)
	if err != nil {
		die("cannot reach %s: %v", rawURL, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		// private, missing, or over the limit for anonymous requests
		panic(&userError{msg: fmt.Sprintf("%s: HTTP %d", rawURL, resp.StatusCode), denied: true})
	default:
		die("%s: HTTP %d", rawURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		die("cannot read %s: %v", rawURL, err)
	}
	return body
}

func httpJSON(rawURL string) map[string]any {
	var data map[string]any
	if err := json.Unmarshal(httpGet(rawURL), &data); err != nil {
		die("%s: unexpected response", rawURL)
	}
	return data
}

// hostInfo asks the host's public API for the commit to download, and for the
// name of the default branch when no ref was given.
func (s *Source) hostInfo() (branch, commit string) {
	branch = s.Ref
	var api, commits, key string
	switch s.Host {
	case "github":
		api = "https://api.github.com/repos/" + s.RepoPath
		commits, key = api+"/commits/", "sha"
	case "gitlab":
		api = "https://gitlab.com/api/v4/projects/" + url.PathEscape(s.RepoPath)
		commits, key = api+"/repository/commits/", "id"
	case "bitbucket":
		api = "https://api.bitbucket.org/2.0/repositories/" + s.RepoPath
		commits, key = api+"/commit/", "hash"
	}
	if branch == "" {
		data := httpJSON(api)
		branch, _ = data["default_branch"].(string)
		if mb, ok := data["mainbranch"].(map[string]any); ok {
			branch, _ = mb["name"].(string)
		}
	}
	if branch == "" {
		die("%s: could not determine the default branch", s.Address)
	}
	commit, _ = httpJSON(commits + url.PathEscape(branch))[key].(string)
	if commit == "" {
		die("%s: could not determine the commit of %s", s.Address, branch)
	}
	return branch, commit
}

func (s *Source) tarballURL(commit string) string {
	switch s.Host {
	case "github":
		return "https://codeload.github.com/" + s.RepoPath + "/tar.gz/" + commit
	case "gitlab":
		repo := s.RepoPath[strings.LastIndex(s.RepoPath, "/")+1:]
		return "https://gitlab.com/" + s.RepoPath + "/-/archive/" + commit + "/" + repo + "-" + commit + ".tar.gz"
	case "bitbucket":
		return "https://bitbucket.org/" + s.RepoPath + "/get/" + commit + ".tar.gz"
	}
	die("unsupported host %s", s.Host)
	return ""
}

// fetchSnapshot downloads the repository into the cache, replacing any
// existing snapshot.
func fetchSnapshot(s *Source) { refreshSnapshot(s, true) }

// refreshSnapshot brings the cached snapshot up to date and reports whether it
// changed. Unless forced, a snapshot of the current commit is kept.
//
// Public repositories of the known hosts are downloaded as archives, which
// needs neither git nor an account. When the host refuses, and for every other
// host, the repository is read with git and the user's credentials.
func refreshSnapshot(s *Source, force bool) bool {
	have := sourceMeta{}
	if isDir(s.cacheDir()) && !force {
		have = readSnapshotMeta(s.cacheDir())
	}
	if s.Host != "git" {
		changed := false
		failed := attempt(func() {
			branch, commit := s.hostInfo()
			changed = s.store(have, branch, commit, func(dir string) { s.download(commit, dir) })
		})
		if failed == nil {
			return changed
		}
		if !failed.denied {
			panic(failed)
		}
	}
	var problems []string
	for _, address := range s.gitAddresses() {
		repo := newGitRepo()
		defer repo.close()
		branch, commit, err := repo.head(address, s.Ref)
		if err != nil {
			problems = append(problems, address+": "+err.Error())
			continue
		}
		return s.store(have, branch, commit, func(dir string) {
			if err := repo.export(address, s.Ref, commit, dir); err != nil {
				die("%s: %v", address, err)
			}
			repo.exportSubmodules(address, commit, dir, 0)
		})
	}
	die("cannot read %s: it does not exist, or your Git credentials do not give access to it\n  %s",
		s.Address, strings.Join(problems, "\n  "))
	return false
}

// download extracts the host's archive of a commit into dir. Archives leave
// submodules out, so a repository that has any is read with git.
func (s *Source) download(commit, dir string) {
	gz, err := gzip.NewReader(bytes.NewReader(httpGet(s.tarballURL(commit))))
	if err != nil {
		die("%s: invalid tarball", s.Address)
	}
	defer gz.Close()
	extractTarball(gz, dir)
	if !isFile(filepath.Join(dir, ".gitmodules")) {
		return
	}
	failed := attempt(func() {
		repo := newGitRepo()
		defer repo.close()
		address := s.Address + ".git"
		if _, err := repo.network("fetch", "-q", "--depth", "1", "--no-tags", "--", address, commit); err != nil {
			die("%v", err)
		}
		repo.exportSubmodules(address, commit, dir, 0)
	})
	if failed != nil {
		warn("%s: its submodules were not downloaded: %s", s.Address, failed.msg)
	}
}

// store fills a new snapshot directory and puts it in the cache, unless the
// snapshot there is already of that commit.
func (s *Source) store(have sourceMeta, branch, commit string, fill func(dir string)) bool {
	final := s.cacheDir()
	changed := have.Commit != commit
	if changed {
		root := cacheRoot()
		if err := os.MkdirAll(root, 0o755); err != nil {
			die("cannot create %s: %v", display(root), err)
		}
		tmp, err := os.MkdirTemp(root, ".fetch-")
		if err != nil {
			die("cannot create %s: %v", display(root), err)
		}
		defer os.RemoveAll(tmp)
		fill(tmp)
		os.RemoveAll(final)
		if err := os.Rename(tmp, final); err != nil {
			die("cannot store snapshot in %s: %v", display(final), err)
		}
		fileHashes = map[string]string{} // the replaced files may look the same
	}
	address := *s
	address.SubPath = ""
	meta := sourceMeta{URL: address.finish().URL, Ref: branch, Commit: commit, FetchedAt: time.Now().Format(time.RFC3339)}
	rawMeta, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(final, snapshotMetaName), append(rawMeta, '\n'), 0o644); err != nil {
		die("cannot write snapshot metadata: %v", err)
	}
	return changed
}

const snapshotMetaName = ".aitools-source.json"

// refreshSources updates the snapshots that `aitools update` reads: the given
// repository, or those the named tools (all, without names) were installed
// from. A failure is not fatal, because the cached snapshot is still usable.
func refreshSources(args *cliArgs, data *stateData) {
	var sources []*Source
	add := func(src *Source) { sources = append(sources, src) }
	if args.repo != "" {
		add(parseSource(args.repo))
	} else {
		unrecorded := map[string]bool{}
		for _, name := range args.names {
			unrecorded[name] = true
		}
		for i := range data.Installs {
			e := &data.Installs[i]
			tool := e.Name
			if e.kind() == "skill" {
				tool = e.Skill
			}
			wanted := len(args.names) == 0
			for _, name := range args.names {
				if name == tool || skillDirName(name) == tool {
					wanted = true
					if e.Source != "" {
						delete(unrecorded, name)
					}
				}
			}
			if wanted && e.Source != "" {
				if failed := attempt(func() { add(parseSource(e.Source)) }); failed != nil {
					warn("%s", failed.msg)
				}
			}
		}
		if len(args.names) == 0 || len(unrecorded) > 0 {
			if src := defaultSource(); src != nil {
				add(src)
			}
		}
	}
	done := map[string]bool{}
	for _, src := range sources {
		if src.Kind != "remote" || done[src.cacheKey()] || !isDir(src.cacheDir()) {
			continue // a source without a snapshot is downloaded when first read
		}
		done[src.cacheKey()] = true
		old := readSnapshotMeta(src.cacheDir())
		changed := false
		if failed := attempt(func() { changed = refreshSnapshot(src, false) }); failed != nil {
			when := ""
			if t, err := time.Parse(time.RFC3339, old.FetchedAt); err == nil {
				when = " from " + t.Format("2006-01-02 15:04")
			}
			warn("cannot check %s for changes; using the copy%s: %s", src.Address, when, failed.msg)
		} else if changed {
			fmt.Printf("refreshed %s  %s → %s\n", src.Address, shortCommit(old.Commit), shortCommit(readSnapshotMeta(src.cacheDir()).Commit))
		}
	}
}

// extractTarball writes tar entries into dir, stripping the top-level
// component every member shares. Guards against path escapes.
func extractTarball(r io.Reader, dir string) {
	tr := tar.NewReader(r)
	var sawEntries bool
	// links are created last, so that no entry is written through one
	var links [][2]string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			die("cannot read repo tarball: %v", err)
		}
		sawEntries = true
		name := filepath.Clean(filepath.FromSlash(hdr.Name))
		parts := strings.Split(name, string(filepath.Separator))
		if len(parts) < 2 {
			continue // skip the top-level dir itself
		}
		rel := filepath.Join(parts[1:]...)
		dest := filepath.Join(dir, rel)
		if !isInside(dest, dir) && dest != dir {
			die("tarball member escapes the snapshot: %s", hdr.Name)
		}
		mode := os.FileMode(hdr.Mode & 0o777)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, mode|0o700); err != nil {
				die("cannot extract %s: %v", hdr.Name, err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				die("cannot extract %s: %v", hdr.Name, err)
			}
			out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
			if err != nil {
				die("cannot extract %s: %v", hdr.Name, err)
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil || closeErr != nil {
				die("cannot extract %s", hdr.Name)
			}
			os.Chtimes(dest, time.Now(), hdr.ModTime)
		case tar.TypeSymlink:
			target := filepath.Clean(filepath.Join(filepath.Dir(dest), filepath.FromSlash(hdr.Linkname)))
			if !isInside(target, dir) {
				continue // ignore links escaping the snapshot
			}
			links = append(links, [2]string{hdr.Linkname, dest})
		}
	}
	for _, link := range links {
		if !present(link[1]) && os.MkdirAll(filepath.Dir(link[1]), 0o755) == nil {
			os.Symlink(link[0], link[1])
		}
	}
	if !sawEntries {
		die("repo tarball is empty")
	}
}

func readSnapshotMeta(dir string) sourceMeta {
	var meta sourceMeta
	raw, err := os.ReadFile(filepath.Join(dir, snapshotMetaName))
	if err == nil {
		json.Unmarshal(raw, &meta)
	}
	return meta
}

// --- config-backed default source -----------------------------------------

func defaultSource() *Source {
	raw := loadConfig().Source
	if raw == "" {
		return nil
	}
	return parseSource(raw)
}

// effectiveSource returns the repo positional > use default > nil.
func effectiveSource(repoArg string) *Source {
	if repoArg != "" {
		return parseSource(repoArg)
	}
	return defaultSource()
}

func requireSource(repoArg string) *Source {
	src := effectiveSource(repoArg)
	if src == nil {
		die("no repository selected; pass <repo> or run 'aitools use <repo>'")
	}
	return src
}

// --- commands --------------------------------------------------------------

func cmdUse(args *cliArgs) {
	if args.repo == "" {
		src := defaultSource()
		if src == nil {
			fmt.Println("no default source set; run 'aitools use <repo>' to set one")
		} else {
			fmt.Printf("default source: %s\n", src.URL)
		}
		return
	}
	if args.repo == "-" {
		cfg := loadConfig()
		if cfg.Source == "" {
			fmt.Println("no default source set")
			return
		}
		cfg.Source = ""
		saveConfig(cfg)
		fmt.Println("default source cleared")
		return
	}
	src := parseSource(args.repo)
	if src.Kind == "remote" {
		fetchSnapshot(src)
	}
	catalogFor(src)
	cfg := loadConfig()
	cfg.Source = src.URL
	saveConfig(cfg)
	fmt.Printf("default source: %s\n", src.URL)
}

func cmdCache(args *cliArgs) {
	if len(args.names) > 0 && args.names[0] == "clear" {
		cmdCacheClear(args.names[1:])
		return
	}
	if len(args.names) > 0 {
		die("unknown cache action: %s (expected 'clear')", args.names[0])
	}
	root := cacheRoot()
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) == 0 {
		fmt.Println("no cached sources")
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		meta := readSnapshotMeta(dir)
		fmt.Println(meta.URL)
		detail := "    " + display(dir)
		if meta.FetchedAt != "" {
			if t, err := time.Parse(time.RFC3339, meta.FetchedAt); err == nil {
				detail += "  ·  fetched " + t.Format("2006-01-02 15:04")
			}
		}
		if meta.Ref != "" {
			detail += "  ·  ref " + meta.Ref
		}
		if meta.Commit != "" {
			detail += "  ·  " + shortCommit(meta.Commit)
		}
		if size := dirSize(dir); size > 0 {
			detail += "  ·  " + humanSize(size)
		}
		fmt.Println(detail)
	}
}

func cmdCacheClear(names []string) {
	root := cacheRoot()
	entries, _ := os.ReadDir(root)
	var targets []string
	if len(names) == 0 {
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
				targets = append(targets, filepath.Join(root, entry.Name()))
			}
		}
	} else {
		for _, name := range names {
			src := parseSource(name)
			if src.Kind != "remote" {
				die("%s: only remote repos are cached", name)
			}
			targets = append(targets, src.cacheDir())
		}
	}
	removed := 0
	for _, dir := range targets {
		if !isDir(dir) {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			die("cannot remove %s: %v", display(dir), err)
		}
		fmt.Printf("removed %s\n", display(dir))
		removed++
	}
	if removed == 0 {
		fmt.Println("cache is empty")
	}
}

func shortCommit(sha string) string {
	if len(sha) > 9 {
		return sha[:9]
	}
	return sha
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func dirSize(dir string) int64 {
	var total int64
	filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// --- pull ------------------------------------------------------------------

func gitCommit(repoDir string) string {
	git, err := exec.LookPath("git")
	if err != nil || !isDir(filepath.Join(repoDir, ".git")) {
		return ""
	}
	out, err := exec.Command(git, "-C", repoDir, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func cmdPull(args *cliArgs) int {
	src := requireSource(args.repo)
	if src.Kind == "remote" {
		fmt.Printf("repository  %s\n", src.URL)
		fetchSnapshot(src)
		meta := readSnapshotMeta(src.cacheDir())
		fmt.Printf("snapshot    %s\n", display(src.cacheDir()))
		if meta.Ref != "" {
			fmt.Printf("ref         %s\n", meta.Ref)
		}
		if meta.Commit != "" {
			fmt.Printf("commit      %s\n", shortCommit(meta.Commit))
		}
		return 0
	}
	root := src.LocalPath
	if !isDir(filepath.Join(root, ".git")) {
		die("%s is not a git clone, so there is no history to update", display(root))
	}
	git, err := exec.LookPath("git")
	if err != nil {
		die("git is required to update this repository")
	}
	before := gitCommit(root)
	fmt.Printf("repository  %s\n", display(root))
	if before != "" {
		fmt.Printf("commit      %s\n", before)
	}
	pull := exec.Command(git, "-C", root, "pull")
	pull.Stdin = os.Stdin
	pull.Stdout = os.Stdout
	pull.Stderr = os.Stderr
	code := 0
	if err := pull.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			die("git pull failed: %v", err)
		}
	}
	after := gitCommit(root)
	if code == 0 && after != "" && after != before {
		fmt.Printf("commit      %s\n", after)
	}
	return code
}
