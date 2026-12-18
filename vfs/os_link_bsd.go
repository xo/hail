//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package vfs

import (
	"os"

	"golang.org/x/sys/unix"
)

// hardLink makes newp a hard link to oldp, with linkat(2) and no flags.
// link(2) of macOS and the BSD systems follows a symbolic link at oldp,
// and os.Link calls it. Linux links the symbolic link itself.
func hardLink(oldp, newp string) error {
	for {
		err := unix.Linkat(unix.AT_FDCWD, oldp, unix.AT_FDCWD, newp, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return &os.LinkError{Op: "link", Old: oldp, New: newp, Err: err}
		}
		return nil
	}
}
