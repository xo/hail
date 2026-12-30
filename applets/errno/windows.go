package errno

// windowsErrors holds the names and the numbers of errno.h of the C runtime
// of Microsoft, from "errno constants" of the documents of Microsoft, read
// on 2026-12-28. These are the numbers that a program in C sees on Windows,
// and not the error codes of the system.
var windowsErrors = []struct {
	name string
	num  int
}{
	{"EPERM", 1},
	{"ENOENT", 2},
	{"ESRCH", 3},
	{"EINTR", 4},
	{"EIO", 5},
	{"ENXIO", 6},
	{"E2BIG", 7},
	{"ENOEXEC", 8},
	{"EBADF", 9},
	{"ECHILD", 10},
	{"EAGAIN", 11},
	{"ENOMEM", 12},
	{"EACCES", 13},
	{"EFAULT", 14},
	{"EBUSY", 16},
	{"EEXIST", 17},
	{"EXDEV", 18},
	{"ENODEV", 19},
	{"ENOTDIR", 20},
	{"EISDIR", 21},
	{"EINVAL", 22},
	{"ENFILE", 23},
	{"EMFILE", 24},
	{"ENOTTY", 25},
	{"EFBIG", 27},
	{"ENOSPC", 28},
	{"ESPIPE", 29},
	{"EROFS", 30},
	{"EMLINK", 31},
	{"EPIPE", 32},
	{"EDOM", 33},
	{"ERANGE", 34},
	{"EDEADLK", 36},
	{"EDEADLOCK", 36},
	{"ENAMETOOLONG", 38},
	{"ENOLCK", 39},
	{"ENOSYS", 40},
	{"ENOTEMPTY", 41},
	{"EILSEQ", 42},
	{"STRUNCATE", 80},
	{"EADDRINUSE", 100},
	{"EADDRNOTAVAIL", 101},
	{"EAFNOSUPPORT", 102},
	{"EALREADY", 103},
	{"EBADMSG", 104},
	{"ECANCELED", 105},
	{"ECONNABORTED", 106},
	{"ECONNREFUSED", 107},
	{"ECONNRESET", 108},
	{"EDESTADDRREQ", 109},
	{"EHOSTUNREACH", 110},
	{"EIDRM", 111},
	{"EINPROGRESS", 112},
	{"EISCONN", 113},
	{"ELOOP", 114},
	{"EMSGSIZE", 115},
	{"ENETDOWN", 116},
	{"ENETRESET", 117},
	{"ENETUNREACH", 118},
	{"ENOBUFS", 119},
	{"ENODATA", 120},
	{"ENOLINK", 121},
	{"ENOMSG", 122},
	{"ENOPROTOOPT", 123},
	{"ENOSR", 124},
	{"ENOSTR", 125},
	{"ENOTCONN", 126},
	{"ENOTRECOVERABLE", 127},
	{"ENOTSOCK", 128},
	{"ENOTSUP", 129},
	{"EOPNOTSUPP", 130},
	{"EOTHER", 131},
	{"EOVERFLOW", 132},
	{"EOWNERDEAD", 133},
	{"EPROTO", 134},
	{"EPROTONOSUPPORT", 135},
	{"EPROTOTYPE", 136},
	{"ETIME", 137},
	{"ETIMEDOUT", 138},
	{"ETXTBSY", 139},
	{"EWOULDBLOCK", 140},
}

// windowsTexts holds the texts of the errors that Linux does not have.
var windowsTexts = map[string]string{
	"STRUNCATE": "String was truncated",
	"EOTHER":    "Other error",
}

// windowsTable returns the errors of Windows. An error has the text that hail
// prints for it on every system, which is that of glibc.
func windowsTable() []entry {
	texts := make(map[string]string, len(linuxTable))
	for _, e := range linuxTable {
		texts[e.name] = e.text
	}
	t := make([]entry, 0, len(windowsErrors))
	for _, e := range windowsErrors {
		text, ok := texts[e.name]
		if !ok {
			text = windowsTexts[e.name]
		}
		t = append(t, entry{e.name, e.num, text})
	}
	return t
}
