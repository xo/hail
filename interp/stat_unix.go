//go:build unix && !wasip2

package interp

// This file reads the owner and the identity of a file from the
// information of the system, for test -O, -G and -ef.

import (
	"io/fs"
	"syscall"
)

// fileOwner returns the user and the group that own the file of info.
func fileOwner(info fs.FileInfo) (uid, gid int, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

// sameFile reports whether a and b describe the same file: the same device
// and the same inode.
func sameFile(a, b fs.FileInfo) bool {
	sa, ok1 := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && uint64(sa.Dev) == uint64(sb.Dev) && uint64(sa.Ino) == uint64(sb.Ino)
}

// deviceNumber returns the number of the device that the device file of
// info is, as ttyname(3) compares it.
func deviceNumber(info fs.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Rdev), true
}
