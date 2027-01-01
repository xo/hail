//go:build !tinygo && unix && !linux

package proc

import (
	"errors"
	"syscall"
)

// errSavedIDs is the error of a system on which the process could take its old
// effective IDs back.
var errSavedIDs = errors.New("the saved ID did not change")

// dropGID sets the group IDs of the process. Only some of these systems have
// setresgid. setgid sets the saved ID in a process of root, and in any process on
// NetBSD, where setregid leaves it when the real ID stays the same. On the other
// systems, setregid with a real ID sets the saved ID too.
func dropGID(gid int) error {
	if err := syscall.Setgid(gid); err != nil {
		return err
	}
	return syscall.Setregid(gid, gid)
}

// dropUID sets the user IDs of the process, as dropGID sets the group IDs.
func dropUID(uid int) error {
	if err := syscall.Setuid(uid); err != nil {
		return err
	}
	return syscall.Setreuid(uid, uid)
}

// checkDropped tries to take the old effective IDs euid and egid back, which must
// fail after DropIDs. Root can always take them, so the check means nothing there.
func checkDropped(uid, euid, gid, egid int) error {
	if uid == 0 {
		return nil
	}
	if euid != uid && syscall.Setreuid(-1, euid) == nil {
		return errSavedIDs
	}
	if egid != gid && syscall.Setregid(-1, egid) == nil {
		return errSavedIDs
	}
	return nil
}
