//go:build !unix || wasip2 || (tinygo && !linux)

package sigdie

import "syscall"

// Ignored reports whether the process started with the signal sig ignored.
// This system gives no such record, so Ignored is false.
func Ignored(syscall.Signal) bool {
	return false
}
