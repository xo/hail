package lsusb

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysdev"
)

// device is a device of USB.
type device struct {
	bus, address    int
	vendor, product int
	class           int
	// path is the way through the ports, such as "1.4", and "0" for a root
	// hub.
	path string
	// speed is the speed in megabits a second, as sysfs writes it.
	speed string
	// lanes is the number of lanes, and ports that of the ports of a hub.
	lanes, ports int
	driver       string
	// file is the folder of the device in sysfs, or "".
	file        string
	interfaces  []iface
	descriptors desc
	// manufacturer, name and serial are what the device says about itself.
	manufacturer, name, serial string
	// config is the string of the configuration in use, and value its
	// number.
	config string
	value  int
}

// iface is an interface of a device.
type iface struct {
	number, class, alternate int
	driver, text             string
}

// text returns the string with the number n. The system knows the strings of
// the device, and those of what is in use.
func (d *device) text(n int) string {
	b := d.descriptors
	switch {
	case n == 0:
		return ""
	case n == b.u8(14):
		return d.manufacturer
	case n == b.u8(15):
		return d.name
	case n == b.u8(16):
		return d.serial
	}
	value := 0
	for rest := b.from(b.u8(0)); ; {
		part, next, ok := cut(rest)
		if !ok {
			return ""
		}
		rest = next
		switch {
		case part.u8(1) == typeConfig && len(part) >= configSize:
			value = part.u8(5)
			if value == d.value && part.u8(6) == n {
				return d.config
			}
		case part.u8(1) == typeInterface && len(part) >= ifaceSize && value == d.value && part.u8(8) == n:
			i := slices.IndexFunc(d.interfaces, func(i iface) bool { return i.number == part.u8(2) && i.alternate == part.u8(3) })
			if i >= 0 && d.interfaces[i].text != "" {
				return d.interfaces[i].text
			}
		}
	}
}

// vendorName returns the name of the vendor in the list, or else what the
// device says.
func (d *device) vendorName(list *sysdev.List) string {
	return cmp.Or(list.Name(hex4(d.vendor)), d.manufacturer)
}

// productName returns the name of the product in the list, or else what the
// device says.
func (d *device) productName(list *sysdev.List) string {
	return cmp.Or(list.Name(hex4(d.vendor), hex4(d.product)), d.name)
}

// isRoot reports whether d is a root hub.
func (d *device) isRoot() bool {
	return d.path == "0"
}

// source is where the devices come from.
type source interface {
	// devices returns the devices, sorted by their buses and their numbers.
	devices() ([]*device, error)
}

// source returns the way to the devices of this system, or nil.
func (l *lister) source() source {
	sysfs := sysfsSource{sysdev.Tree{Inv: l.inv}}
	switch {
	case sysfs.tree.Exists(sysfsDevices):
		return sysfs
	case l.inv.Host.USB != nil:
		return hostSource{l.inv.Host.USB}
	}
	return nil
}

// sysfsDevices is the folder of the devices of Linux.
const sysfsDevices = "/sys/bus/usb/devices"

// sysfsSource gives the devices of sysfs.
type sysfsSource struct {
	tree sysdev.Tree
}

// maxDevices bounds the number of devices. A bus has at most 127.
const maxDevices = 1 << 14

// devices reads the devices.
func (s sysfsSource) devices() ([]*device, error) {
	names, err := s.tree.Names(sysfsDevices)
	if err != nil {
		return nil, err
	}
	var devs []*device
	byName := make(map[string]*device)
	for _, name := range names {
		if strings.Contains(name, ":") || len(devs) == maxDevices {
			continue
		}
		if d := s.device(name); d != nil {
			devs = append(devs, d)
			byName[name] = d
		}
	}
	// The name of an interface is that of its device, a colon, the number of
	// the configuration, a dot and the number of the interface. That of a
	// root hub has the bus and 0, such as "1-0:1.0".
	for _, name := range names {
		parent, _, ok := strings.Cut(name, ":")
		if bus, isRoot := strings.CutSuffix(parent, "-0"); isRoot {
			parent = "usb" + bus
		}
		if d := byName[parent]; ok && d != nil {
			d.interfaces = append(d.interfaces, s.iface(sysfsDevices+"/"+name+"/"))
		}
	}
	sortDevices(devs)
	return devs, nil
}

