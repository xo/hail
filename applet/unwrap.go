package applet

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// Unwrap returns the error inside an *fs.PathError or an *os.LinkError,
// so that a caller can compare it with an error number or wrap it again
// with the name as the user wrote it. An error that wraps fs.ErrNotExist,
// fs.ErrExist or fs.ErrPermission without a number, as a file system in
// memory can give, becomes ENOENT, EEXIST or EACCES.
func Unwrap(err error) error {
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		err = pe.Err
	case errors.As(err, &le):
		err = le.Err
	}
	var errno syscall.Errno
	switch {
	case errors.As(err, &errno):
		return errno
	case errors.Is(err, fs.ErrNotExist):
		return syscall.ENOENT
	case errors.Is(err, fs.ErrExist):
		return syscall.EEXIST
	case errors.Is(err, fs.ErrPermission):
		return syscall.EACCES
	case errors.Is(err, fs.ErrInvalid):
		return syscall.EINVAL
	}
	return err
}
