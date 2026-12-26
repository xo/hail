package applet

import (
	"strconv"

	"golang.org/x/sys/windows"
)

// ioctlPerformance is IOCTL_DISK_PERFORMANCE, which needs no right on the
// disk.
const ioctlPerformance = 0x00070020

// DiskCounters asks each disk for its counters. A disk has the name that
// BlockDevices gives it.
func (hostDiskIO) DiskCounters() ([]DiskCounter, error) {
	boot := bootTicks()
	var disks []DiskCounter
	for n := range uint32(maxDisks) {
		h, err := openDevice(`\\.\PhysicalDrive` + strconv.FormatUint(uint64(n), 10))
		if err != nil {
			continue
		}
		if d, ok := decodeWindowsDisk("sd"+diskLetters(n), control(h, ioctlPerformance, nil, 128), boot); ok {
			disks = append(disks, d)
		}
		_ = windows.CloseHandle(h)
	}
	return disks, nil
}

// bootTicks returns the time of the start of the system, in units of 100 ns
// since 1601.
func bootTicks() uint64 {
	t := windows.NsecToFiletime(bootTime().UnixNano())
	return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime)
}
