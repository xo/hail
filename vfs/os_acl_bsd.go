//go:build freebsd || netbsd

package vfs

import (
	"encoding/binary"
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// This file holds the ACLs of the os backend on FreeBSD and NetBSD, whose
// kernels have the same calls under other numbers. NetBSD has them since
// release 10. It is part of the os backend. See os.go.

// The kinds of ACL of the calls, from sys/acl.h.
const (
	aclTypeAccess  = 2
	aclTypeDefault = 3
)

// aclType returns the number of the kind kind for the kernel.
func aclType(kind ACLKind) uintptr {
	if kind == DefaultACL {
		return aclTypeDefault
	}
	return aclTypeAccess
}

// aclCall holds the numbers of the calls of one operation: for a descriptor,
// for a path that follows a link, and for one that does not.
type aclCall struct{ fd, file, link uintptr }

// call makes the call c on f for the ACL kind. b is a struct acl, or nil for
// a call that takes none.
func (c aclCall) call(f xattrFile, kind ACLKind, b []byte) error {
	num, target := c.fd, uintptr(f.fd)
	var path *byte
	if f.fd < 0 {
		var err error
		if path, err = unix.BytePtrFromString(f.path); err != nil {
			return err
		}
		if num = c.link; f.follow {
			num = c.file
		}
	}
	for range 16 {
		var errno unix.Errno
		if path != nil {
			_, _, errno = unix.Syscall(num, uintptr(unsafe.Pointer(path)), aclType(kind), uintptr(unsafe.Pointer(unsafe.SliceData(b))))
		} else {
			_, _, errno = unix.Syscall(num, target, aclType(kind), uintptr(unsafe.Pointer(unsafe.SliceData(b))))
		}
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			continue
		}
		return errno
	}
	return unix.EINTR
}

// pathconf returns the value of the variable name for f. It is false when the
// system or the file system does not know the variable.
func (f xattrFile) pathconf(name int) bool {
	var v uintptr
	var errno unix.Errno
	if f.fd >= 0 {
		v, _, errno = unix.Syscall(unix.SYS_FPATHCONF, uintptr(f.fd), uintptr(name), 0)
	} else {
		path, err := unix.BytePtrFromString(f.path)
		if err != nil {
			return false
		}
		num := uintptr(unix.SYS_PATHCONF)
		if !f.follow {
			num = sysLpathconf
		}
		v, _, errno = unix.Syscall(num, uintptr(unsafe.Pointer(path)), uintptr(name), 0)
	}
	return errno == 0 && int(v) > 0
}

// checkACL returns the reason that the calls of ACLs do not work on f, or
// nil. A NetBSD before release 10 ends a process that makes one of them, so
// this check comes before each call.
func (f xattrFile) checkACL() error {
	if f.fd < 0 {
		// The error of a file that is not there comes from stat.
		var st unix.Stat_t
		stat := unix.Lstat
		if f.follow {
			stat = unix.Stat
		}
		if err := stat(f.path, &st); err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return unix.ELOOP
		}
	}
	switch {
	case f.pathconf(pcACLExtended):
		return nil
	case f.pathconf(pcACLNFS4):
		return ErrOtherACL
	}
	return unix.ENOTSUP
}

// nativeEndian is the byte order of struct acl.
func nativeEndian() binary.ByteOrder {
	one := uint16(1)
	if *(*byte)(unsafe.Pointer(&one)) == 1 {
		return binary.LittleEndian
	}
	return binary.BigEndian
}

// getACL returns the ACL kind of f.
func getACL(f xattrFile, kind ACLKind) (ACL, error) {
	if err := f.checkACL(); err != nil {
		return nil, err
	}
	b, err := ACL(nil).marshalStruct(nativeEndian())
	if err != nil {
		return nil, err
	}
	err = aclGet.call(f, kind, b)
	if err == unix.EINVAL && kind == DefaultACL {
		// Only a directory has a default ACL.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a, err := unmarshalStruct(b, nativeEndian())
	if a.Minimal() && kind == AccessACL {
		// The kernel gives the mode as an ACL.
		return nil, err
	}
	return a, err
}

// setACL sets the ACL kind of f to acl.
func setACL(f xattrFile, kind ACLKind, acl ACL) error {
	if err := f.checkACL(); err != nil {
		return err
	}
	if kind == DefaultACL && len(acl) == 0 {
		// The kernel fails with EINVAL for a file that is no directory, and
		// some file systems fail for a directory without a default ACL.
		if a, err := getACL(f, kind); err != nil || len(a) == 0 {
			return err
		}
		return aclDelete.call(f, kind, nil)
	}
	b, err := acl.marshalStruct(nativeEndian())
	if err != nil {
		return err
	}
	return aclSet.call(f, kind, b)
}

// aclErr returns the error err of the operation op on the file name.
func aclErr(op, name string, err error) error {
	if errors.Is(err, unix.ENOSYS) {
		err = unix.ENOTSUP
	}
	if runtime.GOOS == "freebsd" && err == unix.EMLINK {
		// FreeBSD gives EMLINK for an open that refuses a link.
		err = unix.ELOOP
	}
	return xattrErr(op, name, err)
}

// GetACL returns the ACL kind of the named file.
func (f *osFS) GetACL(name string, kind ACLKind, follow bool) (ACL, error) {
	p, err := f.path("getfacl", name)
	if err != nil {
		return nil, err
	}
	a, err := getACL(xattrFile{path: p, fd: -1, follow: follow}, kind)
	return a, aclErr("getfacl", name, err)
}

// SetACL sets the ACL kind of the named file.
func (f *osFS) SetACL(name string, kind ACLKind, acl ACL, follow bool) error {
	p, err := f.path("setfacl", name)
	if err != nil {
		return err
	}
	return aclErr("setfacl", name, setACL(xattrFile{path: p, fd: -1, follow: follow}, kind, acl))
}

// withACLFile calls do on the entry name of d for the operation op. It opens
// the entry, so it needs the right to read it.
func (d *osDir) withACLFile(op, name string, follow bool, do func(xattrFile) error) error {
	if name == "." {
		return aclErr(op, name, do(xattrFile{fd: d.fd}))
	}
	if err := element(op, name); err != nil {
		return err
	}
	return aclErr(op, name, d.openXattrFile(name, follow, do))
}

// GetACL returns the ACL kind of the entry name of d.
func (d *osDir) GetACL(name string, kind ACLKind, follow bool) (a ACL, err error) {
	err = d.withACLFile("getfacl", name, follow, func(f xattrFile) (err error) {
		a, err = getACL(f, kind)
		return err
	})
	return a, err
}

// SetACL sets the ACL kind of the entry name of d.
func (d *osDir) SetACL(name string, kind ACLKind, acl ACL, follow bool) error {
	return d.withACLFile("setfacl", name, follow, func(f xattrFile) error { return setACL(f, kind, acl) })
}
