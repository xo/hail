package vfs

import "golang.org/x/sys/unix"

// The calls of ACLs of FreeBSD.
var (
	aclGet    = aclCall{fd: unix.SYS___ACL_GET_FD, file: unix.SYS___ACL_GET_FILE, link: unix.SYS___ACL_GET_LINK}
	aclSet    = aclCall{fd: unix.SYS___ACL_SET_FD, file: unix.SYS___ACL_SET_FILE, link: unix.SYS___ACL_SET_LINK}
	aclDelete = aclCall{fd: unix.SYS___ACL_DELETE_FD, file: unix.SYS___ACL_DELETE_FILE, link: unix.SYS___ACL_DELETE_LINK}
)

// sysLpathconf is the number of lpathconf(2).
const sysLpathconf = unix.SYS_LPATHCONF

// The variables of pathconf(2) for the ACLs of POSIX and of NFSv4, from
// sys/unistd.h.
const (
	pcACLExtended = 59
	pcACLNFS4     = 64
)
