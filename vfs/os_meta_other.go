//go:build !unix || wasip2

package vfs

import (
	"io/fs"
	"os"
	"time"
)

// This file holds the parts of the os backend for the interfaces of
// meta.go on platforms other than Unix. It is part of the os backend. See
// os.go.

// Chtimes sets the times of the named file. A zero time stays as it is, and
// [Now] is the time of the clock, because these platforms have no call that
// asks the system for it.
// Without follow it sets the times of a symbolic link itself on Windows,
// and fails elsewhere with an error that wraps [errors.ErrUnsupported].
func (f *osFS) Chtimes(name string, atime, mtime time.Time, follow bool) error {
	p, err := f.path("chtimes", name)
	if err != nil {
		return err
	}
	if f.device {
		// Windows keeps no times for a device. touch(1) of Linux takes
		// /dev/null, so this is no error.
		return nil
	}
	atime, mtime = clockTimes(atime, mtime)
	if !follow {
		return lchtimes(p, name, atime, mtime)
	}
	return fixErr(os.Chtimes(p, atime, mtime), name)
}

// Mknod makes an empty regular file, and fails for the other kinds with an
// error that wraps [errors.ErrUnsupported].
func (f *osFS) Mknod(name string, mode fs.FileMode, _ uint64) error {
	if _, err := f.path("mknod", name); err != nil {
		return err
	}
	if mode.Type() != 0 {
		return unsupported("mknod", name)
	}
	file, err := f.OpenFile(name, O_WRONLY|O_CREATE|O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	return file.Close()
}

// Sync has nothing to do on these platforms. A file gives its own Sync.
func (f *osFS) Sync() error {
	return nil
}
