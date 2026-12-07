//go:build (linux || (!tinygo && unix)) && !wasip2

package proc

import "syscall"

// applyCommon sets the root directory and the IDs of s, which every Unix
// system has.
func applyCommon(s *Settings) (Setting, error) {
	if s.Root != "" {
		if err := syscall.Chroot(s.Root); err != nil {
			return SettingRoot, err
		}
		if !s.KeepDir {
			if err := syscall.Chdir("/"); err != nil {
				return SettingChdir, err
			}
		}
	}
	return applyIDs(s)
}

// checkSettings accepts s: the starter sets each setting, or fails with
// an [*AttrError].
func checkSettings(*Settings) error {
	return nil
}
