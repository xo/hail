package applet

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// This file reads the structs that the disks of Windows answer with. It is
// plain code, so that its tests run on every system. Windows writes every
// number with its low byte first.

// windowsDisk is what Windows says about \\.\PhysicalDriveN.
type windowsDisk struct {
	// number is N.
	number uint32
	size   uint64
	sector uint64
	// vendor, model and serial come from the descriptor of the device.
	vendor, model, serial string
	removable             bool
	bus                   uint32
	table                 string
	parts                 []windowsPart
}

// windowsPart is a partition of a disk of Windows.
type windowsPart struct {
	number           uint64
	start, size      uint64
	typ, uuid, label string
}

// windowsExtent is the part of a disk that a volume lies on.
type windowsExtent struct {
	disk        uint32
	start, size uint64
}

// readGeometry reads b, a DISK_GEOMETRY_EX, into d.
func (d *windowsDisk) readGeometry(b []byte) {
	if len(b) < 32 {
		return
	}
	d.sector = uint64(binary.LittleEndian.Uint32(b[20:]))
	d.size = binary.LittleEndian.Uint64(b[24:])
}

// readDescriptor reads b, a STORAGE_DEVICE_DESCRIPTOR, into d. It holds the
// offsets of texts that end with a zero, or 0 for a text that the device
// lacks.
func (d *windowsDisk) readDescriptor(b []byte) {
	if len(b) < 32 {
		return
	}
	text := func(at int) string {
		off := uint64(binary.LittleEndian.Uint32(b[at:]))
		if off == 0 || off >= uint64(len(b)) {
			return ""
		}
		s, _, _ := strings.Cut(string(b[off:]), "\x00")
		return strings.TrimSpace(s)
	}
	d.removable = b[10] != 0
	d.vendor, d.model, d.serial = text(12), text(16), text(24)
	d.bus = binary.LittleEndian.Uint32(b[28:])
}

// The sizes of DRIVE_LAYOUT_INFORMATION_EX without its partitions, and of a
// PARTITION_INFORMATION_EX.
const (
	layoutHeader = 48
	layoutEntry  = 144
)

// readLayout reads b, a DRIVE_LAYOUT_INFORMATION_EX, into d.
func (d *windowsDisk) readLayout(b []byte) {
	if len(b) < layoutHeader {
		return
	}
	style, count := binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint32(b[4:])
	switch style {
	case 0:
		d.table = "dos"
	case 1:
		d.table = "gpt"
	default:
		return
	}
	b = b[layoutHeader:]
	for ; count > 0 && len(b) >= layoutEntry; count, b = count-1, b[layoutEntry:] {
		p := windowsPart{
			start:  binary.LittleEndian.Uint64(b[8:]),
			size:   binary.LittleEndian.Uint64(b[16:]),
			number: uint64(binary.LittleEndian.Uint32(b[24:])),
		}
		if style == 1 {
			p.typ, p.uuid = guidText(b[32:48]), guidText(b[48:64])
			var name []uint16
			for i := 72; i < layoutEntry; i += 2 {
				c := binary.LittleEndian.Uint16(b[i:])
				if c == 0 {
					break
				}
				name = append(name, c)
			}
			p.label = string(utf16.Decode(name))
		} else {
			if b[32] == 0 {
				// An entry of an MBR that no partition uses.
				continue
			}
			p.typ = "0x" + strconv.FormatUint(uint64(b[32]), 16)
		}
		if p.number == 0 || p.size == 0 {
			continue
		}
		d.parts = append(d.parts, p)
	}
}

// guidText returns the GUID in b as text, in lower case.
func guidText(b []byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x", binary.LittleEndian.Uint32(b),
		binary.LittleEndian.Uint16(b[4:]), binary.LittleEndian.Uint16(b[6:]), b[8:10], b[10:16])
}

