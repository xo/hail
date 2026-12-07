//go:build unix

package main

import "syscall"

// setUmask sets the umask of the recorder, which the reference inherits, and
// returns the old one.
func setUmask(mask int) int {
	return syscall.Umask(mask)
}
