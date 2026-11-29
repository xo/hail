//go:build unix && !wasip2

package interp

// This file reads the limits of the process on Unix, for ulimit.

import (
	"os"

	"golang.org/x/sys/unix"
)

// getLimit returns the limit of the process for the resource num.
func getLimit(num int) (rlimit, error) {
	var l unix.Rlimit
	if err := unix.Getrlimit(num, &l); err != nil {
		return rlimit{}, err
	}
	return rlimit{soft: fromRlim(l.Cur), hard: fromRlim(l.Max)}, nil
}

// fromRlim gives a limit of the system as a limit of ulimit. FreeBSD and
// NetBSD give no limit as the largest signed number, and Linux as the
// largest unsigned one.
func fromRlim[T int64 | uint64](v T) uint64 {
	if uint64(v) == uint64(unix.RLIM_INFINITY) {
		return infinity
	}
	return uint64(v)
}

// isRoot reports whether hail runs as the superuser, who can raise a hard
// limit.
func isRoot() bool {
	return os.Geteuid() == 0
}
