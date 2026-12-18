//go:build (!linux && !darwin && !freebsd && !netbsd) || wasip2

package vfs

import (
	"errors"
	"io/fs"
)

// fallocate fails: the system has no fallocate(2).
func fallocate(File, uint32, int64, int64) error {
	return &fs.PathError{Op: "fallocate", Err: errors.ErrUnsupported}
}
