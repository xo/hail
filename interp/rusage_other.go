//go:build !unix || wasip2

package interp

import "time"

// cpuTimes returns zero. W12 and W13 read the times of the processor on
// Windows and in WebAssembly.
func cpuTimes() (user, sys time.Duration) {
	return 0, 0
}

// processTimes returns zero, as cpuTimes does.
func processTimes() (user, sys, cuser, csys time.Duration) {
	return 0, 0, 0, 0
}
