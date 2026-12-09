//go:build !linux || wasip2

package interp

import "syscall"

// errNotOpen is the error of a name of /dev/fd whose descriptor is not
// open. /dev/fd of the BSDs and of macOS gives EBADF.
var errNotOpen error = syscall.EBADF

// reopenName returns false. /dev/fd of these systems shares the
// descriptor, so an applet opens the descriptor of the shell itself.
func reopenName(*openFile) (string, bool) {
	return "", false
}
