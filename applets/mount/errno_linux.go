//go:build !wasip2

package mount

import "syscall"

// errNoMedium and errNotBlock are the errors of a drive without a disc and of
// a source that has to be a block device.
const (
	errNoMedium = syscall.ENOMEDIUM
	errNotBlock = syscall.ENOTBLK
)
