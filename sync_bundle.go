package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// A sync bundle is a gzipped tar: manifest.json first, then one archive entry
// per payload file, named files/<n>. The manifest holds logical destinations
// (a root name plus a relative path), never absolute paths of the source host:
// the target recomputes every destination under its own directories.

const bundleFormat = 1

type runtimeInfo struct {
	Version string   `json:"version,omitempty"`
	OS      string   `json:"os"`
	Arch    string   `json:"arch"`
	Host    string   `json:"host,omitempty"`
	Agents  []string `json:"agents,omitempty"`
}

type bundleManifest struct {
	Bundle    int          `json:"bundle"`
	CreatedBy runtimeInfo  `json:"createdBy"`
	Target    runtimeInfo  `json:"target"`
	Kinds     []string     `json:"kinds"`
	Platforms []string     `json:"platforms,omitempty"` // empty: every platform
	Items     []bundleItem `json:"items"`
	// Withheld lists items the source has but could not send (e.g. no MCP
	// binary for the target's system): the target notes them and does not
	// prune its own copies.
	Withheld []withheldItem `json:"withheld,omitempty"`
	// Choices are the user's binary choices for the MCP servers above.
	Choices []binaryChoice `json:"choices,omitempty"`
}

type binaryChoice struct {
	Repo   string `json:"repo"`
	Name   string `json:"name"`
	System string `json:"system"`
	Path   string `json:"path"`
}

// addChoices records the saved binary choices for an installed MCP server. A
// source without a URL means nothing on another host, so it has none to send.
func (m *bundleManifest) addChoices(e installEntry) {
	repo := portableSource(e.Source)
	if repo == "" {
		return
	}
	saved := loadConfig().Binaries[choiceKey(e.Source, e.Name)]
	for _, system := range sortedKeys(saved) {
		c := binaryChoice{Repo: repo, Name: e.Name, System: system, Path: saved[system]}
		dup := false
		for _, have := range m.Choices {
			dup = dup || have == c
		}
		if !dup {
			m.Choices = append(m.Choices, c)
		}
	}
}

type withheldItem struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Reason   string `json:"reason"`
}

