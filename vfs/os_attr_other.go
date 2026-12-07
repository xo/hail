//go:build !linux || wasip2

package vfs

import (
	"io/fs"
	"syscall"
)

// attrs fails: the system has no attribute flags that hail reads.
func attrs(File) (uint32, error) {
	return 0, &fs.PathError{Op: "getflags", Err: syscall.ENOTTY}
}

// setAttrs fails: the system has no attribute flags that hail sets.
func setAttrs(File, uint32) error {
	return &fs.PathError{Op: "setflags", Err: syscall.ENOTTY}
}
