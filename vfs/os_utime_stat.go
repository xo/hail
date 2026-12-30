//go:build darwin || netbsd

package vfs

import (
	"time"

	"golang.org/x/sys/unix"
)

// This file gives the times of utimensat(2) on macOS and NetBSD, whose
// x/sys/unix has no UTIME_OMIT and no UTIME_NOW. It is part of the os backend.
// See os.go.

// times returns the times atime and mtime for utimensat(2) on the file p of the
// directory dirfd.
// A zero time takes the time that the file has now, and [Now] the time of the
// clock. Chtimes calls it only when one of the two is not Now, and then the
// system asks for the owner of the file in any case. flags holds
// AT_SYMLINK_NOFOLLOW or not.
func times(dirfd int, p string, atime, mtime time.Time, flags int) ([]unix.Timespec, error) {
	atime, mtime = clockTimes(atime, mtime)
	if atime.IsZero() || mtime.IsZero() {
		var st unix.Stat_t
		if err := unix.Fstatat(dirfd, p, &st, flags); err != nil {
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
