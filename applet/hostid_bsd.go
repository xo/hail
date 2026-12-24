//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"fmt"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/vfs"
)

// systemHostID returns kern.hostid, as gethostid(3) of these systems gives
// it. The file /etc/hostid of FreeBSD holds a UUID as text, and not the four
// bytes that glibc writes, so systemHostID does not read it.
func systemHostID(vfs.Namespace) (uint32, error) {
	b, err := unix.SysctlRaw("kern.hostid")
	if err != nil {
		return 0, fmt.Errorf("kern.hostid: %w", err)
	}
	id, ok := hostIDOf(b)
	if !ok {
		return 0, fmt.Errorf("kern.hostid: %d bytes: %w", len(b), unsupported)
	}
	return id, nil
}
