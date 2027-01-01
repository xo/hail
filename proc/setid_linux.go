//go:build !tinygo && linux

package proc

import "syscall"

// dropGID sets the real, effective and saved group IDs on every thread.
func dropGID(gid int) error {
	return syscall.Setresgid(gid, gid, gid)
}

// dropUID sets the real, effective and saved user IDs on every thread.
func dropUID(uid int) error {
	return syscall.Setresuid(uid, uid, uid)
}
