//go:build !linux || wasip2

package applet

// hostFileProbe returns nil, because only Linux has these calls.
func hostFileProbe() FileProber {
	return nil
}
