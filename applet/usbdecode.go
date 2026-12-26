package applet

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

// The file decodes what the systems other than Linux say about the devices
// of USB. It builds everywhere, so that its tests run everywhere. The
// numbers of a BSD have the order of the machine.

// usbPlace is where a device is: on a port of the hub with the address hub.
// The hub of a root hub is 0.
type usbPlace struct {
	hub, port int
}

// maxUSBAddress is the highest address of a device on a bus.
const maxUSBAddress = 127

// usbSpeeds holds the speeds by the numbers that the BSD systems use for
// them.
var usbSpeeds = []string{1: "1.5", 2: "12", 3: "480", 4: "5000", 5: "10000"}

// usbSpeed returns the speed with the number n, or "".
func usbSpeed(n uint8) string {
	if int(n) >= len(usbSpeeds) {
		return ""
	}
	return usbSpeeds[n]
}

// cString returns the text of b up to its first zero byte.
func cString(b []byte) string {
	b, _, _ = bytes.Cut(b, []byte{0})
	return string(b)
}

// usbDrivers returns the names of the drivers of a device, from the names of
// their instances, such as "ukbd0". Each name has 16 bytes.
func usbDrivers(b []byte) string {
	var names []string
	for ; len(b) >= 16; b = b[16:] {
		if name := strings.TrimRight(cString(b[:16]), "0123456789"); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ",")
}

// The sizes of struct usb_device_info of the three systems.
const (
	usbInfoSizeFreeBSD = 368
	usbInfoSizeNetBSD  = 1268
	usbInfoSizeOpenBSD = 540
)

// readUSBInfoFreeBSD decodes struct usb_device_info of <dev/usb/usb_ioctl.h>
// of FreeBSD. The number of a device is its index, as in the name of its
// node.
func readUSBInfoFreeBSD(b []byte) (USBDevice, usbPlace, bool) {
	if len(b) < usbInfoSizeFreeBSD {
		return USBDevice{}, usbPlace{}, false
	}
	num := binary.NativeEndian
	d := USBDevice{
		Bus: int(b[8]), Address: int(b[10]), ProductID: num.Uint16(b), VendorID: num.Uint16(b[2:]),
		Class: b[11], Config: int(b[14]), Speed: usbSpeed(b[16]), Ports: int(b[18]),
		Product: cString(b[40:168]), Manufacturer: cString(b[168:296]), Serial: cString(b[296:360]),
	}
	return d, usbPlace{hub: int(b[20]), port: int(b[21])}, true
}

// readUSBInfoNetBSD decodes struct usb_device_info of <dev/usb/usb.h> of
// NetBSD. ports holds the address of the device on each port of a hub, or a
// number above 127 for a port without one.
func readUSBInfoNetBSD(b []byte) (d USBDevice, ports []byte, ok bool) {
	if len(b) < usbInfoSizeNetBSD {
		return USBDevice{}, nil, false
	}
	num := binary.NativeEndian
	d = USBDevice{
		Bus: int(b[0]), Address: int(b[1]), Product: cString(b[8:392]), Manufacturer: cString(b[392:776]),
		Serial: cString(b[784:1168]), ProductID: num.Uint16(b[1168:]), VendorID: num.Uint16(b[1170:]),
		Class: b[1174], Config: int(b[1177]), Speed: usbSpeed(b[1178]), Ports: int(num.Uint32(b[1184:]) & 0xff),
		Driver: usbDrivers(b[1188:1252]),
	}
	return d, b[1252 : 1252+min(d.Ports, 16)], true
}

// readUSBInfoOpenBSD decodes struct usb_device_info of <dev/usb/usb.h> of
// OpenBSD. The system tells the port of a device, but not the hub.
func readUSBInfoOpenBSD(b []byte) (USBDevice, bool) {
	if len(b) < usbInfoSizeOpenBSD {
		return USBDevice{}, false
	}
	num := binary.NativeEndian
	return USBDevice{
		Bus: int(b[0]), Address: int(b[1]), Product: cString(b[2:129]), Manufacturer: cString(b[129:256]),
		ProductID: num.Uint16(b[264:]), VendorID: num.Uint16(b[266:]), Class: b[270], Config: int(b[273]),
		Speed: usbSpeed(b[274]), Ports: int(num.Uint32(b[280:]) & 0xff), Driver: usbDrivers(b[284:348]),
		Serial: cString(b[412:539]),
	}, true
}

// usbPath returns the way from the root hub to the device with the address
// address, and "" when the places do not lead to a root hub.
func usbPath(places map[int]usbPlace, address int) string {
	if p, ok := places[address]; ok && p.hub == 0 {
		return "0"
	}
	path := ""
	// A bus has at most 127 devices, so a longer way is a circle.
	for range maxUSBAddress {
		p, ok := places[address]
		if !ok {
			return ""
		}
		if p.hub == 0 {
			return strings.TrimSuffix(path, ".")
		}
		path = fmt.Sprintf("%d.%s", p.port, path)
		address = p.hub
	}
	return ""
}

// The kinds of descriptors that readUSBDescriptors asks for.
const (
	usbKindDevice = 1
	usbKindConfig = 2
	usbKindString = 3
)

// readUSBDescriptors returns the descriptor of a device and those of each
// configuration. ask returns at most size bytes of the descriptor of the
// kind kind with the number index, or nil.
func readUSBDescriptors(ask func(kind, index, size int) []byte) []byte {
	all := ask(usbKindDevice, 0, 18)
	if len(all) < 18 {
		return nil
	}
	all = append([]byte(nil), all[:18]...)
	for i := range int(all[17]) {
		head := ask(usbKindConfig, i, 9)
		if len(head) < 9 {
			break
		}
		size := int(binary.LittleEndian.Uint16(head[2:]))
		b := ask(usbKindConfig, i, size)
		all = append(all, b[:min(len(b), size)]...)
	}
	return all
}

// readUSBString decodes a descriptor of a string, which holds UTF-16.
func readUSBString(b []byte) string {
	if len(b) < 2 || b[1] != usbKindString {
		return ""
	}
	b = b[2:max(2, min(int(b[0]), len(b)))]
	var units []uint16
	for ; len(b) >= 2; b = b[2:] {
		units = append(units, binary.LittleEndian.Uint16(b))
	}
	return strings.TrimRight(string(utf16.Decode(units)), "\x00")
}

// readUSBConnection decodes USB_NODE_CONNECTION_INFORMATION_EX of
// <usbioctl.h> of Windows, which tells what is on a port of a hub. It
// returns false for a port without a device. isHub tells that the device is a
// hub.
func readUSBConnection(b []byte) (d USBDevice, isHub, ok bool) {
	le := binary.LittleEndian
	const connected = 1
	if len(b) < 35 || le.Uint32(b[31:]) != connected {
		return USBDevice{}, false, false
	}
	desc := b[4:22]
	d = USBDevice{
		Address: int(le.Uint16(b[25:])), VendorID: le.Uint16(desc[8:]), ProductID: le.Uint16(desc[10:]),
		Class: desc[4], Config: int(b[22]),
		// Windows counts the speeds from 0.
		Speed: usbSpeed(min(b[23], 200) + 1),
	}
	return d, b[24] != 0, true
}

// readUSBName decodes the name of a hub, which has zeros at its end and
// starts at the byte at.
func readUSBName(b []byte, at int) string {
	var units []uint16
	for ; at+2 <= len(b); at += 2 {
		u := binary.LittleEndian.Uint16(b[at:])
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	return string(utf16.Decode(units))
}
