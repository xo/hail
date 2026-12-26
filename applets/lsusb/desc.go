package lsusb

import "fmt"

// The types of descriptors, from the specification of USB 3.2, section 9.4,
// and from those of the classes.
const (
	typeDevice      = 0x01
	typeConfig      = 0x02
	typeInterface   = 0x04
	typeEndpoint    = 0x05
	typeOnTheGo     = 0x09
	typeAssociation = 0x0b
	typeClassDevice = 0x21
	typeClassIface  = 0x24
	typeClassEP     = 0x25
	typeCompanion   = 0x30
)

// The classes of interfaces that lsusb decodes.
const (
	classAudio  = 0x01
	classComm   = 0x02
	classHID    = 0x03
	classMass   = 0x08
	classCard   = 0x0b
	classVideo  = 0x0e
	classApp    = 0xfe
	deviceSize  = 18
	configSize  = 9
	ifaceSize   = 9
	endpSize    = 7
	assocSize   = 8
	companySize = 6
)

// maxDescriptors is the size of the longest file of descriptors that lsusb
// reads. A configuration has at most 65535 bytes, and a device has rarely
// more than one.
const maxDescriptors = 1 << 20

// cut splits the first descriptor off b. ok is false when b does not hold
// one.
func cut(b desc) (d, rest desc, ok bool) {
	n := b.u8(0)
	if n < 2 || n > len(b) {
		return nil, b, false
	}
	return b[:n], b[n:], true
}

// device writes all descriptors of a device. b starts with the descriptor of
// the device, and has at least deviceSize bytes.
func (p *printer) device(b desc) {
	d := b[:deviceSize]
	class, sub, proto := p.class(d.u8(4), d.u8(5), d.u8(6))
	p.line(0, "Device Descriptor:")
	p.num(2, narrow, "bLength", d.u8(0), "")
	p.num(2, narrow, "bDescriptorType", d.u8(1), "")
	p.field(2, narrow, "bcdUSB", bcd(d.u16(2)), "")
	p.num(2, narrow, "bDeviceClass", d.u8(4), " "+class)
	p.num(2, narrow, "bDeviceSubClass", d.u8(5), " "+sub)
	p.num(2, narrow, "bDeviceProtocol", d.u8(6), " "+proto)
	p.num(2, narrow, "bMaxPacketSize0", d.u8(7), "")
	p.hex(2, narrow, "idVendor", 4, uint32(d.u16(8)), " "+p.dev.vendorName(p.list))
	p.hex(2, narrow, "idProduct", 4, uint32(d.u16(10)), " "+p.dev.productName(p.list))
	p.field(2, narrow, "bcdDevice", bcd(d.u16(12)), "")
	p.str(2, narrow, "iManufacturer", d.u8(14))
	p.str(2, narrow, "iProduct", d.u8(15))
	p.str(2, narrow, "iSerial", d.u8(16))
	p.num(2, narrow, "bNumConfigurations", d.u8(17), "")
	p.onTheGo(b[deviceSize:])
	// USB 3 counts the power in steps of 8 milliamperes.
	step := 2
	if d.u16(2) >= 0x300 {
		step = 8
	}
	p.configs(b[deviceSize:], step)
}

// isOnTheGo reports whether d is the descriptor of USB On-The-Go, with which
// a device tells that it can also be the host. Version 2 of On-The-Go made it
// longer, and lsusb decodes only the first form.
func isOnTheGo(d desc) bool {
	return d.u8(1) == typeOnTheGo && len(d) == 3
}

// onTheGo writes the first descriptor of On-The-Go, which the configurations
// repeat.
func (p *printer) onTheGo(b desc) {
	for {
		d, rest, ok := cut(b)
		if !ok {
			return
		}
		b = rest
		if !isOnTheGo(d) {
			continue
		}
		p.line(0, "OTG Descriptor:")
		p.num(2, narrow, "bLength", d.u8(0), "")
		p.num(2, narrow, "bDescriptorType", d.u8(1), "")
		p.hex(2, narrow, "bmAttributes", 2, uint32(d.u8(2)), "")
		p.set(4, uint32(d.u8(2)), []string{"SRP (Session Request Protocol)", "HNP (Host Negotiation Protocol)"})
		return
	}
}

// place is where the walk through the descriptors is.
type place struct {
	class, sub, proto int
	// iface and endpoint tell that a descriptor of that kind came before.
	iface, endpoint bool
	// attributes are those of the endpoint.
	attributes int
}

// configs writes the descriptors of the configurations. Each descriptor
// belongs to the last interface or endpoint before it.
func (p *printer) configs(b desc, step int) {
	var at place
	for len(b) > 0 {
		d, rest, ok := cut(b)
		if !ok {
			p.line(4, "Warning: the length %d of a descriptor does not fit, %d bytes are left", b.u8(0), len(b))
			return
		}
		b = rest
		switch t := d.u8(1); {
		case isOnTheGo(d):
		case t == typeConfig && len(d) >= configSize:
			at = place{}
			p.config(d, step)
		case t == typeInterface && len(d) >= ifaceSize:
			at = place{class: d.u8(5), sub: d.u8(6), proto: d.u8(7), iface: true}
			p.iface(d)
		case t == typeAssociation && len(d) >= assocSize:
			p.association(d)
		case t == typeEndpoint && len(d) >= endpSize && at.iface:
			at.endpoint, at.attributes = true, d.u8(3)
			p.endpoint(d)
		case t == typeCompanion && len(d) >= companySize && at.endpoint:
			p.companion(d, at.attributes)
		case at.endpoint:
			p.classEndpoint(d, at)
		case at.iface:
			p.classInterface(d, at)
		default:
			p.raw(4, unrecognized, d)
		}
	}
}

