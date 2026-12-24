package applet

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// readDevices returns the providers of GEOM, which every user can read.
func readDevices([]MountPoint) ([]*BlockDevice, error) {
	b, err := unix.SysctlRaw("kern.geom.conftxt")
	if err != nil {
		return nil, fmt.Errorf("kern.geom.conftxt: %w", err)
	}
	return geomDevices(string(b)), nil
}
