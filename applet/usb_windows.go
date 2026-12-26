package applet

import (
	"encoding/binary"
	"fmt"

	"golang.org/x/sys/windows"
)

// The questions to a controller and to a hub, from <usbioctl.h>. The first
// two have one number: a controller answers with the name of its root hub,
// and a hub with what it is.
const (
	ioctlUSBNode       = 0x220408 // IOCTL_USB_GET_ROOT_HUB_NAME, IOCTL_USB_GET_NODE_INFORMATION
	ioctlUSBDescriptor = 0x220410 // IOCTL_USB_GET_DESCRIPTOR_FROM_NODE_CONNECTION
	ioctlUSBHubName    = 0x220414 // IOCTL_USB_GET_NODE_CONNECTION_NAME
	ioctlUSBConnection = 0x220448 // IOCTL_USB_GET_NODE_CONNECTION_INFORMATION_EX
)

// The bounds of a tree of USB, which the specification sets to 7 levels.
const (
	maxUSBControllers = 32
	maxUSBDepth       = 8
)

// systemUSB asks the hubs.
type systemUSB struct{}

// hostUSB returns the devices of USB of the system.
func hostUSB() USBBus {
	return systemUSB{}
}

// USBDevices walks the hubs of each controller. A root hub has no
// descriptors on Windows, and its address is 0.
func (systemUSB) USBDevices() ([]USBDevice, error) {
	var devs []USBDevice
	bus := 0
	for i := range maxUSBControllers {
		h, err := openDevice(fmt.Sprintf(`\\.\HCD%d`, i))
		if err != nil {
			continue
		}
		name := readUSBName(control(h, ioctlUSBNode, nil, 1024), 4)
		_ = windows.CloseHandle(h)
		if name == "" {
			continue
		}
		bus++
		root := len(devs)
		devs = append(devs, USBDevice{Bus: bus, Path: "0", Class: 9})
		ports := 0
		devs, ports = walkUSB(devs, name, bus, "", 0)
		devs[root].Ports = ports
	}
	return devs, nil
}

// walkUSB adds the devices on the hub with the name name to devs, and those
// below them. It also returns the number of ports of the hub.
func walkUSB(devs []USBDevice, name string, bus int, path string, depth int) ([]USBDevice, int) {
	if depth >= maxUSBDepth {
		return devs, 0
	}
	hub, err := openDevice(`\\.\` + name)
	if err != nil {
		return devs, 0
	}
	defer windows.CloseHandle(hub)
	info := control(hub, ioctlUSBNode, make([]byte, 76), 76)
	if len(info) < 7 {
		return devs, 0
	}
	// The descriptor of the hub starts at the byte 4, and its third byte is
	// the number of ports.
	ports := int(info[6])
	for port := 1; port <= ports; port++ {
		ask := make([]byte, 35+30*11)
		binary.LittleEndian.PutUint32(ask, uint32(port))
		d, isHub, ok := readUSBConnection(control(hub, ioctlUSBConnection, ask, len(ask)))
		if !ok {
			continue
		}
		d.Bus, d.Path = bus, fmt.Sprintf("%s%d", path, port)
		get := func(kind, index, size int) []byte { return askUSB(hub, port, kind, index, size) }
		d.Descriptors = readUSBDescriptors(get)
		if b := d.Descriptors; len(b) >= 18 {
			for i, to := range []*string{&d.Manufacturer, &d.Product, &d.Serial} {
				if n := int(b[14+i]); n != 0 {
					*to = readUSBString(get(usbKindString, n, 255))
				}
			}
		}
		at := len(devs)
		devs = append(devs, d)
		if isHub {
			ask := make([]byte, 1024)
			binary.LittleEndian.PutUint32(ask, uint32(port))
			if below := readUSBName(control(hub, ioctlUSBHubName, ask, len(ask)), 8); below != "" {
				n := 0
				devs, n = walkUSB(devs, below, bus, d.Path+".", depth+1)
				devs[at].Ports = n
			}
		}
	}
	return devs, ports
}

// askUSB returns a descriptor of the device on the port port of a hub, with
// USB_DESCRIPTOR_REQUEST, whose head has 12 bytes.
func askUSB(hub windows.Handle, port, kind, index, size int) []byte {
	const (
		head     = 12
		american = 0x0409
	)
	if size <= 0 || size > 1<<16-1 {
		return nil
	}
	le := binary.LittleEndian
	ask := make([]byte, head+size)
	le.PutUint32(ask, uint32(port))
	ask[4], ask[5] = 0x80, 6
	le.PutUint16(ask[6:], uint16(kind<<8|index))
	if kind == usbKindString {
		le.PutUint16(ask[8:], american)
	}
	le.PutUint16(ask[10:], uint16(size))
	b := control(hub, ioctlUSBDescriptor, ask, len(ask))
	if len(b) < head {
		return nil
	}
	return b[head:]
}
