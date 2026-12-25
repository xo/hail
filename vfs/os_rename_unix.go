//go:build unix && !wasip2

package vfs

import (
	"errors"
	"os"
	"syscall"
)

// rename renames the file oldp to newp. os.Rename refuses each target that is
// a directory with EEXIST. rename(2) replaces an empty one with a directory,
// and gives ENOTEMPTY or EISDIR otherwise, so rename calls it itself.
func rename(oldp, newp string) error {
	for {
		err := syscall.Rename(oldp, newp)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EINTR) {
			return &os.LinkError{Op: "rename", Old: oldp, New: newp, Err: err}
		}
	}
}
