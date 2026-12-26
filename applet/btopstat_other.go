//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows

package applet

import "github.com/xo/hail/vfs"

// hostCounters returns the part Counters of the system, which reads /proc
// and /sys of Linux. Another system without them fails at each read.
func hostCounters() Counters {
	return &FileCounters{FS: vfs.OS(), Net: systemNetConfig{}}
}
