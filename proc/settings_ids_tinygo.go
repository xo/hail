//go:build tinygo && linux && !wasip2

package proc

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// applyIDs sets the groups, the group ID and the user ID of s with raw
// system calls. The package syscall of TinyGo sets them on all threads
// through a function of the runtime that TinyGo lacks. The thread that
// sets them calls execve, so the program gets them.
func applyIDs(s *Settings) (Setting, error) {
	if s.SetGroups {
		gids := make([]uint32, len(s.Groups))
		for i, g := range s.Groups {
			gids[i] = uint32(g)
		}
		var p unsafe.Pointer
		if len(gids) > 0 {
			p = unsafe.Pointer(&gids[0])
		}
		if _, _, e := unix.RawSyscall(sysSetgroups, uintptr(len(gids)), uintptr(p), 0); e != 0 {
			return SettingGroups, e
		}
	}
	if s.SetGID {
		if _, _, e := unix.RawSyscall(sysSetgid, uintptr(s.GID), 0, 0); e != 0 {
			return SettingGID, e
		}
	}
	if s.SetUID {
		if _, _, e := unix.RawSyscall(sysSetuid, uintptr(s.UID), 0, 0); e != 0 {
			return SettingUID, e
		}
	}
	return "", nil
}
