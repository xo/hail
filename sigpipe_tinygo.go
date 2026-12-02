//go:build tinygo && unix && !wasip2

package main

import (
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

// handleSIGPIPE makes a write to a pipe with no reader fail with EPIPE,
// instead of ending hail. The runtime of Go does this for each descriptor
// but 1 and 2, and the runtime of TinyGo does not. A builtin in a stage of
// a pipeline then ends its stage, and not the shell.
//
// hail handles the signal, and does not ignore it, so that a child starts
// with the default action, as the spawner of proc resets each handled
// signal (D24). It runs once, at start-up. When hail started with SIGPIPE
// ignored, a write fails with EPIPE already, and the signal stays ignored,
// so that the shell sees that it started so (interp.Shell.HandleSignals).
func handleSIGPIPE() {
	// The first word of an action is its handler, and 1 is SIG_IGN.
	var act [8]uintptr
	_, _, e := syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(syscall.SIGPIPE), 0, uintptr(unsafe.Pointer(&act)), 8, 0, 0)
	if e == 0 && act[0] == 1 {
		return
	}
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGPIPE)
	go func() {
		for range c {
		}
	}()
}
