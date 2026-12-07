//go:build linux && !wasip2 && (ppc || ppc64 || ppc64le)

package applet

import "golang.org/x/sys/unix"

// The requests that read and change the settings of a terminal. The
// struct termios of PowerPC holds the speeds, so TCGETS reads them.
const (
	reqGetAttr      = unix.TCGETS
	reqSetAttr      = unix.TCSETS
	reqSetAttrDrain = unix.TCSETSW
	reqSetAttrFlush = unix.TCSETSF
)
