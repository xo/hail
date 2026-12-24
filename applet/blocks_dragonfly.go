package applet

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// readDevices returns the disks of kern.disks, and their partitions that are
// mounted.
func readDevices(mounts []MountPoint) ([]*BlockDevice, error) {
	list, err := unix.Sysctl("kern.disks")
	if err != nil {
		return nil, fmt.Errorf("kern.disks: %w", err)
	}
	return namedDisks(diskNames(list), mounts), nil
}
