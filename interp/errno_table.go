//go:build wasip1 || js || wasip2

package interp

// This file stands in for errno_other.go in the WebAssembly builds. Go
// gives some error numbers there a text that differs from the C library of
// Linux, such as "Try again" for EAGAIN, and TinyGo gives only "errno" and
// the number. bash prints the text of glibc, so the shell keeps that text
// for each error number that it can print.

import "syscall"

// errnoTexts holds the text of glibc for each error number that a file, a
// descriptor or the shell itself can give.
var errnoTexts = map[syscall.Errno]string{
	syscall.E2BIG:        "Argument list too long",
	syscall.EACCES:       "Permission denied",
	syscall.EAGAIN:       "Resource temporarily unavailable",
	syscall.EBADF:        "Bad file descriptor",
	syscall.EBUSY:        "Device or resource busy",
	syscall.EEXIST:       "File exists",
	syscall.EFBIG:        "File too large",
	syscall.EINTR:        "Interrupted system call",
	syscall.EINVAL:       "Invalid argument",
	syscall.EIO:          "Input/output error",
	syscall.EISDIR:       "Is a directory",
	syscall.ELOOP:        "Too many levels of symbolic links",
	syscall.EMFILE:       "Too many open files",
	syscall.EMLINK:       "Too many links",
	syscall.ENAMETOOLONG: "File name too long",
	syscall.ENFILE:       "Too many open files in system",
	syscall.ENODEV:       "No such device",
	syscall.ENOENT:       "No such file or directory",
	syscall.ENOEXEC:      "Exec format error",
	syscall.ENOMEM:       "Cannot allocate memory",
	syscall.ENOSPC:       "No space left on device",
	syscall.ENOSYS:       "Function not implemented",
	syscall.ENOTDIR:      "Not a directory",
	syscall.ENOTEMPTY:    "Directory not empty",
	syscall.ENOTSUP:      "Operation not supported",
	syscall.ENOTTY:       "Inappropriate ioctl for device",
	syscall.ENXIO:        "No such device or address",
	syscall.EPERM:        "Operation not permitted",
	syscall.EPIPE:        "Broken pipe",
	syscall.ERANGE:       "Numerical result out of range",
	syscall.EROFS:        "Read-only file system",
	syscall.ESPIPE:       "Illegal seek",
	syscall.ESRCH:        "No such process",
	syscall.EXDEV:        "Invalid cross-device link",
}

// errnoText returns the text of glibc for the error number e, or the text
// that Go gives for a number that the table does not hold.
func errnoText(e syscall.Errno) string {
	if s, ok := errnoTexts[e]; ok {
		return s
	}
	return e.Error()
}
