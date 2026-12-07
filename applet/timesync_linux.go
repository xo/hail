//go:build linux && !wasip2

package applet

import "golang.org/x/sys/unix"

// Synced reads the state of the clock with adjtimex(2).
func (systemClock) Synced() (bool, int64, bool) {
	var tx unix.Timex
	state, err := unix.Adjtimex(&tx)
	if err != nil {
		return false, 0, false
	}
	return state != unix.TIME_ERROR && tx.Status&unix.STA_UNSYNC == 0, int64(tx.Maxerror), true
}
