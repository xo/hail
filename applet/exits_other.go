//go:build (!linux && !darwin && !freebsd && !netbsd && !openbsd && !windows) || wasip2

package applet

// Watch fails: the system has no processes that hail can wait for.
func (systemExits) Watch() (ExitSet, error) { return nil, unsupported }
