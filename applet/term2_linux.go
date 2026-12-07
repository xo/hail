//go:build linux && !wasip2 && !ppc && !ppc64 && !ppc64le

package applet

import "golang.org/x/sys/unix"

// The requests that read and change the settings of a terminal. TCGETS2
// and its kin read and write struct termios2, which holds the speeds in
// bits per second, so that a terminal can run at a speed that has no B
// constant, such as 12345.
const (
	reqGetAttr      = unix.TCGETS2
	reqSetAttr      = unix.TCSETS2
	reqSetAttrDrain = unix.TCSETSW2
	reqSetAttrFlush = unix.TCSETSF2
)
