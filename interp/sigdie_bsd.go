//go:build darwin || freebsd || netbsd

package interp

import (
	"os"
	"syscall"
	"time"

	"github.com/xo/hail/internal/sigdie"
)

// die ends hail with the signal n. It gives n its default action with a raw
// system call (sigdie.Default), because the runtime of Go keeps its own handler
// on most signals, and then sends n to hail.
func (h *sigHub) die(n int) {
	sigdie.Default(n)
	_ = syscall.Kill(os.Getpid(), syscall.Signal(n))
	time.Sleep(100 * time.Millisecond)
	os.Exit(128 + n)
}
