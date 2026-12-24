package applet

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// readDevices returns the disks of hw.disknames, and their partitions that
// are mounted.
func readDevices(mounts []MountPoint) ([]*BlockDevice, error) {
	list, err := unix.Sysctl("hw.disknames")
	if err != nil {
		return nil, fmt.Errorf("hw.disknames: %w", err)
	}
	return namedDisks(diskNames(list), mounts), nil
}
