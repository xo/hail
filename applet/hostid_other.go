//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows

package applet

import "github.com/xo/hail/vfs"

// systemHostID returns the identifier of the host from the files of ns, as
// gethostid of glibc finds it.
func systemHostID(ns vfs.Namespace) (uint32, error) {
	return hostID(ns, uname)
}
