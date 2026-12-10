//go:build linux && !wasip2

package applet

import "golang.org/x/sys/unix"

// The requests that read and set the mode of a terminal for a session. The
// set waits until the output is written.
const (
	reqGetMode = unix.TCGETS
	reqSetMode = unix.TCSETSW
)
