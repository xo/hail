//go:build (!linux && !darwin && !freebsd && !openbsd && !netbsd && !windows) || wasip2

package server

// foregroundName returns the name of the program in front, or nothing. The
// files osdep-*.c of the other systems are not ported, and then the name
// comes from the command of the pane.
func (p *pane) foregroundName() string { return "" }

// foregroundPath returns the directory of the program in front, or nothing.
func (p *pane) foregroundPath() string { return "" }
