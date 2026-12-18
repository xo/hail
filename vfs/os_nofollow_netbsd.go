//go:build netbsd

package vfs

import "golang.org/x/sys/unix"

// errNoFollow is the error of NetBSD for an open with O_NOFOLLOW of a
// symbolic link.
const errNoFollow = unix.EFTYPE
