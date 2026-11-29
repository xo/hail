//go:build tinygo && unix

package interp

import (
	"os"
	"os/signal"
	"syscall"
)

// The runtime of TinyGo ends the process on SIGPIPE, and a pipeline whose
// reader ends early raises it. hail handles the signal in main, and the
// tests handle it here, so that the write fails with EPIPE instead.
func init() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGPIPE)
	go func() {
		for range c {
		}
	}()
}
