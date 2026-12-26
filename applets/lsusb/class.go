package lsusb

import (
	"fmt"
	"strings"
)

// tooShort is what lsusb writes about a descriptor that lacks fields.
const tooShort = "Warning: Descriptor too short"

// classInterface writes a descriptor that belongs to the interface of at.
func (p *printer) classInterface(d desc, at place) {
	t := d.u8(1)
	switch {
	case at.class == classAudio && t == typeClassIface && at.sub >= 1 && at.sub <= 3 && at.proto == 0:
		p.audio(d, at.sub)
	case at.class == classComm && t == typeClassIface:
		p.comm(d, 6)
	case at.class == classHID && t == typeClassDevice:
		p.hid(d)
	case at.class == classCard && t == typeClassDevice:
		p.card(d)
	case at.class == classVideo && t == typeClassIface && at.sub == 1:
		p.videoControl(d)
	case at.class == classVideo && t == typeClassIface && at.sub == 2:
		p.videoStream(d)
	case at.class == classApp && at.sub == 1 && t == typeClassDevice:
		p.firmware(d)
	default:
		p.raw(6, unrecognized, d)
	}
}

// classEndpoint writes a descriptor that belongs to the endpoint of at.
func (p *printer) classEndpoint(d desc, at place) {
	t := d.u8(1)
	switch {
	case at.class == classAudio && t == typeClassEP && (at.sub == 2 || at.sub == 3) && at.proto == 0:
		p.audioEndpoint(d, at.sub)
	case at.class == classComm && t == typeClassIface:
		p.comm(d, 6)
	case at.class == classVideo && at.sub == 1 && t == typeClassEP && len(d) >= 5:
		p.line(8, "VideoControl Endpoint Descriptor:")
		p.num(10, narrow, "bLength", d.u8(0), "")
		p.num(10, narrow, "bDescriptorType", d.u8(1), "")
		p.num(10, narrow, "bDescriptorSubtype", d.u8(2), " ("+pick([]string{3: "EP_INTERRUPT"}, d.u8(2), "invalid")+")")
		p.num(10, narrow, "wMaxTransferSize", d.u16(3), "")
	case at.class == classMass && at.sub == 6 && at.proto == 0x62 && t == typeClassIface && len(d) >= 4:
		pipe := pick([]string{1: "Command pipe", 2: "Status pipe", 3: "Data-in pipe", 4: "Data-out pipe"}, d.u8(2), "Reserved")
		p.line(8, "%s (0x%02x)", pipe, d.u8(2))
	default:
		label := map[int]string{typeClassDevice: "DEVICE CLASS:", typeClassIface: "INTERFACE CLASS:"}[t]
		if label == "" {
			label = unrecognized
		}
		p.raw(8, label, d)
	}
}

// hid writes the descriptor of a device for people, from the specification of
// HID 1.11, section 6.2.1.
func (p *printer) hid(d desc) {
	if len(d) < 6+3*d.u8(5) {
		p.line(6, tooShort)
	}
	p.line(8, "HID Device Descriptor:")
	p.num(10, narrow, "bLength", d.u8(0), "")
	p.num(10, narrow, "bDescriptorType", d.u8(1), "")
	p.field(10, narrow, "bcdHID", bcd(d.u16(2)), "")
	country := p.name("HCC", fmt.Sprintf("%02d", d.u8(4)))
	p.num(10, narrow, "bCountryCode", d.u8(4), " "+p.known(country))
	p.num(10, narrow, "bNumDescriptors", d.u8(5), "")
	for i := 6; i+3 <= len(d) && i < 6+3*d.u8(5); i += 3 {
		p.num(10, narrow, "bDescriptorType", d.u8(i), " "+p.known(p.name("HID", hex2(d.u8(i)))))
		p.num(10, narrow, "wDescriptorLength", d.u16(i+1), "")
	}
	// Only a request to the device gives the reports, which hail does not
	// make.
	p.line(10, "Report Descriptors: ")
	p.line(12, "** UNAVAILABLE **")
}

// known returns name, or Unknown when a list is there and has no name.
func (p *printer) known(name string) string {
	if name == "" && p.list != nil {
		return "Unknown"
	}
	return name
}

// commKind is a kind of descriptor of a device for communications.
type commKind struct {
	name string
	size int
	// more tells that a descriptor can have more than size bytes.
	more bool
	show func(p *printer, d desc, in int)
}

