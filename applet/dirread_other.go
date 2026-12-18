//go:build !netbsd && !windows

package applet

import "github.com/xo/hail/vfs"

// guardDir returns f. The system fails a read of a directory with EISDIR
// itself.
func guardDir(f vfs.File, _ string, _ int) vfs.File {
	return f
}
