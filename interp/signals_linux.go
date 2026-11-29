//go:build linux && !wasip2

package interp

// realtimeSignals returns the first and the last real-time signal that the
// C library of Linux leaves to programs.
func realtimeSignals() (int, int) {
	return 34, 64
}
