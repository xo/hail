//go:build !wasip2

package pty

import "golang.org/x/sys/unix"

const (
	getTermios = unix.TCGETS
	setTermios = unix.TCSETS
	utf8Input  = unix.IUTF8
)