// sortDevices puts the devices in order, and the interfaces of each.
func sortDevices(devs []*device) {
	slices.SortStableFunc(devs, func(a, b *device) int {
		return cmp.Or(cmp.Compare(a.bus, b.bus), cmp.Compare(a.address, b.address))
	})
	for _, d := range devs {
		slices.SortStableFunc(d.interfaces, func(a, b iface) int { return cmp.Compare(a.number, b.number) })
	}
}

// device reads a device, or returns nil when it is gone.
func (s sysfsSource) device(name string) *device {
	dir := sysfsDevices + "/" + name + "/"
	num := func(name string, base int) (int, bool) {
		n, ok := s.tree.Uint(dir+name, base)
		return int(n & 0xffff), ok
	}
	text := func(name string) string {
		v, _ := s.tree.Text(dir + name)
		return strings.TrimSpace(v)
	}
	d := &device{file: "/sys/bus/usb/devices/" + name, path: text("devpath"), speed: text("speed")}
	var ok1, ok2 bool
	d.bus, ok1 = num("busnum", 10)
	d.address, ok2 = num("devnum", 10)
	if !ok1 || !ok2 {
		return nil
	}
	d.vendor, _ = num("idVendor", 16)
	d.product, _ = num("idProduct", 16)
	d.class, _ = num("bDeviceClass", 16)
	d.lanes, _ = num("rx_lanes", 10)
	d.ports, _ = num("maxchild", 10)
	d.value, _ = num("bConfigurationValue", 10)
	d.driver = s.tree.LinkName(dir + "driver")
	d.manufacturer, _ = s.tree.Text(dir + "manufacturer")
	d.name, _ = s.tree.Text(dir + "product")
	d.serial, _ = s.tree.Text(dir + "serial")
	d.config, _ = s.tree.Text(dir + "configuration")
	b, _ := s.tree.Read(dir+"descriptors", maxDescriptors)
	d.descriptors = b
	return d
}

// iface reads an interface.
func (s sysfsSource) iface(dir string) iface {
	num := func(name string, base int) int {
		text, _ := s.tree.Text(dir + name)
		n, _ := strconv.ParseUint(strings.TrimSpace(text), base, 8)
		return int(n)
	}
	i := iface{number: num("bInterfaceNumber", 16), class: num("bInterfaceClass", 16), alternate: num("bAlternateSetting", 10)}
	i.driver = s.tree.LinkName(dir + "driver")
	i.text, _ = s.tree.Text(dir + "interface")
	return i
}

// hostSource gives the devices of the part USB of the host, for a system
// without sysfs.
type hostSource struct {
	bus applet.USBBus
}

// devices returns the devices of the host.
func (h hostSource) devices() ([]*device, error) {
	list, err := h.bus.USBDevices()
	if err != nil {
		return nil, err
	}
	devs := make([]*device, 0, min(len(list), maxDevices))
	for _, u := range list[:min(len(list), maxDevices)] {
		d := &device{
			bus: u.Bus, address: u.Address, vendor: int(u.VendorID), product: int(u.ProductID), class: int(u.Class),
			path: u.Path, speed: u.Speed, lanes: 1, ports: u.Ports, driver: u.Driver, descriptors: u.Descriptors,
			manufacturer: u.Manufacturer, name: u.Product, serial: u.Serial, value: u.Config,
		}
		if d.speed == "20000" {
			d.lanes = 2
		}
		d.interfaces = fromDescriptors(d.descriptors, d.value)
		for i := range d.interfaces {
			d.interfaces[i].driver = u.Driver
		}
		devs = append(devs, d)
	}
	sortDevices(devs)
	return devs, nil
}

// fromDescriptors returns the interfaces of the configuration value of the
// descriptors b.
func fromDescriptors(b desc, value int) []iface {
	var list []iface
	now := 0
	for rest := b.from(b.u8(0)); ; {
		d, next, ok := cut(rest)
		if !ok {
			return list
		}
		rest = next
		switch {
		case d.u8(1) == typeConfig && len(d) >= configSize:
			now = d.u8(5)
		case d.u8(1) == typeInterface && len(d) >= ifaceSize && now == value && d.u8(3) == 0:
			list = append(list, iface{number: d.u8(2), class: d.u8(5)})
		}
	}
}
