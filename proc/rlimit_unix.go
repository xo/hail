//go:build (linux || (!tinygo && unix)) && !freebsd && !dragonfly && !wasip2

package proc

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// setLimit sets the limit l of the process. It calls syscall.Setrlimit, so
// that the runtime of Go does not put back its own limit of open files
// when the starter calls execve. No limit is the largest uint64 in l, and the
// largest int64 on macOS, NetBSD and OpenBSD, which refuse a larger number.
func setLimit(l Limit) error {
	return syscall.Setrlimit(l.Resource, &syscall.Rlimit{
		Cur: min(l.Soft, unix.RLIM_INFINITY),
		Max: min(l.Hard, unix.RLIM_INFINITY),
	})
}
