//go:build linux && !wasip2

package vfs

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// fallocate calls fallocate(2) on f, a file of the os backend.
func fallocate(f File, mode uint32, off, length int64) error {
	of, ok := f.(*os.File)
	if !ok {
		return &fs.PathError{Op: "fallocate", Err: errors.ErrUnsupported}
	}
	if err := unix.Fallocate(int(of.Fd()), mode, off, length); err != nil {
		return &fs.PathError{Op: "fallocate", Path: of.Name(), Err: err}
	}
	return nil
}
