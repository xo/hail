//go:build !unix || wasip2

package interp

import "time"

// monoSeconds returns the seconds of the wall clock, where hail reads no
// monotonic clock of the system.
func monoSeconds() int64 {
	return time.Now().Unix()
}
