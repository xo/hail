//go:build freebsd || netbsd || openbsd || dragonfly

package pty

import "golang.org/x/sys/unix"

const (
	getTermios = unix.TIOCGETA
	setTermios = unix.TIOCSETA
	// utf8Input is IUTF8, which x/sys does not have for these systems.
	utf8Input = 0
	// pendingInput is the ioctl for the number of bytes that a read can get.
	pendingInput = 0x4004667f // FIONREAD, which x/sys does not have
)
