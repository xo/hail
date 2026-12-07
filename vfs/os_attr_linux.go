//go:build linux && !wasip2

package vfs

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// attrs reads the attribute flags of f, a file of the os backend.
func attrs(f File) (uint32, error) {
	of, ok := f.(*os.File)
	if !ok {
		return 0, &fs.PathError{Op: "getflags", Err: errors.ErrUnsupported}
	}
	v, err := unix.IoctlGetUint32(int(of.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil {
		return 0, &fs.PathError{Op: "getflags", Path: of.Name(), Err: err}
	}
	return v, nil
}

// setAttrs sets the attribute flags of f, a file of the os backend.
func setAttrs(f File, flags uint32) error {
	of, ok := f.(*os.File)
	if !ok {
		return &fs.PathError{Op: "setflags", Err: errors.ErrUnsupported}
	}
	if err := unix.IoctlSetPointerInt(int(of.Fd()), unix.FS_IOC_SETFLAGS, int(flags)); err != nil {
		return &fs.PathError{Op: "setflags", Path: of.Name(), Err: err}
	}
	return nil
}
