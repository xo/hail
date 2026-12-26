package applet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The requests to the node of a bus, from <dev/usb/usb.h>.
const (
	ioctlUSBInfo   = 0xc21c5504 // USB_DEVICEINFO
	ioctlUSBFull   = 0xc0185507 // USB_DEVICE_GET_FDESC
	ioctlUSBDevice = 0xc0145508 // USB_DEVICE_GET_DDESC
)

// maxUSBBuses is more than the number of buses of a machine.
const maxUSBBuses = 32

// systemUSB reads /dev/usb0 and the later nodes, one for each bus.
type systemUSB struct{}

// hostUSB returns the devices of USB of the system.
func hostUSB() USBBus {
	return systemUSB{}
}

// USBDevices asks each bus about each address. Only root can open the nodes.
// The address 1 is the root hub.
func (systemUSB) USBDevices() ([]USBDevice, error) {
	if strconv.IntSize != 64 {
		return nil, fmt.Errorf("/dev/usb: %w", errors.ErrUnsupported)
	}
	var devs []USBDevice
	var denied error
	for bus := range maxUSBBuses {
		name := fmt.Sprintf("/dev/usb%d", bus)
		fd, err := unix.Open(name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENXIO) {
				denied = fmt.Errorf("%s: %w", name, err)
			}
			continue
		}
		for address := 1; address <= maxUSBAddress; address++ {
			info := make([]byte, usbInfoSizeOpenBSD)
			info[1] = byte(address)
			if askDevice(fd, ioctlUSBInfo, info) != nil {
				continue
			}
			d, ok := readUSBInfoOpenBSD(info)
			if !ok {
				continue
			}
			d.Bus = bus
			if address == 1 {
				d.Path = "0"
			}
			d.Descriptors = readUSBDescriptors(func(kind, index, size int) []byte {
				return askUSB(fd, address, kind, index, size)
			})
			devs = append(devs, d)
		}
		unix.Close(fd)
	}
	if len(devs) == 0 && denied != nil {
		return nil, denied
	}
	return devs, nil
}

// askUSB returns the descriptor of the device address or of one of its
// configurations.
func askUSB(fd, address, kind, index, size int) []byte {
	if size <= 0 || size > 1<<16-1 {
		return nil
	}
	if kind == usbKindDevice {
		ask := make([]byte, 20)
		ask[1] = byte(address)
		if askDevice(fd, ioctlUSBDevice, ask) != nil {
			return nil
		}
		return ask[2:]
	}
	data := make([]byte, size)
	var pin runtime.Pinner
	pin.Pin(&data[0])
	defer pin.Unpin()
	ask := make([]byte, 24)
	num := binary.NativeEndian
	ask[1] = byte(address)
	num.PutUint32(ask[4:], uint32(index))
	num.PutUint32(ask[8:], uint32(size))
	num.PutUint64(ask[16:], uint64(uintptr(unsafe.Pointer(&data[0]))))
	if askDevice(fd, ioctlUSBFull, ask) != nil {
		return nil
	}
	return data
}
