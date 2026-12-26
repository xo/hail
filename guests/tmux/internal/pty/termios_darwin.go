package pty

import "golang.org/x/sys/unix"

const (
	getTermios = unix.TIOCGETA
	setTermios = unix.TIOCSETA
	utf8Input  = unix.IUTF8
	// pendingInput is the ioctl for the number of bytes that a read can get.
	pendingInput = 0x4004667f // FIONREAD, which x/sys does not have
)
