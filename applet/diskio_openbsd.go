package applet

import (
	"errors"
	"fmt"
	"strconv"
)

// DiskCounters reads the table of the disks of the kernel.
func (hostDiskIO) DiskCounters() ([]DiskCounter, error) {
	if strconv.IntSize != 64 {
		return nil, fmt.Errorf("reading hw.diskstats: %w", errors.ErrUnsupported)
	}
	b, err := sysctlTable("hw.diskstats")
	if err != nil {
		return nil, err
	}
	return decodeOpenBSDDisks(b)
}
