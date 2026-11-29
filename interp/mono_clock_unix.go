//go:build unix && !netbsd && !wasip2

package interp

import "golang.org/x/sys/unix"

// clockMonotonic is the clock that monoSeconds reads.
const clockMonotonic = unix.CLOCK_MONOTONIC
