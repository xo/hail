//go:build unix && !linux && !wasip2

package applet

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// systemResource returns the numbers of the resources that not every system
// has. The number of RLIMIT_AS is another one on each system, and OpenBSD has
// none.
func systemResource(r Resource) (int, bool) {
	if r != AddressSpace {
		return 0, false
	}
	switch runtime.GOOS {
	case "darwin":
		return 5, true
	case "freebsd", "netbsd", "dragonfly":
		return 10, true
	}
	return 0, false
}

// prlimit fails: hail knows no call that gives the limits of another process
// here.
func prlimit(int, int, *unix.Rlimit, *unix.Rlimit) error { return unsupported }

// SetProcLimit fails, as prlimit.
func (systemProcLimits) SetProcLimit(int, Resource, uint64, uint64) error { return unsupported }
