//go:build linux && (386 || arm) && !wasip2

package proc

import "golang.org/x/sys/unix"

// The system calls that set the IDs with 32 bits. On 386 and arm, the
// calls without the suffix 32 take IDs of 16 bits.
const (
	sysSetresuid = unix.SYS_SETRESUID32
	sysSetresgid = unix.SYS_SETRESGID32
	sysSetuid    = unix.SYS_SETUID32
	sysSetgid    = unix.SYS_SETGID32
	sysSetgroups = unix.SYS_SETGROUPS32
)
