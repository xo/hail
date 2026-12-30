//go:build unix && !wasip2

package syntax

import (
	"time"

	"golang.org/x/sys/unix"
)

// usedTime returns the time of the processor that the process used so far.
// The time on the clock also counts the time while other programs run.
func usedTime() time.Duration {
	var ru unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &ru); err != nil {
		panic(err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
