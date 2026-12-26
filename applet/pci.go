package applet

// PCIBus reads the devices of PCI of a system without /sys/bus/pci, for
// lspci.
type PCIBus interface {
	// PCIMethod returns the name of the way to the devices, as lspci -A
	// takes it.
	PCIMethod() string
	// PCIDevices returns the devices. Each has at least the numbers of its
	// header.
	PCIDevices() ([]PCIDevice, error)
	// PCIConfig returns the first n bytes of the configuration space of the
	// device d, or fewer when it has fewer.
	PCIConfig(d PCIDevice, n int) ([]byte, error)
}

// PCIDevice is a function of a device of PCI.
type PCIDevice struct {
	Domain                uint32
	Bus, Device, Function uint8

	VendorID, DeviceID, SubVendorID, SubDeviceID uint16
	// Class holds the class in its high byte and the subclass in its low
	// byte.
	Class            uint16
	ProgIf, Revision uint8

	// Driver is the name of the driver that the system uses, or "".
	Driver string
	// Config holds the first bytes of the configuration space, and is empty
	// when the system does not give them.
	Config []byte
}
