//go:build unix && !wasip2

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// This file makes the directory of the os backend a [TreeDir] on Unix, with
// the system calls that end in "at". It is part of the os backend. See
// os.go.

// retry calls f until a signal does not interrupt it, and returns its error
// as an error of the operation op on the entry name.
func retry(op, name string, f func() error) error {
	for {
		err := f()
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return &fs.PathError{Op: op, Path: name, Err: err}
		}
		return nil
	}
}

// OpenFile opens the entry name, and does not follow a symbolic link.
func (d *osDir) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	if err := element("open", name); err != nil {
		return nil, err
	}
	fd := -1
	err := retry("open", name, func() (err error) {
		fd, err = unix.Openat(d.fd, name, flag&^droppedFlags|unix.O_NOFOLLOW|unix.O_CLOEXEC, unixMode(perm))
		if err == unix.EMLINK || err == errNoFollow {
			err = unix.ELOOP
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// Mkdir makes the directory name.
func (d *osDir) Mkdir(name string, perm fs.FileMode) error {
	if err := element("mkdir", name); err != nil {
		return err
	}
	return retry("mkdir", name, func() error { return unix.Mkdirat(d.fd, name, unixMode(perm)) })
}

// ReadLink returns the text of the symbolic link name.
func (d *osDir) ReadLink(name string) (string, error) {
	if err := element("readlink", name); err != nil {
		return "", err
	}
	for size := 256; ; size *= 2 {
		buf := make([]byte, size)
		n := 0
		err := retry("readlink", name, func() (err error) {
			n, err = unix.Readlinkat(d.fd, name, buf)
			return err
		})
		if err != nil {
			return "", err
		}
		if n < size {
			return string(buf[:max(n, 0)]), nil
		}
		if size > maxLinkText {
			return "", &fs.PathError{Op: "readlink", Path: name, Err: unix.ENAMETOOLONG}
		}
	}
}

// maxLinkText is longer than the text of a symbolic link on any system.
const maxLinkText = 1 << 20

// Symlink makes name a symbolic link to the text oldname.
func (d *osDir) Symlink(oldname, name string) error {
	if err := element("symlink", name); err != nil {
		return err
	}
	return retry("symlink", name, func() error { return unix.Symlinkat(oldname, d.fd, name) })
}

// Mknod makes the special file name.
func (d *osDir) Mknod(name string, mode fs.FileMode, dev uint64) error {
	if err := element("mknod", name); err != nil {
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
	default:
		f, err := d.OpenFile(name, O_WRONLY|O_CREATE|O_EXCL, mode)
		if err != nil {
			return err
		}
		return f.Close()
	}
	return retry("mknod", name, func() error { return mknodAt(d, name, m, dev) })
}

// Chtimes sets the times of the entry name itself.
func (d *osDir) Chtimes(name string, atime, mtime time.Time) error {
	if err := ownElement("chtimes", name); err != nil {
		return err
	}
	// Without times, the kernel sets both to now.
	var ts []unix.Timespec
	if !isNow(atime) || !isNow(mtime) {
		var err error
		if ts, err = times(d.fd, name, atime, mtime, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return &fs.PathError{Op: "chtimes", Path: name, Err: err}
		}
	}
	return retry("chtimes", name, func() error {
		return unix.UtimesNanoAt(d.fd, name, ts, unix.AT_SYMLINK_NOFOLLOW)
	})
}

// peer returns the directory to, which must be of the os backend too.
func peer(op, name string, to TreeDir, newname string) (*osDir, error) {
	for _, n := range []string{name, newname} {
		if err := element(op, n); err != nil {
			return nil, err
		}
	}
	t, ok := to.(*osDir)
	if !ok {
		return nil, &fs.PathError{Op: op, Path: name, Err: errors.ErrUnsupported}
	}
	return t, nil
}

// LinkTo makes the entry newname of to a hard link to the entry name.
func (d *osDir) LinkTo(name string, to TreeDir, newname string) error {
	t, err := peer("link", name, to, newname)
	if err != nil {
		return err
	}
	return retry("link", name, func() error { return unix.Linkat(d.fd, name, t.fd, newname, 0) })
}

// RenameTo moves the entry name to the entry newname of to.
func (d *osDir) RenameTo(name string, to TreeDir, newname string) error {
	t, err := peer("rename", name, to, newname)
	if err != nil {
		return err
	}
	return retry("rename", name, func() error { return unix.Renameat(d.fd, name, t.fd, newname) })
}
