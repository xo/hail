//go:build linux

package compat

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// hostLimit returns the soft limit of the process for the flag of ulimit,
// as ulimit prints it. It knows the flags of hostLimitFlags.
func hostLimit(flag byte) (string, bool) {
	var res int
	switch flag {
	case 'i':
		res = unix.RLIMIT_SIGPENDING
	case 'u':
		res = unix.RLIMIT_NPROC
	default:
		return "", false
	}
	var lim unix.Rlimit
	if err := unix.Getrlimit(res, &lim); err != nil {
		return "", false
	}
	if lim.Cur == unix.RLIM_INFINITY {
		return "unlimited", true
	}
	return strconv.FormatUint(lim.Cur, 10), true
}
