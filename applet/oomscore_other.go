//go:build !linux || wasip2

package applet

// hostOOMScores returns nil: only Linux has the scores.
func hostOOMScores() OOMScores { return nil }
