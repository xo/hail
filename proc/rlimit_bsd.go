//go:build !tinygo && (freebsd || dragonfly)

package proc

import "syscall"

// setLimit sets the limit l of the process. FreeBSD and DragonFly give a
// limit as a signed number, where RLIM_INFINITY is -1.
func setLimit(l Limit) error {
	return syscall.Setrlimit(l.Resource, &syscall.Rlimit{Cur: int64(l.Soft), Max: int64(l.Hard)})
}