// commKinds holds the kinds that lsusb knows, from the specifications CDC 1.2
// and its parts for Ethernet, NCM, MBIM and mobile telephones.
var commKinds = map[int]commKind{
	0x00: {"Header", 5, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC Header:")
		p.left(in+2, "bcdCDC", bcd(d.u16(3)))
	}},
	0x01: {"Call Management", 5, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC Call Management:")
		p.left(in+2, "bmCapabilities", fmt.Sprintf("0x%02x", d.u8(3)))
		p.set(in+4, uint32(d.u8(3)), []string{"call management", "use DataInterface"})
		p.num(in+2, narrow, "bDataInterface", d.u8(4), "")
	}},
	0x02: {"ACM", 4, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC ACM:")
		p.capabilities(in+2, d.u8(3), []string{"get/set/clear comm features", "line coding and serial state", "sends break", "connection notifications"})
	}},
	0x06: {"Union", 5, true, func(p *printer, d desc, in int) {
		p.line(in, "CDC Union:")
		p.num(in+2, narrow, "bMasterInterface", d.u8(3), "")
		var b strings.Builder
		for _, n := range d.from(4) {
			fmt.Fprintf(&b, "%d ", n)
		}
		p.line(in+2, "bSlaveInterface         %s", b.String())
	}},
	0x07: {"Country Selection", 6, true, func(p *printer, d desc, in int) {
		p.line(in, "Country Selection:")
		p.num(in+2, 28, "iCountryCodeRelDate", d.u8(3), " "+p.missing(d.u8(3)))
		for i := 4; i+2 <= len(d); i += 2 {
			p.line(in+2, "wCountryCode          0x%02x%02x", d.u8(i), d.u8(i+1))
		}
	}},
	0x08: {"Telephone Operations", 4, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC Telephone operations:")
		p.capabilities(in+2, d.u8(3), []string{"simple mode", "standalone mode", "computer centric mode"})
	}},
	0x0a: {"Network Channel Terminal", 7, false, func(p *printer, d desc, in int) {
		p.line(in, "Network Channel Terminal:")
		p.num(in+2, narrow+2, "bEntityId", d.u8(3), "")
		p.num(in+2, narrow+2, "iName", d.u8(4), " "+p.dev.text(d.u8(4)))
		p.num(in+2, narrow+2, "bChannelIndex", d.u8(5), "")
		p.num(in+2, narrow+2, "bPhysicalInterface", d.u8(6), "")
	}},
	0x0f: {"Ethernet", 13, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC Ethernet:")
		p.num(in+2, middle, "iMacAddress", d.u8(3), " "+p.missing(d.u8(3)))
		p.hex(in+2, middle, "bmEthernetStatistics", 8, d.u32(4), "")
		p.num(in+2, middle, "wMaxSegmentSize", d.u16(8), "")
		p.hex(in+2, middle, "wNumberMCFilters", 4, uint32(d.u16(10)), "")
		p.num(in+2, middle, "bNumberPowerFilters", d.u8(12), "")
	}},
	0x11: {"WHCM version", 5, false, version("CDC WHCM:", "bcdVersion")},
	0x12: {"MDLM", 21, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC MDLM:")
		p.left(in+2, "bcdCDC", bcd(d.u16(3)))
		p.line(in+2, "bGUID               %s", d.guid(5))
	}},
	0x13: {"MDLM detail", 5, true, func(p *printer, d desc, in int) {
		p.line(in, "CDC MDLM detail:")
		p.left(in+2, "bGuidDescriptorType", fmt.Sprintf("%02x", d.u8(3)))
		p.left(in+2, "bDetailData", d.from(4).String())
	}},
	0x14: {"Device Management", 7, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC Device Management:")
		p.left(in+2, "bcdVersion", bcd(d.u16(3)))
		p.left(in+2, "wMaxCommand", fmt.Sprint(d.u16(5)))
	}},
	0x15: {"OBEX", 5, false, version("CDC OBEX:", "bcdVersion")},
	0x16: {"Command Set", 22, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC Command Set:")
		p.left(in+2, "bcdVersion", bcd(d.u16(3)))
		p.num(in+2, narrow, "iCommandSet", d.u8(5), " "+p.missing(d.u8(5)))
		p.left(in+2, "bGUID", d.guid(6))
	}},
	0x1a: {"NCM", 6, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC NCM:")
		p.left(in+2, "bcdNcmVersion", bcd(d.u16(3)))
		p.networkCapabilities(in+2, d.u8(5))
	}},
	0x1b: {"MBIM", 12, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC MBIM:")
		p.left(in+2, "bcdMBIMVersion", bcd(d.u16(3)))
		p.left(in+2, "wMaxControlMessage", fmt.Sprint(d.u16(5)))
		p.left(in+2, "bNumberFilters", fmt.Sprint(d.u8(7)))
		p.left(in+2, "bMaxFilterSize", fmt.Sprint(d.u8(8)))
		p.left(in+2, "wMaxSegmentSize", fmt.Sprint(d.u16(9)))
		p.networkCapabilities(in+2, d.u8(11))
	}},
	0x1c: {"MBIM Extended", 8, false, func(p *printer, d desc, in int) {
		p.line(in, "CDC MBIM Extended:")
		p.field(in+2, wide, "bcdMBIMExtendedVersion", bcd(d.u16(3)), "")
		p.num(in+2, wide, "bMaxOutstandingCommandMessages", d.u8(5), "")
		p.num(in+2, wide, "wMTU", d.u16(6), "")
	}},
}

