//go:build !freebsd && !netbsd && !openbsd && !darwin && !windows

package applet

import "github.com/xo/hail/vfs"

// systemProcs returns the part Procs of the system, which reads /proc.
// DragonFly BSD has no /proc of Linux, so every read fails there.
func systemProcs() Procs {
	return &FileProcs{FS: vfs.OS()}
}
