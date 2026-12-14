package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// aitools keeps its own one-level trash: the first time a run deletes or
// rewrites anything, it empties the trash the previous run left, then stores
// what this run removes or replaces. The last run can therefore be undone by
// hand, and the trash never grows past one run's worth.

type trashItem struct {
	Original string `json:"original"`
	Stored   string `json:"stored"`
	Kind     string `json:"kind"`   // file, dir, or symlink
	Reason   string `json:"reason"` // removed or replaced
}

type trashManifest struct {
	Version int         `json:"version"`
	Time    string      `json:"time"`
	Command []string    `json:"command"`
	Items   []trashItem `json:"items"`
}

var trashRun struct {
	started  bool
	manifest trashManifest
	saved    map[string]bool // originals already stored this run
}

// trashArgs is the command line recorded in the manifest (set by run).
var trashArgs []string

func trashDir() string {
	return filepath.Join(stateRoot(), "ai-tools", "trash")
}

// beginTrash empties the previous run's trash the first time this run needs it.
func beginTrash() {
	if trashRun.started {
		return
	}
	dir := trashDir()
	if err := os.RemoveAll(dir); err != nil {
		die("cannot empty %s: %v", display(dir), err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "items"), 0o700); err != nil {
		die("cannot create %s: %v", display(dir), err)
	}
	trashRun.started = true
	trashRun.saved = map[string]bool{}
	trashRun.manifest = trashManifest{
		Version: 1,
		Time:    time.Now().Format(time.RFC3339),
		Command: append([]string{"aitools"}, trashArgs...),
	}
}

func trashSlot(path string) string {
	n := len(trashRun.manifest.Items) + 1
	return filepath.Join(trashDir(), "items", fmt.Sprintf("%03d-%s", n, filepath.Base(path)))
}

func recordTrash(original, stored, kind, reason string) {
	trashRun.saved[original] = true
	trashRun.manifest.Items = append(trashRun.manifest.Items, trashItem{
		Original: original, Stored: stored, Kind: kind, Reason: reason,
	})
	raw, _ := json.MarshalIndent(trashRun.manifest, "", "  ")
	os.WriteFile(filepath.Join(trashDir(), "manifest.json"), append(raw, '\n'), 0o600)
}

func pathKind(path string) string {
	switch {
	case isSymlink(path):
		return "symlink"
	case isDir(path):
		return "dir"
	}
	return "file"
}

// trashPath moves path into the trash. When it cannot be moved or copied
// there, it is deleted permanently with a note.
func trashPath(path string) {
	beginTrash()
	original := absPath(path)
	kind := pathKind(path)
	slot := trashSlot(path)
	if err := os.Rename(path, slot); err == nil {
		recordTrash(original, slot, kind, "removed")
		return
	}
	if err := copyTree(path, slot); err == nil {
		recordTrash(original, slot, kind, "removed")
	} else {
		os.RemoveAll(slot)
		fmt.Fprintf(os.Stderr, "note: %s could not be saved in the trash and was deleted\n", display(path))
	}
	if err := os.RemoveAll(path); err != nil {
		die("cannot delete %s: %v", display(path), err)
	}
}

// saveVersion stores a copy of a file aitools is about to rewrite, once per
// run, so the previous version can be restored. Missing files are ignored.
func saveVersion(path string) {
	if !isFile(path) || isSymlink(path) {
		return
	}
	original := absPath(path)
	if trashRun.started && trashRun.saved[original] {
		return
	}
	beginTrash()
	slot := trashSlot(path)
	if err := copyTree(path, slot); err != nil {
		die("cannot save the previous version of %s: %v", display(path), err)
	}
	recordTrash(original, slot, "file", "replaced")
}

// trashNotice is printed at the end of a run that used the trash.
func trashNotice() {
	if trashRun.started && len(trashRun.manifest.Items) > 0 {
		fmt.Printf("previous versions saved in %s\n", display(trashDir()))
	}
}

func absPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// copyTree copies a file, symlink, or directory tree, keeping modes and
// symlinks as they are.
func copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case info.IsDir():
		if err := os.MkdirAll(dst, info.Mode().Perm()|0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	case info.Mode().IsRegular():
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
	return fmt.Errorf("%s is not a regular file, directory, or symlink", strings.TrimSpace(src))
}
