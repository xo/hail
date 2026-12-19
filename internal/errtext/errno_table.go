//go:build (!linux || wasip2) && !windows

package errtext

// This file stands in for errno_other.go on every system but Linux and
// Windows. bash on Linux is the reference (D43), and it prints the text of
// glibc. Go gives some error numbers another text in the WebAssembly
// builds, such as "Try again" for EAGAIN, and TinyGo gives only "errno" and
// the number. On macOS and the BSD systems Go gives the text of their own C
// library. So the shell keeps the text of glibc for each error number that
// it can print.

import "syscall"

// errnoTexts holds the text of glibc for each error number that a file, a
// descriptor, a socket or the shell itself can give.
var errnoTexts = map[syscall.Errno]string{
	syscall.EADDRINUSE:    "Address already in use",
	syscall.EADDRNOTAVAIL: "Cannot assign requested address",
	syscall.EAFNOSUPPORT:  "Address family not supported by protocol",
	syscall.ECONNABORTED:  "Software caused connection abort",
	syscall.ECONNREFUSED:  "Connection refused",
	syscall.ECONNRESET:    "Connection reset by peer",
	syscall.EHOSTUNREACH:  "No route to host",
	syscall.ENETUNREACH:   "Network is unreachable",
	syscall.ENOTCONN:      "Transport endpoint is not connected",
	syscall.ETIMEDOUT:     "Connection timed out",
	syscall.E2BIG:         "Argument list too long",
	syscall.EACCES:        "Permission denied",
	syscall.EAGAIN:        "Resource temporarily unavailable",
	syscall.EBADF:         "Bad file descriptor",
	syscall.EBADMSG:       "Bad message",
	syscall.EBUSY:         "Device or resource busy",
	syscall.EDQUOT:        "Disk quota exceeded",
	syscall.EEXIST:        "File exists",
	syscall.EFBIG:         "File too large",
	syscall.EIDRM:         "Identifier removed",
	syscall.EILSEQ:        "Invalid or incomplete multibyte or wide character",
	syscall.EINTR:         "Interrupted system call",
	syscall.EINVAL:        "Invalid argument",
	syscall.EIO:           "Input/output error",
	syscall.EISDIR:        "Is a directory",
	syscall.ELOOP:         "Too many levels of symbolic links",
	syscall.EMFILE:        "Too many open files",
	syscall.EMLINK:        "Too many links",
	syscall.ENAMETOOLONG:  "File name too long",
	syscall.ENFILE:        "Too many open files in system",
	syscall.ENODEV:        "No such device",
	syscall.ENOENT:        "No such file or directory",
	syscall.ENOEXEC:       "Exec format error",
	syscall.ENOMEM:        "Cannot allocate memory",
	syscall.ENOSPC:        "No space left on device",
	syscall.ENOSYS:        "Function not implemented",
	syscall.ENOTDIR:       "Not a directory",
	syscall.ENOTEMPTY:     "Directory not empty",
	syscall.ENOTSUP:       "Operation not supported",
	syscall.ENOTTY:        "Inappropriate ioctl for device",
	syscall.ENXIO:         "No such device or address",
	syscall.EOVERFLOW:     "Value too large for defined data type",
	syscall.EPERM:         "Operation not permitted",
	syscall.EPIPE:         "Broken pipe",
	syscall.ERANGE:        "Numerical result out of range",
	syscall.EROFS:         "Read-only file system",
	syscall.ESPIPE:        "Illegal seek",
	syscall.ESRCH:         "No such process",
	syscall.EXDEV:         "Invalid cross-device link",
}

// errnoText returns the text of glibc for the error number e, or the text
// that Go gives for a number that the table does not hold.
func errnoText(e syscall.Errno) string {
	if s, ok := errnoTexts[e]; ok {
		return s
	}
	// glibc gives EOPNOTSUPP the number of ENOTSUP. macOS and the BSD
	// systems give it a number and a text of its own, for a socket.
	if e == syscall.EOPNOTSUPP {
		return "Operation not supported"
	}
	return e.Error()
}
