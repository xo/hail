//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package applet

// hostParams returns nil, because Linux gives its parameters as the files
// of /proc/sys, and the other systems have none.
func hostParams() Params {
	return nil
}
