//go:build unix && !wasip2

package applet

import (
	"math"

	"golang.org/x/sys/unix"
)

// Limit returns the soft limit of the resource r.
func (systemLimits) Limit(r Resource) (uint64, error) {
	num := signalLimit
	switch r {
	case PendingSignals:
	case OpenFiles:
		num = unix.RLIMIT_NOFILE
	case Processes:
		num = unix.RLIMIT_NPROC
	case StackSize:
		num = unix.RLIMIT_STACK
	default:
		return 0, unsupported
	}
	if num < 0 {
		return 0, unsupported
	}
	var l unix.Rlimit
	if err := unix.Getrlimit(num, &l); err != nil {
		return 0, err
	}
	// Cur is signed on some systems. The largest number, with a sign or
	// without one, means that there is no limit.
	if n := uint64(l.Cur); n < math.MaxInt64 {
		return n, nil
	}
	return NoLimit, nil
}
