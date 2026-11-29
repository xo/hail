//go:build unix && !wasip2

package vfs

import "syscall"

// openCloexec is the flag that opens a file with close-on-exec. Go adds it in
// the os package itself, and TinyGo 0.44.0 does not, so without it every file
// that hail opens reaches every child that proc starts (W22).
const openCloexec = syscall.O_CLOEXEC
