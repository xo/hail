//go:build freebsd || netbsd || openbsd || dragonfly

package pty

import "golang.org/x/sys/unix"

const (
	getTermios = unix.TIOCGETA
	setTermios = unix.TIOCSETA
	// utf8Input is IUTF8, which x/sys does not have for these systems.
	utf8Input = 0
)
