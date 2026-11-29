//go:build unix && !linux && !netbsd

package interp

// realtimeSignals returns 0: the system has no real-time signals that
// bash names.
func realtimeSignals() (int, int) {
	return 0, 0
}
