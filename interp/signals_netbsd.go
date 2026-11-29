package interp

// realtimeSignals returns the first and the last real-time signal of
// NetBSD, SIGRTMIN and SIGRTMAX of its signal.h.
func realtimeSignals() (int, int) {
	return 33, 63
}
