//go:build linux && !wasip2

package applet

import "golang.org/x/sys/unix"

// signalLimit is the number of the limit PendingSignals.
const signalLimit = unix.RLIMIT_SIGPENDING
