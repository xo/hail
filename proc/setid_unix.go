//go:build unix && !wasip2

package proc

import (
	"fmt"
	"os"
)

// SetID reports whether the real and effective user IDs or group IDs of the
// process differ, as in a program with the set-user-ID bit and in a shell that
// such a program starts through system(3).
func SetID() bool {
	return os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid()
}

// DropIDs sets the effective and the saved IDs of the process to its real
// IDs, as disable_priv_mode of bash does (D56). The group comes first, while the
// process can still change it. After an error, the process can have a part of
// the rights, so the caller must end it.
func DropIDs() error {
	uid, gid := os.Getuid(), os.Getgid()
	euid, egid := os.Geteuid(), os.Getegid()
	if err := dropGID(gid); err != nil {
		return fmt.Errorf("cannot set gid to %d: effective gid %d: %w", gid, egid, err)
	}
	if err := dropUID(uid); err != nil {
		return fmt.Errorf("cannot set uid to %d: effective uid %d: %w", uid, euid, err)
	}
	if SetID() {
		return errKeptIDs
	}
	return checkDropped(uid, euid, gid, egid)
}
