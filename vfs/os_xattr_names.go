//go:build (linux || darwin) && !wasip2

package vfs

import (
	"strings"

	"golang.org/x/sys/unix"
)

// list returns the names of the attributes of f. Linux and macOS end each
// name with a NUL.
func (f xattrFile) list() ([]string, error) {
	buf, err := readXattr(func(buf []byte) (int, error) {
		switch {
		case f.fd >= 0:
			return unix.Flistxattr(f.fd, buf)
		case f.follow:
			return unix.Listxattr(f.path, buf)
		}
		return unix.Llistxattr(f.path, buf)
	})
	if err != nil {
		return nil, err
	}
	var names []string
	for n := range strings.SplitSeq(string(buf), "\x00") {
		if n != "" {
			names = append(names, n)
		}
	}
	return names, nil
}

// checkXattr accepts each name of an attribute. The kernel checks it.
func checkXattr(string) error { return nil }
