package applet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/unix"
)

// The requests to /dev/pci0 and the later nodes, from <dev/pci/pciio.h>.
const (
	ioctlPCIRead   = 0xc0145002 // PCI_IOC_BDF_CFGREAD
	ioctlPCIBus    = 0x40085004 // PCI_IOC_BUSINFO
	ioctlPCIDriver = 0xc01c5005 // PCI_IOC_DRVNAMEONBUS
)

// systemPCI reads /dev/pci0 and the later nodes, one for each bus.
type systemPCI struct{}

// hostPCI returns the devices of PCI of the system.
func hostPCI() PCIBus {
	return systemPCI{}
}

// PCIMethod returns the name that pciutils gives to this way.
func (systemPCI) PCIMethod() string {
	return "nbsd-libpci"
}

// PCIDevices reads the registers of each function of each bus. Only root can
// open the nodes.
func (systemPCI) PCIDevices() ([]PCIDevice, error) {
	var devs []PCIDevice
	seen := make(map[uint32]bool)
	for i := range 256 {
		fd, err := openPCI(i)
		if err != nil {
			// The kernel has ENXIO for a bus that is not there, and a node
			// can be missing.
			if i > 0 && (errors.Is(err, unix.ENXIO) || errors.Is(err, unix.ENOENT)) {
				break
			}
			return nil, err
		}
		info := make([]byte, 8)
		if err := askDevice(fd, ioctlPCIBus, info); err != nil {
			unix.Close(fd)
			return nil, fmt.Errorf("/dev/pci%d: %w", i, err)
		}
		bus, count := binary.NativeEndian.Uint32(info), binary.NativeEndian.Uint32(info[4:])
		if bus < 256 && !seen[bus] {
			seen[bus] = true
			list := scanPCI(0, uint8(bus), int(min(count, 32)), func(dev, fn uint8, at int) (uint32, error) {
				return readPCIRegister(fd, uint8(bus), dev, fn, at)
			})
			for j := range list {
				list[j].Driver = pciDriver(fd, list[j])
			}
			devs = append(devs, list...)
		}
		unix.Close(fd)
	}
	return devs, nil
}

// PCIConfig reads the first n bytes of the configuration space of d. Each
// node reads each bus.
func (systemPCI) PCIConfig(d PCIDevice, n int) ([]byte, error) {
	fd, err := openPCI(0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	return readRegisters(n, func(at int) (uint32, error) {
		return readPCIRegister(fd, d.Bus, d.Device, d.Function, at)
	}), nil
}

// openPCI opens the node of the bus i.
func openPCI(i int) (int, error) {
	name := fmt.Sprintf("/dev/pci%d", i)
	fd, err := unix.Open(name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("%s: %w", name, err)
	}
	return fd, nil
}

// readPCIRegister reads the register at the offset at of a function.
func readPCIRegister(fd int, bus, dev, fn uint8, at int) (uint32, error) {
	ask := make([]byte, 20)
	binary.NativeEndian.PutUint32(ask, uint32(bus))
	binary.NativeEndian.PutUint32(ask[4:], uint32(dev))
	binary.NativeEndian.PutUint32(ask[8:], uint32(fn))
	binary.NativeEndian.PutUint32(ask[12:], uint32(at))
	err := askDevice(fd, ioctlPCIRead, ask)
	return binary.NativeEndian.Uint32(ask[16:]), err
}

// pciDriver returns the name of the driver of d without its number, or "".
func pciDriver(fd int, d PCIDevice) string {
	ask := make([]byte, 28)
	binary.NativeEndian.PutUint32(ask, uint32(d.Bus))
	binary.NativeEndian.PutUint32(ask[4:], uint32(d.Device))
	binary.NativeEndian.PutUint32(ask[8:], uint32(d.Function))
	if askDevice(fd, ioctlPCIDriver, ask) != nil {
		return ""
	}
	name, _, _ := strings.Cut(string(ask[12:]), "\x00")
	return strings.TrimRight(name, "0123456789")
}
