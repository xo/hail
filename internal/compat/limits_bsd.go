//go:build freebsd || netbsd

package compat

import "golang.org/x/sys/unix"

// systemLimits are the limits of ulimit on FreeBSD and NetBSD that the
// golden answers of Linux name with the same flag, with the unit in which
// bash 5.3 prints each one, from the table of builtins/ulimit.def. The
// cases do not run in POSIX mode, so a limit in blocks is in units of 1024
// bytes.
var systemLimits = map[byte]systemLimit{
	'c': {unix.RLIMIT_CORE, 1024},
	'd': {unix.RLIMIT_DATA, 1024},
	'f': {unix.RLIMIT_FSIZE, 1024},
	'l': {unix.RLIMIT_MEMLOCK, 1024},
	'm': {unix.RLIMIT_RSS, 1024},
	'n': {unix.RLIMIT_NOFILE, 1},
	's': {unix.RLIMIT_STACK, 1024},
	't': {unix.RLIMIT_CPU, 1},
	'u': {unix.RLIMIT_NPROC, 1},
	'v': {unix.RLIMIT_AS, 1024},
}
