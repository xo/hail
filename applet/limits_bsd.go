//go:build unix && !linux && !wasip2

package applet

// signalLimit says that the system has no limit PendingSignals.
const signalLimit = -1
