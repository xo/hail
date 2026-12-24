package applet

import (
	"fmt"
	"io/fs"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/vfs"
)

// The questions to a disk, from <sys/disk.h>.
const (
	ioctlBlockSize  = 0x40046418 // DKIOCGETBLOCKSIZE
	ioctlBlockCount = 0x40086419 // DKIOCGETBLOCKCOUNT
	ioctlWritable   = 0x4004641d // DKIOCISWRITABLE
)

// readDevices returns the disks of /dev. The framework IOKit knows more about
// them, but a program needs C to use it. Only root and the group operator can
// ask a disk for its size.
func readDevices([]MountPoint) ([]*BlockDevice, error) {
	fsys, name, err := vfs.OS().Resolve("/dev")
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("/dev: %w", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	devs := darwinDisks(names)
	for _, d := range devs {
		askDisk(d)
	}
	return devs, nil
}

// askDisk asks the disk d for its size.
func askDisk(d *BlockDevice) {
	fd, err := unix.Open("/dev/r"+d.Name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	var sector, writable uint32
	var count uint64
	ask := func(req uint, p unsafe.Pointer) bool {
		_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(p))
		return e == 0
	}
	if ask(ioctlBlockSize, unsafe.Pointer(&sector)) && ask(ioctlBlockCount, unsafe.Pointer(&count)) {
		d.Sector, d.Size = uint64(sector), uint64(sector)*count
	}
	if ask(ioctlWritable, unsafe.Pointer(&writable)) {
		d.ReadOnly = writable == 0
	}
}