// version returns the writer of a descriptor that holds only a version.
func version(title, name string) func(*printer, desc, int) {
	return func(p *printer, d desc, in int) {
		p.line(in, "%s", title)
		p.left(in+2, name, bcd(d.u16(3)))
	}
}

// comm writes a descriptor of a device for communications.
func (p *printer) comm(d desc, in int) {
	k, ok := commKinds[d.u8(2)]
	switch {
	case len(d) < 3:
		p.line(in, tooShort)
	case !ok:
		p.raw(in, "UNRECOGNIZED CDC:", d)
	case len(d) < k.size || len(d) > k.size && !k.more:
		p.raw(in, "INVALID CDC ("+k.name+"):", d)
	default:
		k.show(p, d, in)
	}
}

// missing returns the string n, or a mark when nobody knows it.
func (p *printer) missing(n int) string {
	if s := p.dev.text(n); s != "" {
		return s
	}
	return "(??)"
}

// capabilities writes a set of capabilities, the highest bit first.
func (p *printer) capabilities(in, v int, names []string) {
	p.left(in, "bmCapabilities", fmt.Sprintf("0x%02x", v))
	p.reversed(in+2, v, names)
}

// networkCapabilities writes what a device for a network can do.
func (p *printer) networkCapabilities(in, v int) {
	p.left(in, "bmNetworkCapabilities", fmt.Sprintf("0x%02x", v))
	p.reversed(in+2, v, []string{"packet filter", "net address", "encapsulated commands", "max datagram size", "crc mode", "8-byte ntb input size"})
}

// reversed writes the name of each bit of v that is set, the highest first.
func (p *printer) reversed(in, v int, names []string) {
	for i := len(names) - 1; i >= 0; i-- {
		if v>>i&1 != 0 {
			p.line(in, "%s", names[i])
		}
	}
}

// cardSize is the length of the descriptor of a reader of chip cards.
const cardSize = 54

