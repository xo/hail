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

// The requests to a node of a device, from <dev/usb/usb_ioctl.h>.
const (
	ioctlUSBDevice = 0x40125569 // USB_GET_DEVICE_DESC
	ioctlUSBFull   = 0xc020556d // USB_GET_FULL_DESC
	ioctlUSBInfo   = 0x41705570 // USB_GET_DEVICEINFO
	ioctlUSBDriver = 0xc0205579 // USB_GET_IFACE_DRIVER
)

// maxUSBBuses is more than the number of buses of a machine.
const maxUSBBuses = 32

// systemUSB reads /dev/ugen0.1 and the other nodes of devices.
type systemUSB struct{}

// hostUSB returns the devices of USB of the system.
func hostUSB() USBBus {
	return systemUSB{}
}

// USBDevices reads each node. Only root and the group operator can open them.
func (systemUSB) USBDevices() ([]USBDevice, error) {
	if strconv.IntSize != 64 {
		return nil, fmt.Errorf("/dev/usb: %w", errors.ErrUnsupported)
	}
	var devs []USBDevice
	var denied error
	for bus := range maxUSBBuses {
		places := make(map[int]usbPlace)
		first := len(devs)
		for address := 1; address <= maxUSBAddress; address++ {
			name := fmt.Sprintf("/dev/ugen%d.%d", bus, address)
			fd, err := unix.Open(name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENXIO) {
					denied = fmt.Errorf("%s: %w", name, err)
				}
				continue
			}
			if d, place, ok := readUSBNode(fd); ok {
				devs = append(devs, d)
				places[d.Address] = place
			}
			unix.Close(fd)
		}
		for i := first; i < len(devs); i++ {
			devs[i].Path = usbPath(places, devs[i].Address)
		}
	}
	if len(devs) == 0 && denied != nil {
		return nil, denied
	}
	return devs, nil
}

// readUSBNode asks the node fd about its device.
func readUSBNode(fd int) (USBDevice, usbPlace, bool) {
	info := make([]byte, usbInfoSizeFreeBSD)
	if askDevice(fd, ioctlUSBInfo, info) != nil {
		return USBDevice{}, usbPlace{}, false
	}
	d, place, ok := readUSBInfoFreeBSD(info)
	d.Descriptors = readUSBDescriptors(func(kind, index, size int) []byte {
		if kind == usbKindDevice {
			b := make([]byte, size)
			if askDevice(fd, ioctlUSBDevice, b) != nil {
				return nil
			}
			return b
		}
		return askUSB(fd, ioctlUSBFull, size, index, 0)
	})
	d.Driver = cString(askUSB(fd, ioctlUSBDriver, 128, 0, 0))
	return d, place, ok
}

// askUSB makes a request with a struct usb_gen_descriptor for at most size
// bytes about the configuration config or the interface iface.
func askUSB(fd int, req uint, size, config, iface int) []byte {
	if size <= 0 || size > 1<<16-1 {
		return nil
	}
	data := make([]byte, size)
	var pin runtime.Pinner
	pin.Pin(&data[0])
	defer pin.Unpin()
	ask := make([]byte, 32)
	num := binary.NativeEndian
	num.PutUint64(ask, uint64(uintptr(unsafe.Pointer(&data[0]))))
	num.PutUint16(ask[10:], uint16(size))
	ask[16], ask[18] = byte(config), byte(iface)
	if askDevice(fd, req, ask) != nil {
		return nil
	}
	return data[:min(int(num.Uint16(ask[12:])), size)]
}
