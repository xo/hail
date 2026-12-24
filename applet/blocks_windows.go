package applet

import (
	"strconv"

	"golang.org/x/sys/windows"
)

// The questions to a disk or to a volume. None of them needs a right on the
// device, so a user who is not an administrator can ask them.
const (
	ioctlGeometry = 0x000700a0 // IOCTL_DISK_GET_DRIVE_GEOMETRY_EX
	ioctlLayout   = 0x00070050 // IOCTL_DISK_GET_DRIVE_LAYOUT_EX
	ioctlQuery    = 0x002d1400 // IOCTL_STORAGE_QUERY_PROPERTY
	ioctlExtents  = 0x00560000 // IOCTL_VOLUME_GET_VOLUME_DISK_EXTENTS
)

// maxDisks bounds the numbers of the disks that hail tries. Windows leaves a
// number free when a disk goes away.
const maxDisks = 128

// systemBlocks is the part Blocks of Windows.
type systemBlocks struct{}

// hostBlocks returns the part Blocks of the system.
func hostBlocks() Blocks {
	return systemBlocks{}
}

// BlockDevices returns the disks and their partitions.
func (systemBlocks) BlockDevices() ([]BlockDevice, error) {
	var disks []windowsDisk
	for n := range uint32(maxDisks) {
		h, err := openDevice(`\\.\PhysicalDrive` + strconv.FormatUint(uint64(n), 10))
		if err != nil {
			continue
		}
		d := windowsDisk{number: n}
		d.readGeometry(control(h, ioctlGeometry, nil, 4096))
		// The query is StorageDeviceProperty, 0, and PropertyStandardQuery,
		// 0.
		d.readDescriptor(control(h, ioctlQuery, make([]byte, 12), 4096))
		d.readLayout(control(h, ioctlLayout, nil, layoutHeader+256*layoutEntry))
		_ = windows.CloseHandle(h)
		disks = append(disks, d)
	}
	volumes, err := readVolumes()
	if err != nil {
		return nil, err
	}
	extents := make(map[byte][]windowsExtent)
	for _, v := range volumes {
		if v.kind == driveRemote {
			continue
		}
		h, err := openDevice(`\\.\` + string(v.letter) + ":")
		if err != nil {
			continue
		}
		extents[v.letter] = readExtents(control(h, ioctlExtents, nil, 8+64*24))
		_ = windows.CloseHandle(h)
	}
	return values(windowsDevices(disks, volumes, extents)), nil
}

// openDevice opens the device name with no right on it, only to ask about
// it.
func openDevice(name string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

// control asks the question code of h, with the input in, and returns the
// answer, of at most size bytes, or nil when h gives none.
func control(h windows.Handle, code uint32, in []byte, size int) []byte {
	out := make([]byte, size)
	var inp *byte
	if len(in) > 0 {
		inp = &in[0]
	}
	var n uint32
	if err := windows.DeviceIoControl(h, code, inp, uint32(len(in)), &out[0], uint32(len(out)), &n, nil); err != nil {
		return nil
	}
	return out[:min(int(n), len(out))]
}
