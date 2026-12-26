//go:build (linux || darwin || freebsd || netbsd) && !wasip2

package vfs

import (
	"errors"
	"io/fs"

	"golang.org/x/sys/unix"
)

// This file holds the extended attributes of the os backend, on the systems
// that have them and whose calls golang.org/x/sys gives. OpenBSD has none,
// and Windows has streams, which are something else. It is part of the os
// backend. See os.go.

// xattrFile names a file for the calls of extended attributes: by a
// descriptor when fd is not negative, and by a path otherwise. follow says
// whether a call on the path follows a link in its last element.
type xattrFile struct {
	path   string
	fd     int
	follow bool
}

// get reads the attribute attr into buf, and returns its size.
func (f xattrFile) get(attr string, buf []byte) (int, error) {
	switch {
	case f.fd >= 0:
		return unix.Fgetxattr(f.fd, attr, buf)
	case f.follow:
		return unix.Getxattr(f.path, attr, buf)
	}
	return unix.Lgetxattr(f.path, attr, buf)
}

// set sets the attribute attr to value.
func (f xattrFile) set(attr string, value []byte) error {
	switch {
	case f.fd >= 0:
		return unix.Fsetxattr(f.fd, attr, value, 0)
	case f.follow:
		return unix.Setxattr(f.path, attr, value, 0)
	}
	return unix.Lsetxattr(f.path, attr, value, 0)
}

// remove removes the attribute attr.
func (f xattrFile) remove(attr string) error {
	switch {
	case f.fd >= 0:
		return unix.Fremovexattr(f.fd, attr)
	case f.follow:
		return unix.Removexattr(f.path, attr)
	}
	return unix.Lremovexattr(f.path, attr)
}

// readXattr calls call with a buffer that is large enough for what it
// reads. A call with no buffer gives the size. The size can change between
// two calls. Linux and macOS then fail with ERANGE, and FreeBSD and NetBSD
// fill the buffer, so the buffer is one byte larger than the size.
func readXattr(call func(buf []byte) (int, error)) ([]byte, error) {
	for range 16 {
		n, err := call(nil)
		switch {
		case err == unix.EINTR:
			continue
		case err != nil:
			return nil, err
		case n > maxXattr:
			return nil, unix.E2BIG
		case n <= 0:
			return nil, nil
		}
		buf := make([]byte, n+1)
		n, err = call(buf)
		switch {
		case err == unix.ERANGE || err == unix.EINTR || err == nil && n >= len(buf):
			continue
		case err != nil:
			return nil, err
		}
		return buf[:max(n, 0)], nil
	}
	return nil, unix.ERANGE
}

// xattrErr returns the error err of the operation op on the file name.
func xattrErr(op, name string, err error) error {
	switch {
	case err == nil:
		return nil
	case err == errNoXattr:
		err = ErrNoXattr
	case err == unix.EOPNOTSUPP:
		err = unix.ENOTSUP
	}
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		err = pe.Err
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}

// getXattr reads the attribute attr of f.
func getXattr(f xattrFile, attr string) ([]byte, error) {
	if err := checkXattr(attr); err != nil {
		return nil, err
	}
	return readXattr(func(buf []byte) (int, error) { return f.get(attr, buf) })
}

// setXattr sets the attribute attr of f.
func setXattr(f xattrFile, attr string, value []byte) error {
	if err := checkXattr(attr); err != nil {
		return err
	}
	return f.set(attr, value)
}

// removeXattr removes the attribute attr of f.
func removeXattr(f xattrFile, attr string) error {
	if err := checkXattr(attr); err != nil {
		return err
	}
	return f.remove(attr)
}

// xattrs calls do on the named file for the operation op.
func (f *osFS) xattrs(op, name string, follow bool, do func(xattrFile) error) error {
	p, err := f.path(op, name)
	if err != nil {
		return err
	}
	return xattrErr(op, name, do(xattrFile{path: p, fd: -1, follow: follow}))
}

// Listxattr returns the names of the extended attributes of the named file.
func (f *osFS) Listxattr(name string, follow bool) (names []string, err error) {
	err = f.xattrs("listxattr", name, follow, func(x xattrFile) (err error) {
		names, err = x.list()
		return err
	})
	return names, err
}

// Getxattr returns the value of the attribute attr of the named file.
func (f *osFS) Getxattr(name, attr string, follow bool) (value []byte, err error) {
	err = f.xattrs("getxattr", name, follow, func(x xattrFile) (err error) {
		value, err = getXattr(x, attr)
		return err
	})
	return value, err
}

// Setxattr sets the attribute attr of the named file.
func (f *osFS) Setxattr(name, attr string, value []byte, follow bool) error {
	return f.xattrs("setxattr", name, follow, func(x xattrFile) error { return setXattr(x, attr, value) })
}

// Removexattr removes the attribute attr of the named file.
func (f *osFS) Removexattr(name, attr string, follow bool) error {
	return f.xattrs("removexattr", name, follow, func(x xattrFile) error { return removeXattr(x, attr) })
}

// xattrs calls do on the entry name of d for the operation op.
func (d *osDir) xattrs(op, name string, follow bool, do func(xattrFile) error) error {
	if name == "." {
		return xattrErr(op, name, do(xattrFile{fd: d.fd}))
	}
	if err := element(op, name); err != nil {
		return err
	}
	return xattrErr(op, name, d.withXattrFile(name, follow, do))
}

// openXattrFile opens the entry name of d, and calls do on its descriptor.
// It opens only a regular file, a directory, and a link where the system can
// open one, because the open of a device can have an effect.
func (d *osDir) openXattrFile(name string, follow bool, do func(xattrFile) error) error {
	at := unix.AT_SYMLINK_NOFOLLOW
	flags := unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOCTTY | unix.O_CLOEXEC
	if follow {
		at = 0
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, at); err != nil {
		return err
	}
	switch kind := st.Mode & unix.S_IFMT; {
	case kind == unix.S_IFLNK && openLink != 0:
		flags |= openLink
	case kind != unix.S_IFREG && kind != unix.S_IFDIR:
		return errors.ErrUnsupported
	case !follow:
		flags |= unix.O_NOFOLLOW
	}
	var fd int
	var err error
	for range 16 {
		if fd, err = unix.Openat(d.fd, name, flags, 0); err != unix.EINTR {
			break
		}
	}
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return do(xattrFile{fd: fd})
}

// Listxattr returns the names of the attributes of the entry name of d.
func (d *osDir) Listxattr(name string, follow bool) (names []string, err error) {
	err = d.xattrs("listxattr", name, follow, func(x xattrFile) (err error) {
		names, err = x.list()
		return err
	})
	return names, err
}

// Getxattr returns the value of the attribute attr of the entry name of d.
func (d *osDir) Getxattr(name, attr string, follow bool) (value []byte, err error) {
	err = d.xattrs("getxattr", name, follow, func(x xattrFile) (err error) {
		value, err = getXattr(x, attr)
		return err
	})
	return value, err
}

// Setxattr sets the attribute attr of the entry name of d.
func (d *osDir) Setxattr(name, attr string, value []byte, follow bool) error {
	return d.xattrs("setxattr", name, follow, func(x xattrFile) error { return setXattr(x, attr, value) })
}

// Removexattr removes the attribute attr of the entry name of d.
func (d *osDir) Removexattr(name, attr string, follow bool) error {
	return d.xattrs("removexattr", name, follow, func(x xattrFile) error { return removeXattr(x, attr) })
}
