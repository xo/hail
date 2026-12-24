//go:build (!linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly) || wasip2

package applet

// guardMemory does nothing on this system.
func guardMemory() {}
