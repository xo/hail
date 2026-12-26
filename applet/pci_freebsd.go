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

// The requests to /dev/pci, from <sys/pciio.h>. FreeBSD 14 and older have
// the older of the two for the list, and FreeBSD 15 has it only when its
// kernel holds what older programs need.
const (
	ioctlPCIRead   = 0xc0147002 // PCIOCREAD
	ioctlPCIConf   = 0xc030700a // PCIOCGETCONF
	ioctlPCIConf14 = 0xc0307005 // PCIOCGETCONF_FREEBSD14
)

// The states of PCIOCGETCONF.
const (
	pciLastDevice  = 0
	pciListChanged = 1
	pciMoreDevices = 2
)

// systemPCI reads /dev/pci.
type systemPCI struct{}

// hostPCI returns the devices of PCI of the system.
func hostPCI() PCIBus {
	return systemPCI{}
}

// PCIMethod returns the name that pciutils gives to this way.
func (systemPCI) PCIMethod() string {
	return "fbsd-device"
}

// PCIDevices asks for the list, which each user can read. The configuration
// space needs a descriptor that can write, which only root gets.
func (s systemPCI) PCIDevices() ([]PCIDevice, error) {
	if strconv.IntSize != 64 {
		return nil, fmt.Errorf("/dev/pci: %w", errors.ErrUnsupported)
	}
	fd, err := unix.Open("/dev/pci", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("/dev/pci: %w", err)
	}
	defer unix.Close(fd)
	devs, err := listPCI(fd, ioctlPCIConf, confSize)
	if errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EPERM) {
		// FreeBSD 14 gives EPERM for a request that it does not know, on a
		// descriptor that cannot write.
		devs, err = listPCI(fd, ioctlPCIConf14, confSize14)
	}
	if err != nil {
		return nil, fmt.Errorf("/dev/pci: %w", err)
	}
	for i := range devs {
		if conf, err := s.PCIConfig(devs[i], pciHeaderSize); err == nil && len(conf) == pciHeaderSize {
			devs[i].Config = conf
		}
	}
	return devs, nil
}

// listPCI asks for the records of size bytes with the request req.
func listPCI(fd int, req uint, size int) ([]PCIDevice, error) {
	const room = 256
	le := binary.LittleEndian
	var (
		devs    []PCIDevice
		records = make([]byte, room*size)
		pin     runtime.Pinner
		offset  uint32
		change  uint32
	)
	pin.Pin(&records[0])
	defer pin.Unpin()
	// A list that changes all the time ends after some tries.
	for range 64 {
		ask := make([]byte, 48)
		le.PutUint32(ask[16:], uint32(len(records)))
		le.PutUint64(ask[24:], uint64(uintptr(unsafe.Pointer(&records[0]))))
		le.PutUint32(ask[32:], offset)
		le.PutUint32(ask[36:], change)
		if err := askDevice(fd, req, ask); err != nil {
			return nil, err
		}
		n := min(int(le.Uint32(ask[20:])), room)
		offset, change = le.Uint32(ask[32:]), le.Uint32(ask[36:])
		switch le.Uint32(ask[40:]) {
		case pciLastDevice:
			return append(devs, readConfs(records[:n*size], size)...), nil
		case pciMoreDevices:
			devs = append(devs, readConfs(records[:n*size], size)...)
		case pciListChanged:
			devs, offset, change = nil, 0, 0
		default:
			return nil, unix.EIO
		}
	}
	return nil, unix.EAGAIN
}

// PCIConfig reads the first n bytes of the configuration space of d.
func (systemPCI) PCIConfig(d PCIDevice, n int) ([]byte, error) {
	fd, err := unix.Open("/dev/pci", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("/dev/pci: %w", err)
	}
	defer unix.Close(fd)
	return readRegisters(n, func(at int) (uint32, error) {
		ask := make([]byte, 20)
		binary.LittleEndian.PutUint32(ask, d.Domain)
		ask[4], ask[5], ask[6] = d.Bus, d.Device, d.Function
		binary.LittleEndian.PutUint32(ask[8:], uint32(at))
		binary.LittleEndian.PutUint32(ask[12:], 4)
		err := askDevice(fd, ioctlPCIRead, ask)
		return binary.LittleEndian.Uint32(ask[16:]), err
	}), nil
}
