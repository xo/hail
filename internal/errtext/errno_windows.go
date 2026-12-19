package errtext

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// winErrnoTexts holds the text that bash on Windows prints for an error of
// Windows. Cygwin, under MSYS2 and Git for Windows, maps the error to an
// error number of Unix, in the table of its errno.cc, and prints the text
// of that number. So bash there prints "No such file or directory" where
// Windows says "The system cannot find the file specified."
var winErrnoTexts = map[syscall.Errno]string{
	windows.ERROR_FILE_NOT_FOUND:        "No such file or directory",
	windows.ERROR_PATH_NOT_FOUND:        "No such file or directory",
	windows.ERROR_INVALID_NAME:          "No such file or directory",
	windows.ERROR_BAD_PATHNAME:          "No such file or directory",
	windows.ERROR_BAD_NETPATH:           "No such file or directory",
	windows.ERROR_ACCESS_DENIED:         "Permission denied",
	windows.ERROR_FILE_EXISTS:           "File exists",
	windows.ERROR_ALREADY_EXISTS:        "File exists",
	windows.ERROR_DIRECTORY:             "Not a directory",
	windows.ERROR_DIR_NOT_EMPTY:         "Directory not empty",
	windows.ERROR_INVALID_HANDLE:        "Bad file descriptor",
	windows.ERROR_BROKEN_PIPE:           "Broken pipe",
	windows.ERROR_NO_DATA:               "Broken pipe",
	windows.ERROR_TOO_MANY_OPEN_FILES:   "Too many open files",
	windows.ERROR_NOT_ENOUGH_MEMORY:     "Cannot allocate memory",
	windows.ERROR_BAD_EXE_FORMAT:        "Exec format error",
	windows.ERROR_FILENAME_EXCED_RANGE:  "File name too long",
	windows.ERROR_DISK_FULL:             "No space left on device",
	windows.ERROR_INVALID_PARAMETER:     "Invalid argument",
	windows.ERROR_SHARING_VIOLATION:     "Device or resource busy",
	windows.ERROR_CANNOT_MAKE:           "Operation not permitted",
	windows.ERROR_PRIVILEGE_NOT_HELD:    "Operation not permitted",
	windows.ERROR_CANT_RESOLVE_FILENAME: "Too many levels of symbolic links",
	windows.ERROR_INVALID_DRIVE:         "No such device",
	windows.ERROR_NOT_SAME_DEVICE:       "Invalid cross-device link",
	windows.ERROR_NOT_SUPPORTED:         "Function not implemented",
	windows.ERROR_WRITE_PROTECT:         "Read-only file system",
	windows.WSAEADDRINUSE:               "Address already in use",
	windows.WSAEADDRNOTAVAIL:            "Cannot assign requested address",
	windows.WSAEAFNOSUPPORT:             "Address family not supported by protocol",
	windows.WSAECONNABORTED:             "Software caused connection abort",
	windows.WSAECONNREFUSED:             "Connection refused",
	windows.WSAECONNRESET:               "Connection reset by peer",
	windows.WSAEHOSTUNREACH:             "No route to host",
	windows.WSAENETUNREACH:              "Network is unreachable",
	windows.WSAETIMEDOUT:                "Connection timed out",
}

// errnoText returns the text of the error number e as bash on Windows
// prints it. An error number that Go makes up for Windows, such as
// syscall.ENOENT, has the text of Unix already.
func errnoText(e syscall.Errno) string {
	if t, ok := winErrnoTexts[e]; ok {
		return t
	}
	return e.Error()
}
