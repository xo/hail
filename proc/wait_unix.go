//go:build !tinygo && unix && !netbsd

package proc

import "golang.org/x/sys/unix"

// waitContinued is the option of wait4 that reports a child that went on
// after a stop.
const waitContinued = unix.WCONTINUED
