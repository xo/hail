//go:build tinygo && linux && !wasip2

package proc

import "errors"

// errSetID is the error of a change of the IDs that the system refused.
var errSetID = errors.New("operation not permitted")

// libcSetresgid and libcSetresuid are setresgid and setresuid of the C library that
// TinyGo links into every program. Linux keeps the IDs for each thread, and the C
// library changes them on all of them. The package syscall of TinyGo cannot do that.
//
//export setresgid
func libcSetresgid(rgid, egid, sgid uint32) int32

//export setresuid
func libcSetresuid(ruid, euid, suid uint32) int32

// dropGID sets the real, effective and saved group IDs on every thread.
func dropGID(gid int) error {
	if libcSetresgid(uint32(gid), uint32(gid), uint32(gid)) != 0 {
		return errSetID
	}
	return nil
}

// dropUID sets the real, effective and saved user IDs on every thread.
func dropUID(uid int) error {
	if libcSetresuid(uint32(uid), uint32(uid), uint32(uid)) != 0 {
		return errSetID
	}
	return nil
}
