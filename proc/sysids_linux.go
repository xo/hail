//go:build linux && !386 && !arm && !wasip2

package proc

import "golang.org/x/sys/unix"

// The system calls that set the IDs with 32 bits.
const (
	sysSetresuid = unix.SYS_SETRESUID
	sysSetresgid = unix.SYS_SETRESGID
	sysSetuid    = unix.SYS_SETUID
	sysSetgid    = unix.SYS_SETGID
	sysSetgroups = unix.SYS_SETGROUPS
)
