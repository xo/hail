//go:build unix && !linux

package compat

// KillLeftovers does nothing, because only Linux has the scopes of systemd
// that Contain makes.
func KillLeftovers() {}
