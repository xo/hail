//go:build unix && !wasip2

package main

import (
	"io/fs"
	"syscall"
)

// startUmask reads the umask of the process. syscall.Umask reads the umask
// only by setting it, so startUmask sets it back at once. It runs once, at
// start-up, which D7 allows. After that the shell keeps the umask as a
// field, and applies it to each file that it creates.
func startUmask() fs.FileMode {
	m := syscall.Umask(0)
	syscall.Umask(m)
	return fs.FileMode(m)
}
