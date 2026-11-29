//go:build (!unix && (!windows || tinygo)) || wasip2

package interp

// This file stands in for stat_unix.go where the information of a file has
// no owner and no inode that hail reads.

import "io/fs"

// fileOwner returns false: the owner of a file is not known here.
func fileOwner(fs.FileInfo) (uid, gid int, ok bool) {
	return 0, 0, false
}

// sameFile returns false: the identity of a file is not known here.
func sameFile(a, b fs.FileInfo) bool {
	return false
}

// deviceNumber returns false: the number of a device is not known here.
func deviceNumber(fs.FileInfo) (uint64, bool) {
	return 0, false
}
