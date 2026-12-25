//go:build !darwin && !windows

package applet

import "github.com/xo/hail/vfs"

// systemUsers returns the part Users of the system.
func systemUsers() Users {
	return &FileUsers{FS: vfs.OS()}
}
