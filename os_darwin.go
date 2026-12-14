//go:build darwin

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// osTrash moves path to ~/.Trash, the Finder trash. Only used for paths the
// user asked to remove outside aitools' own one-level trash (see trash.go).
func osTrash(path string) {
	trashDir := filepath.Join(homeDir(), ".Trash")
	name := filepath.Base(path)
	dest := filepath.Join(trashDir, name)
	for i := 2; present(dest); i++ {
		dest = filepath.Join(trashDir, fmt.Sprintf("%s %d", name, i))
	}
	if err := os.MkdirAll(trashDir, 0o700); err == nil {
		if err := os.Rename(path, dest); err == nil {
			return
		}
	}
	if err := os.RemoveAll(path); err != nil {
		die("cannot move %s to the Trash or delete it: %v", display(path), err)
	}
	fmt.Fprintf(os.Stderr, "note: %s could not be moved to the Trash and was deleted\n", display(path))
}

// darwin termios for the hidden prompt. Defined locally so the binary stays
// stdlib-only (no golang.org/x/sys).
const (
	ioctlGetTermios = 0x40487413 // TIOCGETA
	ioctlSetTermios = 0x80487414 // TIOCSETA
	termiosEcho     = 0x8        // ECHO
)

type termios struct {
	Iflag, Oflag, Cflag, Lflag uint64
	Cc                         [20]uint8
	Ispeed, Ospeed             uint64
}

func tcGetAttr(fd uintptr) (*termios, error) {
	t := &termios{}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlGetTermios, uintptr(unsafe.Pointer(t)))
	if errno != 0 {
		return nil, errno
	}
	return t, nil
}

func tcSetAttr(fd uintptr, t *termios) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlSetTermios, uintptr(unsafe.Pointer(t)))
	if errno != 0 {
		return errno
	}
	return nil
}
