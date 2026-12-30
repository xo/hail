//go:build !tinygo || !linux || wasip2

package applet

// lostReader reports nothing here. A write of Go to a pipe that no process
// reads fails with EPIPE.
func (inv *Invocation) lostReader(error) bool { return false }
