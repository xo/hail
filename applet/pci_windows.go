package applet

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// systemPCI asks SetupAPI for the devices of PCI.
type systemPCI struct{}

// hostPCI returns the devices of PCI of the system.
func hostPCI() PCIBus {
	return systemPCI{}
}

// PCIMethod returns the name that pciutils gives to this way.
func (systemPCI) PCIMethod() string {
	return "win32-cfgmgr32"
}

// PCIDevices returns the devices that are there. SetupAPI gives the numbers
// of each.
func (systemPCI) PCIDevices() ([]PCIDevice, error) {
	var devs []PCIDevice
	err := setupDevices("PCI", func(d setupDevice) {
		if p, ok := readPCINames(d.names(), d.number(windows.SPDRP_BUSNUMBER), d.number(windows.SPDRP_ADDRESS)); ok {
			p.Driver = d.text(windows.SPDRP_SERVICE)
			devs = append(devs, p)
		}
	})
	return devs, err
}

// PCIConfig fails, because Windows gives the configuration space to drivers
// only.
func (systemPCI) PCIConfig(PCIDevice, int) ([]byte, error) {
	return nil, fmt.Errorf("the configuration space: %w", errors.ErrUnsupported)
}
