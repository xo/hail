package applet

import (
	"errors"
	"fmt"
	"strconv"
)

// freebsdDiskVersion is the version of struct devstat that hail reads.
const freebsdDiskVersion = 6

// DiskCounters reads the table of the devices of the kernel.
func (hostDiskIO) DiskCounters() ([]DiskCounter, error) {
	if v := sysctlNumber("kern.devstat.version"); v != freebsdDiskVersion || strconv.IntSize != 64 {
		return nil, fmt.Errorf("reading kern.devstat.all: version %d: %w", v, errors.ErrUnsupported)
	}
	b, err := sysctlTable("kern.devstat.all")
	if err != nil {
		return nil, err
	}
	return decodeFreeBSDDisks(b)
}
