//go:build !wasip2

package pty

import "golang.org/x/sys/unix"

const (
	getTermios = unix.TCGETS
	setTermios = unix.TCSETS
	utf8Input  = unix.IUTF8
	// pendingInput is the ioctl for the number of bytes that a read can get.
	pendingInput = unix.TIOCINQ
)
