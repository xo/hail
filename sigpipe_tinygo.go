//go:build tinygo && unix && !wasip2

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// handleSIGPIPE makes a write to a pipe with no reader fail with EPIPE,
// instead of ending hail. The runtime of Go does this for each descriptor
// but 1 and 2, and the runtime of TinyGo does not. A builtin in a stage of
// a pipeline then ends its stage, and not the shell.
//
// hail handles the signal, and does not ignore it, so that a child starts
// with the default action, as the spawner of proc resets each handled
// signal (D24). It runs once, at start-up.
func handleSIGPIPE() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGPIPE)
	go func() {
		for range c {
		}
	}()
}
