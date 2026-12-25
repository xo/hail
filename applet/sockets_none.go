//go:build (tinygo && !linux) || wasip2 || js

package applet

// systemSockets is the part Sockets in a browser, which gives a program no
// sockets (D80), and under TinyGo on a system other than Linux, where the
// package net of TinyGo does not reach the sockets of the system. Every call
// fails.
type systemSockets struct {
	noSockets
}
