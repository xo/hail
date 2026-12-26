package applet

import (
	"encoding/binary"
	"strconv"
	"strings"
)

// The file decodes what the registry of IOKit of macOS says about a device.
// It builds everywhere, so that its tests run everywhere.

// ioEntry holds properties of an entry of the registry. The value of a
// property is a string, an int64 or a []byte.
type ioEntry map[string]any

// text returns the property key when it is a string, and "" otherwise.
func (e ioEntry) text(key string) string {
	s, _ := e[key].(string)
	return s
}

// number returns the property key. A property of PCI holds its number in
// bytes, the low one first.
func (e ioEntry) number(key string) uint64 {
	switch v := e[key].(type) {
	case int64:
		return uint64(v)
	case []byte:
		var b [8]byte
		copy(b[:], v[:min(len(v), 4)])
		return binary.LittleEndian.Uint64(b[:])
	}
	return 0
}

// ioPCIKeys holds the properties that readIOPCI reads.
var ioPCIKeys = []string{"reg", "vendor-id", "device-id", "subsystem-vendor-id", "subsystem-id", "class-code", "revision-id"}

// readIOPCI decodes an IOPCIDevice. It returns false when the entry has no
// address.
func readIOPCI(e ioEntry) (PCIDevice, bool) {
	if b, ok := e["reg"].([]byte); !ok || len(b) < 4 {
		return PCIDevice{}, false
	}
	// The address of Open Firmware has the function in the bits 8 to 10, the
	// device above it and then the bus.
	at, class := e.number("reg"), e.number("class-code")
	return PCIDevice{
		Bus: uint8(at >> 16), Device: uint8(at >> 11 & 31), Function: uint8(at >> 8 & 7),
		VendorID: uint16(e.number("vendor-id")), DeviceID: uint16(e.number("device-id")),
		SubVendorID: uint16(e.number("subsystem-vendor-id")), SubDeviceID: uint16(e.number("subsystem-id")),
		Class: uint16(class >> 8), ProgIf: uint8(class), Revision: uint8(e.number("revision-id")),
	}, true
}

// ioUSBKeys holds the properties that readIOUSB reads.
var ioUSBKeys = []string{
	"idVendor", "idProduct", "bDeviceClass", "USB Address", "locationID", "Device Speed", "kUSBCurrentConfiguration",
	"USB Product Name", "USB Vendor Name", "USB Serial Number",
}

// readIOUSB decodes an IOUSBHostDevice.
func readIOUSB(e ioEntry) (USBDevice, bool) {
	if _, ok := e["idVendor"]; !ok {
		return USBDevice{}, false
	}
	at := uint32(e.number("locationID"))
	d := USBDevice{
		Bus: int(at >> 24), Address: int(e.number("USB Address") & 0xff), Path: ioUSBPath(at),
		VendorID: uint16(e.number("idVendor")), ProductID: uint16(e.number("idProduct")), Class: uint8(e.number("bDeviceClass")),
		Config:  int(e.number("kUSBCurrentConfiguration") & 0xff),
		Product: e.text("USB Product Name"), Manufacturer: e.text("USB Vendor Name"), Serial: e.text("USB Serial Number"),
	}
	if _, ok := e["Device Speed"]; ok {
		// macOS counts the speeds from 0.
		d.Speed = usbSpeed(uint8(min(e.number("Device Speed"), 200)) + 1)
	}
	return d, true
}

// ioUSBPath returns the way through the ports. A location holds the bus in
// its high byte, and then a port in each four bits.
func ioUSBPath(at uint32) string {
	var ports []string
	for at <<= 8; at != 0; at <<= 4 {
		ports = append(ports, strconv.Itoa(int(at>>28)))
	}
	return strings.Join(ports, ".")
}

// withRootHubs adds a root hub to each bus. IOKit has a controller in its
// place, which has no numbers of a device.
func withRootHubs(devs []USBDevice) []USBDevice {
	seen := make(map[int]bool)
	var all []USBDevice
	for _, d := range devs {
		if !seen[d.Bus] {
			seen[d.Bus] = true
			all = append(all, USBDevice{Bus: d.Bus, Path: "0", Class: 9})
		}
		all = append(all, d)
	}
	return all
}
