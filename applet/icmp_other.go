//go:build !((linux && !wasip2) || darwin || freebsd || netbsd || openbsd || dragonfly || (windows && !tinygo))

package applet

// systemPinger is the part Pinger of a system that gives a program no socket
// of ICMP, such as WASI and the browser. Every call fails.
type systemPinger struct {
	noPinger
}
