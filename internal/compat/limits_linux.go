//go:build linux

package compat

import "golang.org/x/sys/unix"

// systemLimits are the limits of ulimit on Linux, by flag, with the unit in
// which bash 5.3 prints each one, from the table of builtins/ulimit.def.
// The cases do not run in POSIX mode, so a limit in blocks is in units of
// 1024 bytes.
var systemLimits = map[byte]systemLimit{
	'R': {unix.RLIMIT_RTTIME, 1},
	'c': {unix.RLIMIT_CORE, 1024},
	'd': {unix.RLIMIT_DATA, 1024},
	'e': {unix.RLIMIT_NICE, 1},
	'f': {unix.RLIMIT_FSIZE, 1024},
	'i': {unix.RLIMIT_SIGPENDING, 1},
	'l': {unix.RLIMIT_MEMLOCK, 1024},
	'm': {unix.RLIMIT_RSS, 1024},
	'n': {unix.RLIMIT_NOFILE, 1},
	'q': {unix.RLIMIT_MSGQUEUE, 1},
	'r': {unix.RLIMIT_RTPRIO, 1},
	's': {unix.RLIMIT_STACK, 1024},
	't': {unix.RLIMIT_CPU, 1},
	'u': {unix.RLIMIT_NPROC, 1},
	'v': {unix.RLIMIT_AS, 1024},
	'x': {unix.RLIMIT_LOCKS, 1},
}
