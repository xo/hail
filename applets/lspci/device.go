package lspci

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// address is the place of a function of PCI.
type address struct {
	domain       uint32
	bus, dev, fn uint8
}

// String returns the address without its domain, as in "00:1f.2".
func (a address) String() string {
	return fmt.Sprintf("%02x:%02x.%d", a.bus, a.dev, a.fn)
}

// parseAddress reads an address such as "0000:00:1f.2" or "00:1f.2".
func parseAddress(s string) (address, bool) {
	var a address
	rest, fn, ok := strings.Cut(s, ".")
	if !ok {
		return a, false
	}
	parts := strings.Split(rest, ":")
	if len(parts) == 2 {
		parts = append([]string{"0"}, parts...)
	}
	if len(parts) != 3 {
		return a, false
	}
	var n [4]uint64
	for i, p := range append(parts, fn) {
		size := [4]int{32, 8, 5, 3}[i]
		v, err := strconv.ParseUint(p, 16, size)
		if err != nil {
			return a, false
		}
		n[i] = v
	}
	return address{domain: uint32(n[0]), bus: uint8(n[1]), dev: uint8(n[2]), fn: uint8(n[3])}, true
}

// compare orders two addresses.
func (a address) compare(b address) int {
	return cmp.Or(cmp.Compare(a.domain, b.domain), cmp.Compare(a.bus, b.bus), cmp.Compare(a.dev, b.dev), cmp.Compare(a.fn, b.fn))
}

// resource is a region of the memory or of the ports that the kernel gave to
// a device.
type resource struct {
	start, size uint64
	// flags holds the flags of the kernel of Linux.
	flags uint64
}

// device is a function of PCI.
type device struct {
	addr address
	conf config

	// vendor to progIf are what the kernel says about the device. They can
	// differ from the header, which a quirk of the kernel corrects.
	vendor, device, class, progIf, revision uint32

	// known tells that the kernel gave the values below. A dump gives none.
	known bool
	irq   int
	// bars holds the regions 0 to 5, and rom the expansion ROM. hasRegions
	// and hasROM tell that the kernel gave them.
	bars               [6]resource
	rom                resource
	hasRegions, hasROM bool
	// windows holds what a bridge passes on: ports, memory, and memory that
	// can be prefetched. hasWindows tells that the kernel gave them.
	windows    [3]resource
	hasWindows bool

	label, slot string
	numa        int
	iommu       string
	driver      string
	modalias    string
	modules     []string
	// subVendor and subDevice are the numbers of the card that the kernel
	// gives, when hasCard is set.
	subVendor, subDevice uint32
	hasCard              bool
	// msi holds the numbers of the interrupts of MSI and MSI-X.
	msi []int
	// vpd holds the vital product data, or is nil when nobody can read it.
	vpd []byte
	// unreadable tells that nobody can read the header.
	unreadable bool
	// numbers tells that the system gives the numbers of the device and
	// nothing else of its header.
	numbers bool
}

// newDevice returns the device at the address a, with what its header says.
func newDevice(a address, conf config) *device {
	return &device{
		addr: a, conf: conf, numa: -1,
		vendor: conf.u16(regVendor), device: conf.u16(regDevice),
		class: conf.u16(regClass), progIf: conf.u8(regProgIf), revision: conf.u8(regRevision),
		irq: int(conf.u8(regIRQLine)),
	}
}

// subsystem returns the numbers of the card. Those of the kernel come first.
// A bridge has them in a capability.
func (d *device) subsystem() (vendor, dev uint32, ok bool) {
	if d.hasCard {
		return d.subVendor, d.subDevice, d.subVendor != 0 && d.subVendor != 0xffff
	}
	switch d.conf.headerType() {
	case headerNormal:
		vendor, dev = d.conf.u16(0x2c), d.conf.u16(0x2e)
	case headerBridge:
		for c := range d.capabilities() {
			if c.id == capSubsystem && d.conf.has(c.at, 8) {
				vendor, dev = d.conf.u16(c.at+4), d.conf.u16(c.at+6)
				break
			}
		}
	case headerCardbus:
		if d.conf.has(0x40, 4) {
			vendor, dev = d.conf.u16(0x40), d.conf.u16(0x42)
		}
	}
	return vendor, dev, vendor != 0 && vendor != 0xffff
}

// source is where the devices come from.
type source interface {
	// devices returns each device with its address and its first 64 bytes.
	// want is the number of bytes of the configuration space that the caller
	// needs of a device that keep accepts.
	devices(want int, keep func(*device) bool) ([]*device, error)
}

// sortDevices puts the devices in the order of their addresses.
func sortDevices(list []*device) {
	slices.SortStableFunc(list, func(a, b *device) int { return a.addr.compare(b.addr) })
}

// hostSource gives the devices of the part PCI of the host, for a system
// without the files of Linux.
type hostSource struct {
	bus applet.PCIBus
}

// devices returns the devices of the host.
func (h hostSource) devices(want int, keep func(*device) bool) ([]*device, error) {
	list, err := h.bus.PCIDevices()
	if err != nil {
		return nil, err
	}
	devs := make([]*device, 0, len(list))
	for _, p := range list {
		d := newDevice(address{domain: p.Domain, bus: p.Bus, dev: p.Device, fn: p.Function}, p.Config)
		if len(p.Config) == 0 {
			// The system gives the numbers of the device, and no
			// configuration space.
			d.vendor, d.device, d.class = uint32(p.VendorID), uint32(p.DeviceID), uint32(p.Class)
			d.progIf, d.revision = uint32(p.ProgIf), uint32(p.Revision)
			d.conf = identity(p)
			d.unreadable, d.numbers = true, true
		}
		d.driver = p.Driver
		if want > len(p.Config) && len(p.Config) > 0 && keep(d) {
			h.grow(d, p, want)
		}
		devs = append(devs, d)
	}
	return devs, nil
}

// grow reads want bytes of the configuration space of d. Only a device of PCI
// Express has more than 256.
func (h hostSource) grow(d *device, p applet.PCIDevice, want int) {
	for _, n := range []int{min(want, standardSize), want} {
		if n > standardSize && d.expressKind() < 0 {
			return
		}
		if b, err := h.bus.PCIConfig(p, n); err == nil && len(b) > len(d.conf) {
			d.conf = b
		}
	}
}

// identity returns a header with only the numbers of the device p.
func identity(p applet.PCIDevice) config {
	c := make(config, headerSize)
	put := func(at int, v uint16) { c[at], c[at+1] = byte(v), byte(v>>8) }
	put(regVendor, p.VendorID)
	put(regDevice, p.DeviceID)
	put(regClass, p.Class)
	c[regProgIf], c[regRevision] = p.ProgIf, p.Revision
	put(0x2c, p.SubVendorID)
	put(0x2e, p.SubDeviceID)
	return c
}
