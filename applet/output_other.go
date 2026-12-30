//go:build !unix || tinygo || wasip2

package applet

import (
	"errors"
	"os"
)

// wakeRead does nothing. The files of TinyGo have no deadline, and a read of
// a pipe of Windows does not end before its data comes. The copy of an
// output then ends with its pipe.
func wakeRead(*os.File) {}

// readReady fails where wakeRead does nothing.
func readReady(*os.File, []byte) (int, error) {
	return 0, errors.ErrUnsupported
}
