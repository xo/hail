//go:build windows && !tinygo

package interp

// This file reads the identity of a file on Windows, for test -ef.

import (
	"io/fs"

	"github.com/xo/hail/vfs"
)

// fileOwner returns false: Windows gives a file no user ID or group ID.
func fileOwner(fs.FileInfo) (uid, gid int, ok bool) {
	return 0, 0, false
}

// sameFile reports whether a and b describe the same file, by the volume
// and the index of the file that Windows gives.
func sameFile(a, b fs.FileInfo) bool {
	return vfs.SameFile(a, b)
}

// deviceNumber returns false: Windows gives a file no number of a device.
func deviceNumber(fs.FileInfo) (uint64, bool) {
	return 0, false
}
