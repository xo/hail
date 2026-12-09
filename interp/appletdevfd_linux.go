//go:build linux && !wasip2

package interp

import (
	"strconv"
	"syscall"
)

// errNotOpen is the error of a name of /dev/fd whose descriptor is not
// open. Linux gives ENOENT, as /dev/fd is /proc/self/fd there.
var errNotOpen error = syscall.ENOENT

// reopenName returns the name that opens the real descriptor of f again,
// /proc/self/fd/N. A child that opens /dev/fd/N on Linux gets a new open
// file of the same file, with an offset of its own for a regular file, and
// an applet in the shell gets the same through this name. It returns false
// when f has no real descriptor.
func reopenName(f *openFile) (string, bool) {
	fd, ok := descriptorOf(f.f)
	if !ok {
		return "", false
	}
	return "/proc/self/fd/" + strconv.Itoa(fd), true
}
