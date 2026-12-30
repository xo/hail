package vfs

import "golang.org/x/sys/unix"

// This file holds the call of mknodat(2) on FreeBSD, whose device number is
// a uint64. It is part of the os backend. See os.go.

// mknodAt makes the file name in the directory d with the mode m and the
// device dev.
func mknodAt(d *osDir, name string, m uint32, dev uint64) error {
	return unix.Mknodat(d.fd, name, m, dev)
}
