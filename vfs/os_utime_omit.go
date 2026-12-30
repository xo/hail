//go:build unix && !wasip2 && !darwin && !netbsd

package vfs

import (
	"time"

	"golang.org/x/sys/unix"
)

// This file gives the times of utimensat(2) on the systems that have
// UTIME_OMIT and UTIME_NOW. It is part of the os backend. See os.go.

// times returns the times atime and mtime for utimensat(2) on the file p of
// the directory dirfd, with UTIME_OMIT for a zero time and UTIME_NOW for [Now].
func times(_ int, _ string, atime, mtime time.Time, _ int) ([]unix.Timespec, error) {
	return []unix.Timespec{timespec(atime), timespec(mtime)}, nil
}

// timespec returns the time t for utimensat(2), UTIME_OMIT for a zero time,
// or UTIME_NOW for [Now].
func timespec(t time.Time) unix.Timespec {
	switch {
	case t.IsZero():
		return unix.Timespec{Nsec: unix.UTIME_OMIT}
	case isNow(t):
		return unix.Timespec{Nsec: unix.UTIME_NOW}
	}
	return unix.NsecToTimespec(t.UnixNano())
}
