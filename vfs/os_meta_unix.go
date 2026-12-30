//go:build unix && !wasip2

package vfs

import (
	"io/fs"
	"runtime"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds the parts of the os backend for the interfaces of
// meta.go that need the system calls of Unix. It is part of the os backend.
// See os.go.

// Chtimes sets the times of the named file. A zero time stays as it is, and
// the kernel gives the time for [Now].
func (f *osFS) Chtimes(name string, atime, mtime time.Time, follow bool) error {
	p, err := f.path("chtimes", name)
	if err != nil {
		return err
	}
	flags := 0
	if !follow {
		flags = unix.AT_SYMLINK_NOFOLLOW
	}
	// Without times, the kernel sets both to now, and asks only for the
	// right to write the file.
	var ts []unix.Timespec
	if !isNow(atime) || !isNow(mtime) {
		if ts, err = times(unix.AT_FDCWD, p, atime, mtime, flags); err != nil {
			return &fs.PathError{Op: "chtimes", Path: name, Err: err}
		}
	}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, p, ts, flags); err != nil {
		return &fs.PathError{Op: "chtimes", Path: name, Err: err}
	}
	return nil
}

// Mknod makes the named special file.
func (f *osFS) Mknod(name string, mode fs.FileMode, dev uint64) error {
	p, err := f.path("mknod", name)
	if err != nil {
		return err
	}
	m := unixMode(mode)
	switch {
	case mode&fs.ModeCharDevice != 0:
		m |= unix.S_IFCHR
	case mode&fs.ModeDevice != 0:
		m |= unix.S_IFBLK
	case mode&fs.ModeNamedPipe != 0:
		m |= unix.S_IFIFO
	case mode&fs.ModeSocket != 0:
		m |= unix.S_IFSOCK
	case runtime.GOOS != "linux":
		// mknod(2) of macOS and the BSD systems makes a regular file
		// only for root, or not at all. open(2) makes the same file.
		file, err := f.OpenFile(name, O_WRONLY|O_CREATE|O_EXCL, mode)
		if err != nil {
			return err
		}
		return file.Close()
	default:
		m |= unix.S_IFREG
	}
	if err := mknod(p, m, dev); err != nil {
		return &fs.PathError{Op: "mknod", Path: name, Err: err}
	}
	return nil
}

// Sync writes the data of every file system of the system to its storage.
func (f *osFS) Sync() error {
	unix.Sync()
	return nil
}
