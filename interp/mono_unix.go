//go:build unix && !wasip2

package interp

import "golang.org/x/sys/unix"

// monoSeconds returns the seconds of the monotonic clock of the system, as
// $BASH_MONOSECONDS gives them.
func monoSeconds() int64 {
	var ts unix.Timespec
	if unix.ClockGettime(clockMonotonic, &ts) != nil {
		return 0
	}
	return int64(ts.Sec)
}
