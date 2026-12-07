//go:build !linux || wasip2

package applet

// Synced reports that the system does not say.
func (systemClock) Synced() (bool, int64, bool) {
	return false, 0, false
}
