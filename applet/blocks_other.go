//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows

package applet

// hostBlocks returns nil, because Linux gives its block devices under
// /sys/block, and the other systems have none.
func hostBlocks() Blocks {
	return nil
}
