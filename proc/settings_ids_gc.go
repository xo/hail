//go:build !tinygo && unix

package proc

import "syscall"

// applyIDs sets the groups, the group ID and the user ID of s on every
// thread of the process.
func applyIDs(s *Settings) (Setting, error) {
	if s.SetGroups {
		if err := syscall.Setgroups(s.Groups); err != nil {
			return SettingGroups, err
		}
	}
	if s.SetGID {
		if err := syscall.Setgid(s.GID); err != nil {
			return SettingGID, err
		}
	}
	if s.SetUID {
		if err := syscall.Setuid(s.UID); err != nil {
			return SettingUID, err
		}
	}
	return "", nil
}
