package applet

import (
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// ioctlPCIRead is PCIOCREAD of <sys/pciio.h>.
const ioctlPCIRead = 0xc0107002

// systemPCI reads /dev/pci0 and the later nodes, one for each domain.
type systemPCI struct{}

// hostPCI returns the devices of PCI of the system.
func hostPCI() PCIBus {
	return systemPCI{}
}

// PCIMethod returns the name that pciutils gives to this way.
func (systemPCI) PCIMethod() string {
	return "obsd-device"
}

// PCIDevices reads the registers of each function of each bus. Only root can
// open the nodes. The kernel does not tell the names of the drivers there.
func (systemPCI) PCIDevices() ([]PCIDevice, error) {
	var devs []PCIDevice
	for domain := range uint32(16) {
		fd, err := openPCI(domain)
		if err != nil {
			// The kernel has ENXIO for a domain that is not there, and a node
			// can be missing.
			if domain > 0 && (errors.Is(err, unix.ENXIO) || errors.Is(err, unix.ENOENT)) {
				break
			}
			return nil, err
		}
		for bus := range 256 {
			devs = append(devs, scanPCI(domain, uint8(bus), 32, func(dev, fn uint8, at int) (uint32, error) {
				return readPCIRegister(fd, uint8(bus), dev, fn, at)
			})...)
		}
		unix.Close(fd)
	}
	return devs, nil
}

// PCIConfig reads the first n bytes of the configuration space of d.
func (systemPCI) PCIConfig(d PCIDevice, n int) ([]byte, error) {
	fd, err := openPCI(d.Domain)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	return readRegisters(n, func(at int) (uint32, error) {
		return readPCIRegister(fd, d.Bus, d.Device, d.Function, at)
	}), nil
}

// openPCI opens the node of the domain domain.
func openPCI(domain uint32) (int, error) {
	name := fmt.Sprintf("/dev/pci%d", domain)
	fd, err := unix.Open(name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("%s: %w", name, err)
	}
	return fd, nil
}

// readPCIRegister reads the register at the offset at of a function.
func readPCIRegister(fd int, bus, dev, fn uint8, at int) (uint32, error) {
	ask := make([]byte, 16)
	ask[0], ask[1], ask[2] = bus, dev, fn
	binary.NativeEndian.PutUint32(ask[4:], uint32(at))
	binary.NativeEndian.PutUint32(ask[8:], 4)
	err := askDevice(fd, ioctlPCIRead, ask)
	return binary.NativeEndian.Uint32(ask[12:]), err
}
