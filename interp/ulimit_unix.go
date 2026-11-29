//go:build unix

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
	return rlimit{soft: uint64(l.Cur), hard: uint64(l.Max)}, nil
}

// isRoot reports whether hail runs as the superuser, who can raise a hard
// limit.
func isRoot() bool {
	return os.Geteuid() == 0
}
