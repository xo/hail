//go:build !linux && !freebsd && !netbsd

package compat

// hostLimit reports that the limits of hostLimitCases are not known here.
// The cases that print them are cases of Linux, and the harness knows only
// the limits of Linux and the limits of FreeBSD and NetBSD that have the
// same flags.
func hostLimit(byte, bool) (string, bool) {
	return "", false
}