type bundleItem struct {
	Kind     string         `json:"kind"` // skill, mcp, or rule
	Name     string         `json:"name"` // tool name, or rules artifact ID
	Platform string         `json:"platform"`
	Scope    string         `json:"scope"`
	Source   string         `json:"source,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
	Files    []bundleFile   `json:"files"`
}

// Logical roots of bundle file destinations.
const (
	rootSkill    = "skill"    // the skill directory
	rootPlatform = "platform" // the platform home (e.g. ~/.claude)
	rootCodex    = "codex"    // $CODEX_HOME
	rootGrok     = "grok"     // $GROK_HOME
	rootHome     = "home"     // the home directory
	rootServer   = "server"   // the MCP server payload directory
	rootBinary   = "binary"   // the MCP server binary (Rel is empty)
	rootRule     = "rule"     // the rules artifact (Rel is empty for a file artifact)
	rootStash    = "stash"    // a per-system MCP binary kept for onward syncs (Rel is its file name)
)

type bundleFile struct {
	Archive string `json:"archive"`
	Root    string `json:"root"`
	Rel     string `json:"rel"`
	SHA256  string `json:"sha256"`
	Mode    uint32 `json:"mode"`
	src     string // source path while exporting; extracted path while applying
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// cleanRel validates a slash-separated relative path from a bundle.
func cleanRel(rel string, allowEmpty bool) bool {
	if rel == "" {
		return allowEmpty
	}
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || strings.ContainsRune(rel, 0) {
		return false
	}
	if path.Clean(rel) != rel {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || part == "." || part == "" {
			return false
		}
	}
	return true
}

// writeBundle streams the manifest and every file it references to w. Each
// file's src must be set; hashes and modes are filled in here.
func writeBundle(w io.Writer, m *bundleManifest) error {
	n := 0
	// a file several items share (an MCP binary installed for three agents)
	// is stored once
	bySrc := map[string]bundleFile{}
	var unique []bundleFile
	for i := range m.Items {
		for j := range m.Items[i].Files {
			f := &m.Items[i].Files[j]
			if prev, ok := bySrc[f.src]; ok {
				f.Archive, f.SHA256, f.Mode = prev.Archive, prev.SHA256, prev.Mode
				continue
			}
			st, err := os.Stat(f.src)
			if err != nil {
				return err
			}
			if !st.Mode().IsRegular() {
				return fmt.Errorf("%s is not a regular file", display(f.src))
			}
			sum, err := fileSHA256(f.src)
			if err != nil {
				return err
			}
			n++
			f.Archive = fmt.Sprintf("files/%05d", n)
			f.SHA256 = sum
			f.Mode = uint32(st.Mode().Perm())
			bySrc[f.src] = *f
			unique = append(unique, *f)
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(raw)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := tw.Write(raw); err != nil {
		return err
	}
	for _, f := range unique {
		if err := writeTarFile(tw, f); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func writeTarFile(tw *tar.Writer, f bundleFile) error {
	in, err := os.Open(f.src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: f.Archive, Mode: int64(f.Mode), Size: st.Size(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.Copy(tw, in)
	return err
}

// readBundle verifies a bundle and extracts its files into dir (which must be
// private). Every entry must be a regular file the manifest lists, with the
// recorded SHA-256; anything else aborts.
func readBundle(r io.Reader, dir string) *bundleManifest {
	gz, err := gzip.NewReader(r)
	if err != nil {
		die("sync bundle: %v", err)
	}
	tr := tar.NewReader(gz)
	hdr, err := tr.Next()
	if err != nil || hdr.Name != "manifest.json" || hdr.Typeflag != tar.TypeReg || hdr.Size > 64<<20 {
		die("sync bundle: missing manifest")
	}
	raw, err := io.ReadAll(tr)
	if err != nil {
		die("sync bundle: %v", err)
	}
	var m bundleManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		die("sync bundle: bad manifest: %v", err)
	}
	if m.Bundle != bundleFormat {
		die("sync bundle format %d is not supported (expected %d); update aitools on both hosts", m.Bundle, bundleFormat)
	}
	expected := map[string][]*bundleFile{}
	for i := range m.Items {
		item := &m.Items[i]
		if !contains([]string{"skill", "mcp", "rule"}, item.Kind) || !contains(platformOrder, item.Platform) || item.Scope != "global" {
			die("sync bundle: unsupported item %s %s (%s)", item.Kind, item.Name, item.Platform)
		}
		if item.Kind == "skill" && !validSkillName(item.Name) || item.Kind == "mcp" && !mcpNameRe.MatchString(item.Name) {
			die("sync bundle: invalid tool name %q", item.Name)
		}
		for j := range item.Files {
			f := &item.Files[j]
			allowEmpty := f.Root == rootBinary || f.Root == rootRule
			if !cleanRel(f.Rel, allowEmpty) || !strings.HasPrefix(f.Archive, "files/") || !cleanRel(f.Archive, false) {
				die("sync bundle: unsafe path %q", f.Rel)
			}
			if prev := expected[f.Archive]; len(prev) > 0 && (prev[0].SHA256 != f.SHA256 || prev[0].Mode != f.Mode) {
				die("sync bundle: inconsistent entries for %s", f.Archive)
			}
			expected[f.Archive] = append(expected[f.Archive], f)
		}
	}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			die("sync bundle: %v", err)
		}
		files := expected[hdr.Name]
		if len(files) == 0 || hdr.Typeflag != tar.TypeReg {
			die("sync bundle: unexpected entry %q", hdr.Name)
		}
		f := files[0]
		if f.src != "" {
			die("sync bundle: duplicate entry %s", hdr.Name)
		}
		dest := filepath.Join(dir, filepath.FromSlash(hdr.Name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			die("cannot extract the sync bundle: %v", err)
		}
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(f.Mode&0o777)|0o600)
		if err != nil {
			die("cannot extract the sync bundle: %v", err)
		}
		h := sha256.New()
		_, cerr := io.Copy(io.MultiWriter(out, h), tr)
		if err := out.Close(); cerr == nil {
			cerr = err
		}
		if cerr != nil {
			die("cannot extract the sync bundle: %v", cerr)
		}
		if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
			die("sync bundle: checksum mismatch for %s", hdr.Name)
		}
		os.Chmod(dest, os.FileMode(f.Mode&0o777))
		for _, g := range files {
			g.src = dest
		}
	}
	for name, files := range expected {
		if files[0].src == "" {
			die("sync bundle: %s is missing", name)
		}
	}
	return &m
}

// privateTempDir creates a 0700 directory for bundle contents, which may hold
// secrets. The caller removes it.
func privateTempDir() string {
	dir, err := os.MkdirTemp("", "aitools-sync-")
	if err != nil {
		die("cannot create a temporary directory: %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		die("cannot secure %s: %v", dir, err)
	}
	return dir
}
