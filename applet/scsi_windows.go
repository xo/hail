package applet

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// ioctlSCSIAddress is IOCTL_SCSI_GET_ADDRESS, which needs no right on the
// device.
const ioctlSCSIAddress = 0x00041018

// maxCDs bounds the numbers of the drives for CDs that hail tries.
const maxCDs = 32

// systemSCSI is the part SCSI of Windows.
type systemSCSI struct{}

// hostSCSI returns the devices of SCSI of the system.
func hostSCSI() SCSIBus {
	return systemSCSI{}
}

// SCSIDevices asks each disk and each drive for its address. A disk has the
// name that BlockDevices gives it.
func (systemSCSI) SCSIDevices() ([]SCSIDevice, error) {
	var devs []SCSIDevice
	ask := func(path, name string) {
		h, err := openDevice(path)
		if err != nil {
			return
		}
		defer windows.CloseHandle(h)
		d, ok := readSCSIAddress(control(h, ioctlSCSIAddress, nil, 8))
		if !ok {
			return
		}
		d = readSCSIDescriptor(d, control(h, ioctlQuery, make([]byte, 12), 4096))
		var disk windowsDisk
		disk.readGeometry(control(h, ioctlGeometry, nil, 4096))
		d.Name, d.Size, d.Sector = name, disk.size, disk.sector
		devs = append(devs, d)
	}
	for n := range uint32(maxDisks) {
		ask(fmt.Sprintf(`\\.\PhysicalDrive%d`, n), "sd"+diskLetters(n))
	}
	for n := range maxCDs {
		ask(fmt.Sprintf(`\\.\CdRom%d`, n), fmt.Sprintf("sr%d", n))
	}
	return devs, nil
}
