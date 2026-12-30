//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package errno

import (
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// maxErrno is more than the largest number of an error of these systems.
const maxErrno = 256

// oneNotSup is true where EOPNOTSUPP and ENOTSUP have one number, as on
// FreeBSD.
const oneNotSup = int(unix.EOPNOTSUPP) == int(unix.ENOTSUP)

// newTexts holds the texts of the system for the errors that golang.org/x/sys
// names and package syscall does not know: EQFULL of macOS, and EINTEGRITY of
// FreeBSD.
var newTexts = map[string]string{
	"EINTEGRITY": "Integrity check failed",
	"EQFULL":     "Interface output queue is full",
}

// hostTable returns the errors of the system: the names of golang.org/x/sys,
// and the texts of the C library, which package syscall has.
func hostTable() []entry {
	var t []entry
	for n := 1; n < maxErrno; n++ {
		e := syscall.Errno(n)
		name := unix.ErrnoName(e)
		if name == "" {
			continue
		}
		text := e.Error()
		text = strings.ToUpper(text[:1]) + text[1:]
		if s, ok := newTexts[name]; ok {
			text = s
		}
		// The list of x/sys has one name for each number, and it is not
		// always the usual one. ELAST is a mark, and not an error.
		switch {
		case e == unix.EAGAIN:
			t = append(t, entry{"EAGAIN", n, text}, entry{"EWOULDBLOCK", n, text})
		case e == unix.EPROTO:
			t = append(t, entry{"EPROTO", n, text})
		case oneNotSup && e == unix.EOPNOTSUPP:
			t = append(t, entry{"EOPNOTSUPP", n, text}, entry{"ENOTSUP", n, text})
		case name != "ELAST":
			t = append(t, entry{name, n, text})
		}
	}
	return t
}
