//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows

package applet

// hostMounts returns nil, because Linux gives its mounts in the file
// /proc/self/mountinfo, and the other systems have none.
func hostMounts() Mounts {
	return nil
}
