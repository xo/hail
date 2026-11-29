//go:build (linux || (!tinygo && unix)) && !freebsd && !dragonfly && !wasip2

package proc

import "syscall"

// setLimit sets the limit l of the process. It calls syscall.Setrlimit, so
// that the runtime of Go does not put back its own limit of open files
// when the starter calls execve.
func setLimit(l Limit) error {
	return syscall.Setrlimit(l.Resource, &syscall.Rlimit{Cur: l.Soft, Max: l.Hard})
}
