package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const releaseRepo = "claudio-silva/ai-tools"

// releaseBaseURL and releaseAPIURL are variables so tests can point them at a
// local server.
var (
	releaseBaseURL = "https://github.com/" + releaseRepo + "/releases"
	releaseAPIURL  = "https://api.github.com/repos/" + releaseRepo + "/releases/latest"
)

type semver struct{ major, minor, patch int }

// parseSemver accepts "1.2.3" or "v1.2.3"; dev builds and other text fail.
func parseSemver(s string) (semver, bool) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(s), "v"), ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return semver{}, false
		}
		n[i] = v
	}
	return semver{n[0], n[1], n[2]}, true
}

func (v semver) String() string { return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch) }

func (v semver) compare(o semver) int {
	for _, d := range [][2]int{{v.major, o.major}, {v.minor, o.minor}, {v.patch, o.patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// compatible: same major and minor; patch releases never change the peer
// protocol or the formats aitools reads.
func (v semver) compatible(o semver) bool {
	return v.major == o.major && v.minor == o.minor
}

func latestReleaseVersion() semver {
	data := httpJSON(releaseAPIURL)
	tag, _ := data["tag_name"].(string)
	v, ok := parseSemver(tag)
	if !ok {
		die("latest release has an unexpected tag %q", tag)
	}
	return v
}

// downloadRelease fetches aitools-<os>-<arch> for version v and checks it
// against the release's checksums.txt.
func downloadRelease(v semver, goos, goarch string) []byte {
	base := releaseBaseURL + "/download/v" + v.String()
	asset := "aitools-" + goos + "-" + goarch
	binary := httpGet(base + "/" + asset)
	sums := string(httpGet(base + "/checksums.txt"))
	expected := ""
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == asset {
			expected = fields[0]
		}
	}
	if expected == "" {
		die("release %s has no checksum for %s", v, asset)
	}
	sum := sha256.Sum256(binary)
	if hex.EncodeToString(sum[:]) != strings.ToLower(expected) {
		die("checksum mismatch for %s %s", asset, v)
	}
	return binary
}

// installedCopy finds the aitools copy setup manages: a regular file named
// aitools in ~/bin or ~/.local/bin, preferring the running executable.
func installedCopy() string {
	exe := selfExe()
	var found []string
	for _, dir := range setupDirs() {
		link := filepath.Join(dir, "aitools")
		if isSymlink(link) {
			if resolve(link) == exe {
				die("%s links to %s, a build from source; rebuild it instead of updating", displayLink(link), display(exe))
			}
			continue
		}
		if isFile(link) {
			found = append(found, link)
		}
	}
	for _, f := range found {
		if resolve(f) == exe {
			return f
		}
	}
	if len(found) > 0 {
		return found[0]
	}
	die("no installed aitools copy in ~/bin or ~/.local/bin; run aitools setup first")
	return ""
}

func cmdSelfUpdate(args *cliArgs) {
	if len(args.names) > 1 || args.repo != "" {
		die("self-update takes at most one version")
	}
	target := installedCopy()
	current, currentOK := parseSemver(version)
	var want semver
	if len(args.names) == 1 {
		v, ok := parseSemver(args.names[0])
		if !ok {
			die("%q is not a version like 0.3.0", args.names[0])
		}
		want = v
	} else {
		want = latestReleaseVersion()
		if currentOK && want.compare(current) < 0 {
			fmt.Printf("aitools %s is newer than the latest release %s; nothing to do\n", current, want)
			return
		}
	}
	if currentOK && want.compare(current) == 0 && resolve(target) == selfExe() {
		fmt.Printf("aitools %s is already installed\n", current)
		return
	}
	if args.dryRun {
		fmt.Printf("would install aitools %s at %s\n", want, displayLink(target))
		return
	}
	binary := downloadRelease(want, runtime.GOOS, runtime.GOARCH)
	tmp, err := os.CreateTemp(filepath.Dir(target), ".aitools-*")
	if err != nil {
		die("cannot write in %s: %v", displayLink(filepath.Dir(target)), err)
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(binary)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmpName, 0o755)
	}
	if werr == nil {
		werr = os.Rename(tmpName, target)
	}
	if werr != nil {
		os.Remove(tmpName)
		die("cannot replace %s: %v", displayLink(target), werr)
	}
	from := versionString()
	fmt.Printf("updated %s: aitools %s → %s\n", displayLink(target), from, want)
}
