//go:build darwin || netbsd

package vfs

import (
	"time"

	"golang.org/x/sys/unix"
)

// This file gives the times of utimensat(2) on macOS and NetBSD, whose
// x/sys/unix has no UTIME_OMIT. It is part of the os backend. See os.go.

// times returns the times atime and mtime for utimensat(2) on the file p.
// A zero time takes the time that the file has now. flags holds
// AT_SYMLINK_NOFOLLOW or not.
func times(p string, atime, mtime time.Time, flags int) ([]unix.Timespec, error) {
	if atime.IsZero() || mtime.IsZero() {
		var st unix.Stat_t
		if err := unix.Fstatat(unix.AT_FDCWD, p, &st, flags); err != nil {
			return nil, err
		}
		if atime.IsZero() {
			atime = time.Unix(st.Atim.Unix())
		}
		if mtime.IsZero() {
			mtime = time.Unix(st.Mtim.Unix())
		}
	}
	return []unix.Timespec{unix.NsecToTimespec(atime.UnixNano()), unix.NsecToTimespec(mtime.UnixNano())}, nil
}
