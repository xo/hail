package applet

import (
	"encoding/binary"
	"strings"
)

// SCSIBus lists the devices of SCSI of a system without /sys/bus/scsi, for
// lsscsi.
type SCSIBus interface {
	// SCSIDevices returns the disks and the drives for CDs that have an
	// address of SCSI.
	SCSIDevices() ([]SCSIDevice, error)
}

// SCSIDevice is a logical unit of SCSI.
type SCSIDevice struct {
	Host, Channel, Target int
	LUN                   uint64
	// Type is the type of the device, as SPC counts them.
	Type                    uint8
	Vendor, Model, Revision string
	// Name is the name of the node in /dev, such as "sda".
	Name string
	// Transport is the bus of the device, as lsblk names it, or "".
	Transport string
	// Size is the size in bytes, or 0 when it is not known, and Sector the
	// size of a sector.
	Size, Sector uint64
}

// readSCSIAddress decodes SCSI_ADDRESS of <ntddscsi.h> of Windows, which has
// its own length first.
func readSCSIAddress(b []byte) (d SCSIDevice, ok bool) {
	if len(b) < 8 || binary.LittleEndian.Uint32(b) < 8 {
		return SCSIDevice{}, false
	}
	return SCSIDevice{Host: int(b[4]), Channel: int(b[5]), Target: int(b[6]), LUN: uint64(b[7])}, true
}

// readSCSIDescriptor adds a STORAGE_DEVICE_DESCRIPTOR of Windows to d.
func readSCSIDescriptor(d SCSIDevice, b []byte) SCSIDevice {
	var disk windowsDisk
	disk.readDescriptor(b)
	d.Vendor, d.Model, d.Transport = disk.vendor, disk.model, busNames[disk.bus]
	if len(b) < 32 {
		return d
	}
	d.Type = b[8] & 0x1f
	if at := uint64(binary.LittleEndian.Uint32(b[20:])); at != 0 && at < uint64(len(b)) {
		s, _, _ := strings.Cut(string(b[at:]), "\x00")
		d.Revision = strings.TrimSpace(s)
	}
	return d
}
