//go:build unix && !wasip2 && !freebsd && !darwin

package vfs

import "golang.org/x/sys/unix"

// This file holds the call of mknodat(2) on the systems whose device number
// is an int. It is part of the os backend. See os.go.

// mknodAt makes the file name in the directory d with the mode m and the
// device dev.
func mknodAt(d *osDir, name string, m uint32, dev uint64) error {
	return unix.Mknodat(d.fd, name, m, int(dev))
}
