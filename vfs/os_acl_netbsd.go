package vfs

import "golang.org/x/sys/unix"

// The calls of ACLs of NetBSD, from sys/kern/syscalls.master. The package
// unix lacks them.
var (
	aclGet    = aclCall{fd: 493, file: 491, link: 487}
	aclSet    = aclCall{fd: 494, file: 492, link: 488}
	aclDelete = aclCall{fd: 496, file: 495, link: 489}
)

// sysLpathconf is the number of pathconf(2). NetBSD got lpathconf(2) with
// the ACLs, and an older NetBSD ends a process that calls it. checkACL looks
// for a link before it asks for a variable.
const sysLpathconf = unix.SYS_PATHCONF

// The variables of pathconf(2) for the ACLs of POSIX and of NFSv4, from
// sys/unistd.h.
const (
	pcACLExtended = 14
	pcACLNFS4     = 17
)