// readExtents reads b, a VOLUME_DISK_EXTENTS.
func readExtents(b []byte) []windowsExtent {
	if len(b) < 8 {
		return nil
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[8:]
	var list []windowsExtent
	for ; count > 0 && len(b) >= 24; count, b = count-1, b[24:] {
		list = append(list, windowsExtent{
			disk:  binary.LittleEndian.Uint32(b),
			start: binary.LittleEndian.Uint64(b[8:]),
			size:  binary.LittleEndian.Uint64(b[16:]),
		})
	}
	return list
}

// busNames gives the transport of lsblk for a STORAGE_BUS_TYPE.
var busNames = map[uint32]string{
	1: "scsi", 2: "ata", 3: "ata", 4: "sbp", 6: "fc", 7: "usb", 9: "iscsi",
	10: "sas", 11: "sata", 12: "mmc", 13: "mmc", 17: "nvme",
}

// diskLetters returns the letters of the disk n in the names of Cygwin and
// of Linux: a, b, up to z, and then aa.
func diskLetters(n uint32) string {
	s := ""
	for i := int64(n); i >= 0; i = i/26 - 1 {
		s = string(rune('a'+i%26)) + s
	}
	return s
}

// windowsDevices returns the devices of the disks of Windows, with the
// volumes that lie on their partitions. extents holds the extents of each
// volume, by its letter. The names and the numbers are those of Cygwin and
// MSYS2: \\.\PhysicalDrive0 is sda, with the numbers 8:0, and its first
// partition is sda1.
func windowsDevices(disks []windowsDisk, volumes []windowsVolume, extents map[byte][]windowsExtent) []*BlockDevice {
	var devs []*BlockDevice
	used := make(map[byte]bool)
	// place puts the volumes that lie on the disk n from start to end on d.
	place := func(d *BlockDevice, n uint32, start, end uint64) {
		for _, v := range volumes {
			for _, e := range extents[v.letter] {
				if e.disk == n && e.start >= start && e.start < end {
					used[v.letter] = true
					d.alias(string(v.letter) + ":")
					d.FSType, d.Label = strings.ToLower(v.fstype), v.label
				}
			}
		}
	}
	for _, disk := range disks {
		d := &BlockDevice{
			Name: "sd" + diskLetters(disk.number), Type: "disk", Size: disk.size, Sector: disk.sector,
			Major: 8, Minor: uint64(disk.number) * 16, Removable: disk.removable, PartTable: disk.table,
			Vendor: disk.vendor, Model: disk.model, Serial: disk.serial, Transport: busNames[disk.bus],
		}
		d.alias("PhysicalDrive" + strconv.FormatUint(uint64(disk.number), 10))
		devs = append(devs, d)
		for _, p := range disk.parts {
			pd := &BlockDevice{
				Name: d.Name + strconv.FormatUint(p.number, 10), Type: "part", Parents: []string{d.Name},
				Size: p.size, Start: p.start, Sector: disk.sector, Major: 8, Minor: d.Minor + p.number,
				Removable: disk.removable, PartTable: disk.table, PartType: p.typ, PartUUID: p.uuid,
				PartLabel: p.label, PartNumber: p.number,
			}
			place(pd, disk.number, p.start, p.start+p.size)
			devs = append(devs, pd)
		}
		if len(disk.parts) == 0 {
			place(d, disk.number, 0, disk.size)
		}
	}
	// A drive of CDs is no disk, and has no extents.
	n := uint64(0)
	for _, v := range volumes {
		if v.kind != driveCDROM || used[v.letter] {
			continue
		}
		d := &BlockDevice{
			Name: "sr" + strconv.FormatUint(n, 10), Type: "rom", Size: v.size, Major: 11, Minor: n,
			ReadOnly: v.readOnly, Removable: true, FSType: strings.ToLower(v.fstype), Label: v.label,
		}
		d.alias(string(v.letter) + ":")
		devs = append(devs, d)
		n++
	}
	return devs
}
