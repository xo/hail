// Package cerr gives the numbers and the texts of errors as C has them,
// because tmux prints them and sends the numbers between its processes.
//
// internal/errtext of hail gives the text of glibc on every system. C tmux gives
// the text of its own system, and so does this package (W285). The two agree on
// Linux.
package cerr

import (
	"errors"
	"io/fs"
	"strings"
	"syscall"
)

// Number returns the number of the system error in err. An error without one
// is EIO, and nil is 0.
func Number(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	if n := syscall.Errno(0); errors.As(err, &n) {
		return n
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return syscall.ENOENT
	case errors.Is(err, fs.ErrPermission):
		return syscall.EACCES
	case errors.Is(err, fs.ErrExist):
		return syscall.EEXIST
	case errors.Is(err, fs.ErrClosed):
		return syscall.EBADF
	}
	return syscall.EIO
}

// Text returns what strerror returns for err. Go has the same texts, but it
// starts them with a small letter.
func Text(err error) string {
	n := Number(err)
	if n == 0 {
		return "Success"
	}
	s := n.Error()
	return strings.ToUpper(s[:1]) + s[1:]
}
