//go:build !wasip1 && !js && !windows && !wasip2

package interp

import "syscall"

// errnoText returns the text of the error number e. Go gives the text of
// the C library of the system.
func errnoText(e syscall.Errno) string {
	return e.Error()
}
