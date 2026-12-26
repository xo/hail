//go:build freebsd || netbsd

package vfs

import (
	"strings"

	"golang.org/x/sys/unix"
)

// errNoXattr is the error of the kernel for an attribute that is not there.
const errNoXattr = unix.ENOATTR

// openLink is 0, because FreeBSD and NetBSD do not read the attributes of a
// link through a descriptor.
const openLink = 0

// xattrSpaces are the namespaces of FreeBSD and NetBSD.
var xattrSpaces = [...]struct {
	name string
	id   int
}{
	{"user", unix.EXTATTR_NAMESPACE_USER},
	{"system", unix.EXTATTR_NAMESPACE_SYSTEM},
}

// checkXattr fails with ENOTSUP for a name in a namespace that the system
// does not have, as Linux does, and with EINVAL for a name that is only a
// namespace. The package unix gives ENOATTR for the first.
func checkXattr(attr string) error {
	space, rest, _ := strings.Cut(attr, ".")
	for _, s := range xattrSpaces {
		if s.name == space {
			if rest == "" {
				return unix.EINVAL
			}
			return nil
		}
	}
	return unix.ENOTSUP
}

// list returns the names of the attributes of f, with their namespaces. The
// kernel gives the names of one namespace at a time. The names of system are
// left out for a user who cannot read them.
func (f xattrFile) list() ([]string, error) {
	var names []string
	for _, s := range xattrSpaces {
		buf, err := readXattr(func(buf []byte) (int, error) {
			switch {
			case f.fd >= 0:
				return unix.FlistxattrNS(f.fd, s.id, buf)
			case f.follow:
				return unix.ListxattrNS(f.path, s.id, buf)
			}
			return unix.LlistxattrNS(f.path, s.id, buf)
		})
		if err != nil {
			if s.id == unix.EXTATTR_NAMESPACE_USER {
				return nil, err
			}
			continue
		}
		for _, n := range splitXattrs(buf) {
			names = append(names, s.name+"."+n)
		}
	}
	return names, nil
}

// withXattrFile calls do on the entry name of d.
func (d *osDir) withXattrFile(name string, follow bool, do func(xattrFile) error) error {
	return d.openXattrFile(name, follow, do)
}
