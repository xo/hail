//go:build darwin || dragonfly || netbsd || openbsd

package applet

import "fmt"

// Mount fails, because mount(2) of the system takes a structure of its own for
// each type of file system. The programs /sbin/mount_TYPE of the system hold
// them, and the applet mount runs these.
func (systemMounter) Mount(MountRequest) error {
	return fmt.Errorf("mount: %w", unsupported)
}
