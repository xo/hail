//go:build unix && !netbsd && !wasip2

package vfs

import "golang.org/x/sys/unix"

// errNoFollow is the error of the system for an open with O_NOFOLLOW of a
// symbolic link, past ELOOP, ENOTDIR and EMLINK. There is none, so it is
// ELOOP again.
const errNoFollow = unix.ELOOP