// unrecognized comes before the bytes of a descriptor that lsusb does not
// know.
const unrecognized = "** UNRECOGNIZED:"

// config writes the descriptor of a configuration.
func (p *printer) config(d desc, step int) {
	p.line(2, "Configuration Descriptor:")
	p.num(4, narrow, "bLength", d.u8(0), "")
	p.num(4, narrow, "bDescriptorType", d.u8(1), "")
	p.hex(4, narrow, "wTotalLength", 4, uint32(d.u16(2)), "")
	p.num(4, narrow, "bNumInterfaces", d.u8(4), "")
	p.num(4, narrow, "bConfigurationValue", d.u8(5), "")
	p.str(4, narrow, "iConfiguration", d.u8(6))
	at := d.u8(7)
	p.hex(4, narrow, "bmAttributes", 2, uint32(at), "")
	if at&0x80 == 0 {
		p.line(6, "(Missing must-be-set bit!)")
	}
	if at&0x40 != 0 {
		p.line(6, "Self Powered")
	} else {
		p.line(6, "(Bus Powered)")
	}
	p.set(6, uint32(at), []string{5: "Remote Wakeup"})
	p.set(6, uint32(at), []string{4: "Battery Powered"})
	p.field(4, narrow+2, "MaxPower", fmt.Sprintf("%dmA", d.u8(8)*step), "")
}

// association writes the descriptor of interfaces that belong together.
func (p *printer) association(d desc) {
	class, sub, proto := p.class(d.u8(4), d.u8(5), d.u8(6))
	p.line(4, "Interface Association:")
	p.num(6, narrow, "bLength", d.u8(0), "")
	p.num(6, narrow, "bDescriptorType", d.u8(1), "")
	p.num(6, narrow, "bFirstInterface", d.u8(2), "")
	p.num(6, narrow, "bInterfaceCount", d.u8(3), "")
	p.num(6, narrow, "bFunctionClass", d.u8(4), " "+class)
	p.num(6, narrow, "bFunctionSubClass", d.u8(5), " "+sub)
	p.num(6, narrow, "bFunctionProtocol", d.u8(6), " "+proto)
	p.str(6, narrow, "iFunction", d.u8(7))
}

// iface writes the descriptor of an interface.
func (p *printer) iface(d desc) {
	class, sub, proto := p.class(d.u8(5), d.u8(6), d.u8(7))
	p.line(4, "Interface Descriptor:")
	p.num(6, narrow, "bLength", d.u8(0), "")
	p.num(6, narrow, "bDescriptorType", d.u8(1), "")
	p.num(6, narrow, "bInterfaceNumber", d.u8(2), "")
	p.num(6, narrow, "bAlternateSetting", d.u8(3), "")
	p.num(6, narrow, "bNumEndpoints", d.u8(4), "")
	p.num(6, narrow, "bInterfaceClass", d.u8(5), " "+class)
	p.num(6, narrow, "bInterfaceSubClass", d.u8(6), " "+sub)
	p.num(6, narrow, "bInterfaceProtocol", d.u8(7), " "+proto)
	p.str(6, narrow, "iInterface", d.u8(8))
}

// endpoint writes the descriptor of an endpoint. Those of audio have two
// more fields.
func (p *printer) endpoint(d desc) {
	at, size := d.u8(3), d.u16(4)
	p.line(6, "Endpoint Descriptor:")
	p.num(8, narrow, "bLength", d.u8(0), "")
	p.num(8, narrow, "bDescriptorType", d.u8(1), "")
	p.hex(8, narrow, "bEndpointAddress", 2, uint32(d.u8(2)), "  "+endpoint(d.u8(2)))
	p.num(8, narrow, "bmAttributes", at, "")
	p.line(10, "Transfer Type            %s", []string{"Control", "Isochronous", "Bulk", "Interrupt"}[at&3])
	p.line(10, "Synch Type               %s", []string{"None", "Asynchronous", "Adaptive", "Synchronous"}[at>>2&3])
	p.line(10, "Usage Type               %s", []string{"Data", "Feedback", "Implicit feedback Data", "(reserved)"}[at>>4&3])
	times := pick([]string{"1x", "2x", "3x"}, size>>11&3, "(??)")
	p.hex(8, narrow, "wMaxPacketSize", 4, uint32(size), fmt.Sprintf("  %s %d bytes", times, size&0x7ff))
	p.num(8, narrow, "bInterval", d.u8(6), "")
	if len(d) >= 9 {
		p.num(8, narrow, "bRefresh", d.u8(7), "")
		p.num(8, narrow, "bSynchAddress", d.u8(8), "")
	}
}

// companion writes what USB 3 adds to an endpoint with the attributes at.
func (p *printer) companion(d desc, at int) {
	p.num(8, narrow, "bMaxBurst", d.u8(2), "")
	switch at & 3 {
	case 1:
		if v := d.u8(3) & 3; v != 0 {
			p.num(8, narrow, "Mult", v, "")
		}
		p.num(8, narrow, "wBytesPerInterval", d.u16(4), "")
	case 2:
		if v := d.u8(3) & 31; v != 0 {
			p.num(8, narrow, "MaxStreams", 1<<v, "")
		}
	case 3:
		p.num(8, narrow, "wBytesPerInterval", d.u16(4), "")
	}
}
