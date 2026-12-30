package vfs

import "golang.org/x/sys/unix"

// This file makes special files in an open directory on macOS, for which
// golang.org/x/sys has no call. It is part of the os backend. See os.go.

// mknodAt makes the file name in the directory d with the mode m and the
// device dev. It uses the path that opened d, and makes sure before and after
// the call that the path still names d. Otherwise it fails with ESTALE.
func mknodAt(d *osDir, name string, m uint32, dev uint64) error {
	same := func() bool {
		var a, b unix.Stat_t
		return unix.Fstat(d.fd, &a) == nil && unix.Stat(d.path, &b) == nil && a.Dev == b.Dev && a.Ino == b.Ino
	}
	if !same() {
		return unix.ESTALE
	}
	p := d.path + "/" + name
	var err error
	if m&unix.S_IFMT == unix.S_IFIFO {
		err = unix.Mkfifo(p, m&^unix.S_IFMT)
	} else {
		err = unix.Mknod(p, m, int(dev))
	}
	if err == nil && !same() {
		err = unix.ESTALE
	}
	return err
}
