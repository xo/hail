package applet

// USBBus reads the devices of USB of a system without /sys/bus/usb, for
// lsusb.
type USBBus interface {
	// USBDevices returns the devices, with the root hubs.
	USBDevices() ([]USBDevice, error)
}

// USBDevice is a device of USB.
type USBDevice struct {
	Bus, Address        int
	VendorID, ProductID uint16
	// Class is the class of the device, as in its descriptor.
	Class uint8
	// Path is the way through the ports, such as "1.4". It is "0" for a root
	// hub, and "" when the system does not tell it.
	Path string
	// Speed is the speed in megabits a second, such as "480" or "1.5".
	Speed string
	// Ports is the number of ports of a hub.
	Ports int
	// Driver is the name of the driver, or "".
	Driver                        string
	Manufacturer, Product, Serial string
	// Config is the number of the configuration in use.
	Config int
	// Descriptors holds the descriptor of the device and those of the
	// configurations, as the device sends them. It is empty when the system
	// does not give them.
	Descriptors []byte
}