// card writes the descriptor of a reader of chip cards, from the
// specification CCID 1.1, section 5.1.
func (p *printer) card(d desc) {
	const in = 8
	if len(d) < cardSize {
		p.line(6, tooShort)
		return
	}
	hex := func(n uint32) string { return fmt.Sprintf("%08X", n) }
	p.line(6, "ChipCard Interface Descriptor:")
	p.num(in, narrow, "bLength", d.u8(0), "")
	p.num(in, narrow, "bDescriptorType", d.u8(1), "")
	note := ""
	if v := d.u16(2); v != 0x100 && v != 0x110 {
		note = "  (Warning: Only accurate for version 1.0/1.1)"
	}
	p.field(in, narrow, "bcdCCID", bcd(d.u16(2)), note)
	p.num(in, narrow, "nMaxSlotIndex", d.u8(4), "")
	p.num(in, narrow, "bVoltageSupport", d.u8(5), " "+words(uint32(d.u8(5)), []string{"5.0V", "3.0V", "1.8V"})+" ")
	protocols := " " + words(d.u32(6), []string{"T=0", "T=1"})
	if d.u32(6)&^3 != 0 {
		protocols += " (Invalid values detected)"
	}
	p.num(in, narrow, "dwProtocols", int(d.u32(6)), protocols)
	p.num(in, narrow, "dwDefaultClock", int(d.u32(10)), "")
	p.num(in, narrow, "dwMaximumClock", int(d.u32(14)), "")
	p.num(in, narrow, "bNumClockSupported", d.u8(18), "")
	p.num(in, narrow, "dwDataRate", int(d.u32(19)), " bps")
	p.num(in, narrow, "dwMaxDataRate", int(d.u32(23)), " bps")
	p.num(in, narrow, "bNumDataRatesSupp.", d.u8(27), "")
	p.num(in, narrow, "dwMaxIFSD", int(d.u32(28)), "")
	p.field(in, narrow, "dwSyncProtocols", hex(d.u32(32)), " "+words(d.u32(32), []string{"2-wire", "3-wire", "I2C"}))
	p.field(in, narrow, "dwMechanical", hex(d.u32(36)), " "+words(d.u32(36), []string{"accept", "eject", "capture", "lock"}))
	features := d.u32(40)
	p.field(in, narrow, "dwFeatures", hex(features), "")
	p.set(in+2, features, []string{
		1: "Auto configuration based on ATR", 2: "Auto activation on insert", 3: "Auto voltage selection",
		4: "Auto clock change", 5: "Auto baud rate change",
	})
	const negotiation = 3 << 6
	if features&negotiation == negotiation {
		p.line(in, "WARNING: conflicting negotiation features")
	} else {
		p.set(in+2, features, []string{6: "Auto parameter negotiation made by CCID", 7: "Auto PPS made by CCID"})
	}
	p.set(in+2, features, []string{
		8: "CCID can set ICC in clock stop mode", 9: "NAD value other than 0x00 accepted (T=1)", 10: "Auto IFSD exchange (T=1)",
	})
	if level := pick([]string{"Character", "TPDU", "Short APDU", 4: "Short and extended APDU"}, int(features>>16&7), ""); level != "" {
		p.line(in+2, "%s level exchange", level)
	} else {
		p.line(in, "WARNING: conflicting exchange levels")
	}
	p.set(in+2, features, []string{20: "USB wakeup on ICC insertion and removal"})
	p.num(in, narrow, "dwMaxCCIDMsgLen", int(d.u32(44)), "")
	for i, name := range []string{"bClassGetResponse", "bClassEnvelope"} {
		v := fmt.Sprintf("%02X", d.u8(48+i))
		if v == "FF" {
			v = "echo"
		}
		p.field(in, narrow, name, v, "")
	}
	if v := d.u16(50); v == 0 {
		p.left(in, "wlcdLayout", "none")
	} else {
		p.left(in, "wlcdLayout", fmt.Sprintf("%d cols %d lines", v&0xff, v>>8))
	}
	p.num(in, narrow, "bPINSupport", d.u8(52), " "+words(uint32(d.u8(52)), []string{"verification", "modification"}))
	p.num(in, narrow, "bMaxCCIDBusySlots", d.u8(53), "")
}

// firmware writes the descriptor of an interface that takes new firmware,
// from the specification DFU 1.1, section 4.1.3.
func (p *printer) firmware(d desc) {
	if len(d) < 7 {
		p.line(6, tooShort)
		return
	}
	at := d.u8(2)
	choose := func(bit int, set, clear string) string {
		if at>>bit&1 != 0 {
			return set
		}
		return clear
	}
	p.line(6, "Device Firmware Upgrade Interface Descriptor:")
	p.num(8, wide, "bLength", d.u8(0), "")
	p.num(8, wide, "bDescriptorType", d.u8(1), "")
	p.num(8, wide, "bmAttributes", at, "")
	if at&0xf0 != 0 {
		p.line(10, "(unknown attributes!)")
	}
	p.line(10, "%s", choose(3, "Will Detach", "Will Not Detach"))
	p.line(10, "Manifestation %s", choose(2, "Tolerant", "Intolerant"))
	p.line(10, "Upload %s", choose(1, "Supported", "Unsupported"))
	p.line(10, "Download %s", choose(0, "Supported", "Unsupported"))
	p.num(8, wide, "wDetachTimeout", d.u16(3), " milliseconds")
	p.num(8, wide, "wTransferSize", d.u16(5), " bytes")
	if len(d) >= 9 {
		p.line(8, "bcdDFUVersion                   %s", bcd(d.u16(7)))
	}
}
