package applet

import (
	"encoding/binary"
	"strconv"
	"strings"
)

// The file decodes what the systems other than Linux say about the devices
// of PCI. It builds everywhere, so that its tests run everywhere.

// The sizes of a record of PCIOCGETCONF of FreeBSD, on a system of 64 bits.
// FreeBSD 15 added fields to the end of the record.
const (
	confSize   = 128
	confSize14 = 48
)

// readConfs decodes the records of size bytes each of PCIOCGETCONF, as
// <sys/pciio.h> of FreeBSD describes them. A part of a record at the end does
// not count.
func readConfs(b []byte, size int) []PCIDevice {
	le := binary.LittleEndian
	var devs []PCIDevice
	for ; size >= confSize14 && len(b) >= size; b = b[size:] {
		// The driver has the 17 bytes from 22.
		name, _, _ := strings.Cut(string(b[22:39]), "\x00")
		devs = append(devs, PCIDevice{
			Domain: le.Uint32(b), Bus: b[4], Device: b[5], Function: b[6],
			SubVendorID: le.Uint16(b[10:]), SubDeviceID: le.Uint16(b[12:]),
			VendorID: le.Uint16(b[14:]), DeviceID: le.Uint16(b[16:]),
			Class: uint16(b[18])<<8 | uint16(b[19]), ProgIf: b[20], Revision: b[21],
			Driver: name,
		})
	}
	return devs
}

// pciHeaderSize is the size of the part of the configuration space that each
// device has.
const pciHeaderSize = 64

// scanPCI returns the devices of the bus bus of a system that only reads
// registers. read returns the register at the offset at of a function. A bus
// has at most maxDevices devices.
func scanPCI(domain uint32, bus uint8, maxDevices int, read func(dev, fn uint8, at int) (uint32, error)) []PCIDevice {
	var devs []PCIDevice
	for dev := range uint8(min(maxDevices, 32)) {
		functions := uint8(1)
		for fn := uint8(0); fn < functions; fn++ {
			id, err := read(dev, fn, 0)
			if vendor := id & 0xffff; err != nil || vendor == 0 || vendor == 0xffff {
				continue
			}
			conf := readRegisters(pciHeaderSize, func(at int) (uint32, error) { return read(dev, fn, at) })
			if len(conf) < pciHeaderSize {
				continue
			}
			if conf[0x0e]&0x80 != 0 {
				functions = 8
			}
			devs = append(devs, pciFromConfig(domain, bus, dev, fn, conf))
		}
	}
	return devs
}

// readRegisters returns the first n bytes of a configuration space. It stops
// at the first register that read cannot give.
func readRegisters(n int, read func(at int) (uint32, error)) []byte {
	b := make([]byte, 0, n)
	for at := 0; at < n; at += 4 {
		v, err := read(at)
		if err != nil {
			break
		}
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return b
}

// pciFromConfig returns the device whose header is conf.
func pciFromConfig(domain uint32, bus, dev, fn uint8, conf []byte) PCIDevice {
	le := binary.LittleEndian
	d := PCIDevice{
		Domain: domain, Bus: bus, Device: dev, Function: fn, Config: conf,
		VendorID: le.Uint16(conf), DeviceID: le.Uint16(conf[2:]),
		Revision: conf[8], ProgIf: conf[9], Class: le.Uint16(conf[10:]),
	}
	if conf[0x0e]&0x7f == 0 {
		d.SubVendorID, d.SubDeviceID = le.Uint16(conf[0x2c:]), le.Uint16(conf[0x2e:])
	}
	return d
}

// readPCINames decodes what SetupAPI of Windows says about a device: names
// such as `PCI\VEN_8086&DEV_100E&SUBSYS_11001AF4&REV_03` and
// `PCI\VEN_8086&DEV_100E&CC_020000`, the number of the bus with the segment
// above it, and the address with the device above the function.
func readPCINames(names []string, bus, addr uint32) (PCIDevice, bool) {
	d := PCIDevice{
		Domain: bus >> 8 & 0xffff, Bus: uint8(bus),
		Device: uint8(addr >> 16 & 31), Function: uint8(addr & 7),
	}
	found := false
	for _, name := range names {
		_, rest, _ := strings.Cut(name, `\`)
		for part := range strings.SplitSeq(strings.ToUpper(rest), "&") {
			key, digits, _ := strings.Cut(part, "_")
			v, err := strconv.ParseUint(digits, 16, 32)
			if err != nil {
				continue
			}
			switch {
			case key == "VEN" && len(digits) == 4:
				d.VendorID, found = uint16(v), true
			case key == "DEV" && len(digits) == 4:
				d.DeviceID = uint16(v)
			case key == "SUBSYS" && len(digits) == 8:
				d.SubDeviceID, d.SubVendorID = uint16(v>>16), uint16(v)
			case key == "REV" && len(digits) == 2:
				d.Revision = uint8(v)
			case key == "CC" && len(digits) == 6:
				d.Class, d.ProgIf = uint16(v>>8), uint8(v)
			case key == "CC" && len(digits) == 4 && d.Class == 0:
				d.Class = uint16(v)
			}
		}
	}
	return d, found
}
