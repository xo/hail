// Package errtext gives the text that glibc gives for an error, such as "No
// such file or directory". bash on Linux is the reference (D43), and so is
// GNU on Linux for an applet (D51). The shell and the applets both print
// these texts.
package errtext

import (
	"errors"
	"io/fs"
	"strings"
	"syscall"
)

// Text returns the text that the C library gives for the error err, as bash
// and the GNU programs print it, such as "No such file or directory".
func Text(err error) string {
	var errno syscall.Errno
	switch {
	case errors.As(err, &errno):
		return Errno(errno)
	case errors.Is(err, fs.ErrNotExist):
		return "No such file or directory"
	case errors.Is(err, fs.ErrPermission):
		return "Permission denied"
	case errors.Is(err, fs.ErrExist):
		return "File exists"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return capitalize(pe.Err.Error())
	}
	return capitalize(err.Error())
}

// Errno returns the text of glibc for the error number e.
func Errno(e syscall.Errno) string {
	return capitalize(errnoText(e))
}

// capitalize returns s with its first letter in upper case.
func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
