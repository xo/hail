//go:build !linux || wasip2

package reset

import "github.com/xo/hail/applet"

// The places of the characters of -e, -i and -k, which hail knows only on
// Linux.
const (
	indexErase = -1
	indexIntr  = -1
	indexKill  = -1
)

// sane returns t. The part Terms of the host is only on Linux.
func sane(t applet.Termios) applet.Termios {
	return t
}
