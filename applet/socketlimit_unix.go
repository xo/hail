//go:build unix && !wasip2

package applet

import (
	"math"

	"golang.org/x/sys/unix"
)

// socketsWithoutLimit is the number of sockets for a process with no limit
// of open files.
const socketsWithoutLimit = 1024

// OpenFiles returns the soft limit of open files of the process.
func (systemSockets) OpenFiles() (int, bool) {
	var l unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &l); err != nil {
		return 0, false
	}
	// Cur is signed on some systems, and its largest values mean that there
	// is no limit.
	if n := uint64(l.Cur); n < math.MaxInt32 {
		return int(n), true
	}
	return 0, false
}
