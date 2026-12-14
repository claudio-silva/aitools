//go:build linux

package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

// osTrash moves path to the XDG trash ($XDG_DATA_HOME/Trash), writing the
// .trashinfo record desktop file managers use to restore it. Only used for
// paths the user asked to remove outside aitools' own trash (see trash.go).
func osTrash(path string) {
	trashDir := filepath.Join(dataRoot(), "Trash")
	filesDir := filepath.Join(trashDir, "files")
	infoDir := filepath.Join(trashDir, "info")
	name := filepath.Base(path)
	dest := name
	for i := 2; present(filepath.Join(filesDir, dest)) || present(filepath.Join(infoDir, dest+".trashinfo")); i++ {
		dest = fmt.Sprintf("%s.%d", name, i)
	}
	if os.MkdirAll(filesDir, 0o700) == nil && os.MkdirAll(infoDir, 0o700) == nil {
		info := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n",
			(&url.URL{Path: resolve(path)}).EscapedPath(), time.Now().Format("2006-01-02T15:04:05"))
		infoPath := filepath.Join(infoDir, dest+".trashinfo")
		if os.WriteFile(infoPath, []byte(info), 0o600) == nil {
			if err := os.Rename(path, filepath.Join(filesDir, dest)); err == nil {
				return
			}
			os.Remove(infoPath)
		}
	}
	if err := os.RemoveAll(path); err != nil {
		die("cannot move %s to the trash or delete it: %v", display(path), err)
	}
	fmt.Fprintf(os.Stderr, "note: %s could not be moved to the trash and was deleted\n", display(path))
}

// linux termios (asm-generic layout, shared by amd64 and arm64) for the hidden
// prompt. Defined locally so the binary stays stdlib-only for terminal code.
const (
	ioctlGetTermios = 0x5401 // TCGETS
	ioctlSetTermios = 0x5402 // TCSETS
	termiosEcho     = 0x8    // ECHO
)

type termios struct {
	Iflag, Oflag, Cflag, Lflag uint32
	Line                       uint8
	Cc                         [19]uint8
	Ispeed, Ospeed             uint32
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
