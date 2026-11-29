//go:build unix && !wasip2

package interp

// This file reads the name of the host from the system, for $HOSTNAME.
// TinyGo has no os.Hostname, so the name comes from uname.

import (
	"bytes"

	"golang.org/x/sys/unix"
)

// hostName returns the name of the host, or "".
func hostName() string {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return ""
	}
	name := u.Nodename[:]
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	return string(name)
}
