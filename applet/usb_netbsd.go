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
	ioctlUSBRequest = 0xc0205501 // USB_REQUEST
	ioctlUSBInfo    = 0xc4f45504 // USB_DEVICEINFO
)

// maxUSBBuses is more than the number of buses of a machine.
const maxUSBBuses = 32

// systemUSB reads /dev/usb0 and the later nodes, one for each bus.
type systemUSB struct{}

// hostUSB returns the devices of USB of the system.
func hostUSB() USBBus {
	return systemUSB{}
}

// USBDevices asks each bus about each address. The descriptors need a node
// that the user can write.
func (systemUSB) USBDevices() ([]USBDevice, error) {
	if strconv.IntSize != 64 {
		return nil, fmt.Errorf("/dev/usb: %w", errors.ErrUnsupported)
	}
	var devs []USBDevice
	var denied error
	for bus := range maxUSBBuses {
		name := fmt.Sprintf("/dev/usb%d", bus)
		fd, err := unix.Open(name, unix.O_RDWR|unix.O_CLOEXEC, 0)
		if err != nil {
			fd, err = unix.Open(name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		}
		if err != nil {
			if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENXIO) {
				denied = fmt.Errorf("%s: %w", name, err)
			}
			continue
		}
		devs = append(devs, readUSBBus(fd, bus)...)
		unix.Close(fd)
	}
	if len(devs) == 0 && denied != nil {
		return nil, denied
	}
	return devs, nil
}

// readUSBBus asks the node fd about each address of the bus bus. The root hub
// of xHCI has the address 0. The hub 0 of usbPlace means no hub, so the keys and
// the hubs of places are one more than the address.
func readUSBBus(fd, bus int) []USBDevice {
	var devs []USBDevice
	places := make(map[int]usbPlace)
	for address := 0; address <= maxUSBAddress; address++ {
		info := make([]byte, usbInfoSizeNetBSD)
		info[1] = byte(address)
		if askDevice(fd, ioctlUSBInfo, info) != nil {
			continue
		}
		d, ports, ok := readUSBInfoNetBSD(info)
		if !ok {
			continue
		}
		d.Bus = bus
		if _, ok := places[address+1]; !ok {
			places[address+1] = usbPlace{}
		}
		for i, a := range ports {
			if a > 0 && a <= maxUSBAddress {
				places[int(a)+1] = usbPlace{hub: address + 1, port: i + 1}
			}
		}
		d.Descriptors = readUSBDescriptors(func(kind, index, size int) []byte {
			return requestUSB(fd, address, kind, index, size)
		})
		devs = append(devs, d)
	}
	for i := range devs {
		devs[i].Path = usbPath(places, devs[i].Address+1)
	}
	return devs
}

// requestUSB sends the request GET_DESCRIPTOR to the device address.
func requestUSB(fd, address, kind, index, size int) []byte {
	if size <= 0 || size > 1<<15-1 {
		return nil
	}
	data := make([]byte, size)
	var pin runtime.Pinner
	pin.Pin(&data[0])
	defer pin.Unpin()
	const (
		fromDevice    = 0x80
		getDescriptor = 6
		shortIsGood   = 4
	)
	ask := make([]byte, 32)
	num := binary.NativeEndian
	num.PutUint32(ask, uint32(address))
	ask[4], ask[5], ask[6], ask[7] = fromDevice, getDescriptor, byte(index), byte(kind)
	binary.LittleEndian.PutUint16(ask[10:], uint16(size))
	num.PutUint64(ask[16:], uint64(uintptr(unsafe.Pointer(&data[0]))))
	num.PutUint32(ask[24:], shortIsGood)
	if askDevice(fd, ioctlUSBRequest, ask) != nil {
		return nil
	}
	return data[:min(int(num.Uint32(ask[28:])), size)]
}
