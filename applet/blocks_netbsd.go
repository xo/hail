package applet

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The questions to a disk, from <sys/dkio.h>.
const (
	ioctlMediaSize = 0x40086484 // DIOCGMEDIASIZE
	ioctlWedgeInfo = 0x40d0647a // DIOCGWEDGEINFO
)

// readDevices returns the disks and the wedges of hw.disknames, and the
// partitions of a label that are mounted. A user who can read the nodes, as
// root and the group operator can, also gets the sizes, and the disk of each
// wedge.
func readDevices(mounts []MountPoint) ([]*BlockDevice, error) {
	list, err := unix.Sysctl("hw.disknames")
	if err != nil {
		return nil, fmt.Errorf("hw.disknames: %w", err)
	}
	devs := namedDisks(diskNames(list), mounts)
	for _, d := range devs {
		if strings.HasPrefix(d.Name, "dk") {
			d.Type = "part"
			if b := askDisk("/dev/r"+d.Name, ioctlWedgeInfo, wedgeSize); b != nil {
				readWedge(d, b)
			}
			continue
		}
		if d.Type == "part" {
			continue
		}
		// The partition d is the whole disk on x86, and c elsewhere.
		raw := "c"
		if runtime.GOARCH == "amd64" || runtime.GOARCH == "386" {
			raw = "d"
		}
		if b := askDisk("/dev/r"+d.Name+raw, ioctlMediaSize, 8); b != nil {
			d.Size = mediaSize(b)
		}
	}
	return parentsFirst(devs), nil
}

// askDisk asks the question req of the node name, whose answer has size
// bytes. It returns nil when it cannot.
func askDisk(name string, req uint, size int) []byte {
	fd, err := unix.Open(name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	defer unix.Close(fd)
	b := make([]byte, size)
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(unsafe.Pointer(&b[0]))); e != 0 {
		return nil
	}
	return b
}
