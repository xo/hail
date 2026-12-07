package vfs

import "golang.org/x/sys/unix"

// This file holds the call of mknod(2) on FreeBSD, whose device number is
// a uint64. It is part of the os backend. See os.go.

// mknod makes the file p with the mode m and the device dev.
func mknod(p string, m uint32, dev uint64) error {
	return unix.Mknod(p, m, dev)
}
