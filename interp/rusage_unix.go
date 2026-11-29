//go:build unix && !wasip2

package interp

import (
	"time"

	"golang.org/x/sys/unix"
)

// cpuTimes returns the time of the processor that hail and its children
// that ended used, in user mode and in system mode.
func cpuTimes() (user, sys time.Duration) {
	u, s, cu, cs := processTimes()
	return u + cu, s + cs
}

// processTimes returns the time of the processor that hail used, in user
// mode and in system mode, and the same for its children that ended.
func processTimes() (user, sys, cuser, csys time.Duration) {
	var ru unix.Rusage
	if unix.Getrusage(unix.RUSAGE_SELF, &ru) == nil {
		user, sys = time.Duration(ru.Utime.Nano()), time.Duration(ru.Stime.Nano())
	}
	if unix.Getrusage(unix.RUSAGE_CHILDREN, &ru) == nil {
		cuser, csys = time.Duration(ru.Utime.Nano()), time.Duration(ru.Stime.Nano())
	}
	return user, sys, cuser, csys
}
