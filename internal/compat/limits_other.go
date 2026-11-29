//go:build !linux

package compat

// hostLimit reports that the limits of hostLimitCases are not known here.
// The cases that print them are cases of Linux.
func hostLimit(byte) (string, bool) {
	return "", false
}
