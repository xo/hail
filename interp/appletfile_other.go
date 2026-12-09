//go:build (!linux && !windows) || wasip2

package interp

import (
	"io/fs"

	"github.com/xo/hail/vfs"
)

// runsAsIs reports false: hail cannot tell here whether the file system of
// the file runs programs, so every file runs as a program (D56).
func (b *hailBinary) runsAsIs(fs.FS, string) bool {
	return false
}

// confined reports false. Every file runs as a program here, and an applet
// that no file names runs only through applet_fallback.
func confined(vfs.Namespace) bool {
	return false
}
