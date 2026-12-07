//go:build unix && !wasip2 && !darwin && !netbsd

package vfs

import (
	"time"

	"golang.org/x/sys/unix"
)

// This file gives the times of utimensat(2) on the systems that have
// UTIME_OMIT. It is part of the os backend. See os.go.

// times returns the times atime and mtime for utimensat(2) on the file p,
// with UTIME_OMIT for a zero time.
func times(_ string, atime, mtime time.Time, _ int) ([]unix.Timespec, error) {
	return []unix.Timespec{timespec(atime), timespec(mtime)}, nil
}

// timespec returns the time t for utimensat(2), or UTIME_OMIT for a zero
// time.
func timespec(t time.Time) unix.Timespec {
	if t.IsZero() {
		return unix.Timespec{Sec: 0, Nsec: unix.UTIME_OMIT}
	}
	return unix.NsecToTimespec(t.UnixNano())
}
