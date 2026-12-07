//go:build linux && !wasip2

package errtext

import "syscall"

// errnoText returns the text of the error number e. On Linux, Go gives the
// text of glibc, as bash prints it.
func errnoText(e syscall.Errno) string {
	return e.Error()
}
