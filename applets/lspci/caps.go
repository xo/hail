package lspci

import (
	"fmt"
	"iter"
	"strings"
)

// This file reads the chain of the standard capabilities of a device, and
// writes those that have no file of their own. A device can hold any byte in
// the chain, so each step has a bound, and a place that the chain had before
// ends it.

// capability is an element of a chain.
type capability struct {
	at, id int
	// version is the version of an extended capability.
	version int
	// looped tells that the chain came back to this place, and broken that
	// nobody can read it.
	looped, broken bool
}

// The IDs of the standard capabilities, from the list of the PCI-SIG.
const (
	capNull         = 0x00
	capPower        = 0x01
	capAGP          = 0x02
	capVPD          = 0x03
	capSlotID       = 0x04
	capMSI          = 0x05
	capHotSwap      = 0x06
	capPCIX         = 0x07
	capHyper        = 0x08
	capVendor       = 0x09
	capDebug        = 0x0a
	capCompactPCI   = 0x0b
	capHotPlug      = 0x0c
	capSubsystem    = 0x0d
	capAGP3         = 0x0e
	capSecure       = 0x0f
	capExpress      = 0x10
	capMSIX         = 0x11
	capSATA         = 0x12
	capAdvanced     = 0x13
	capEnhanced     = 0x14
	virtioVendor    = 0x1af4
	virtioFirst     = 0x1000
	virtioLast      = 0x107f
	maxCapabilities = 256
)

// firstCapability returns the place of the register that holds the start of
// the chain.
func (d *device) firstCapability() int {
	if d.conf.headerType() == headerCardbus {
		return 0x14
	}
	return 0x34
}

// capabilities gives the standard capabilities of the device, in the order of
// the chain.
func (d *device) capabilities() iter.Seq[capability] {
	return func(yield func(capability) bool) {
		if d.conf.u16(regStatus)&statusCapList == 0 {
			return
		}
		var seen [standardSize]bool
		at := int(d.conf.u8(d.firstCapability())) &^ 3
		for range maxCapabilities {
			if at == 0 {
				return
			}
			c := capability{at: at, looped: seen[at], broken: !d.conf.has(at, 2)}
			seen[at] = true
			if !c.broken {
				c.id = int(d.conf.u8(at))
			}
			if !yield(c) || c.looped || c.broken || c.id == 0xff {
				return
			}
			at = int(d.conf.u8(at+1)) &^ 3
		}
	}
}

// capabilities writes the capabilities of the device.
func (l *lister) capabilities(d *device) {
	if d.conf.u16(regStatus)&statusCapList == 0 {
		return
	}
	if first := int(d.conf.u8(d.firstCapability())) &^ 3; first != 0 && len(d.conf) <= headerSize {
		l.printf("\tCapabilities: <access denied>\n")
		return
	}
	express := false
	for c := range d.capabilities() {
		if c.broken {
			l.printf("\tCapabilities: <access denied>\n")
			return
		}
		l.printf("\tCapabilities: [%02x] ", c.at)
		switch {
		case c.looped:
			l.printf("<chain looped>\n")
			return
		case c.id == 0xff:
			l.printf("<chain broken>\n")
			return
		}
		express = express || c.id == capExpress
		l.capability(d, c.id, d.conf.from(c.at))
	}
	if express {
		l.extended(d)
	}
}

// capability writes the capability id, whose bytes are c.
func (l *lister) capability(d *device, id int, c config) {
	more := l.verbosity > 1
	switch id {
	case capNull:
		l.printf("Null\n")
	case capPower:
		l.power(c, more)
	case capAGP, capAGP3:
		l.agp(c, id, more)
	case capVPD:
		l.printf("Vital Product Data\n")
		if more {
			l.vitalData(d.vpd)
		}
	case capSlotID:
		v := c.u16(2)
		l.printf("Slot ID: %d slots, First%c, chassis %02x\n", bits(v, 0, 5), sign(v, 5), v>>8)
	case capMSI:
		l.msi(c, more)
	case capHotSwap:
		l.printf("CompactPCI hot-swap <?>\n")
	case capPCIX:
		l.pcix(d, c, more)
	case capHyper:
		l.printf("HyperTransport: %s\n", hyperName(c.u16(2)))
	case capVendor:
		l.vendorSpecific(d, c, more)
	case capDebug:
		v := c.u16(2)
		l.printf("Debug port: BAR=%d offset=%04x\n", v>>13, v&0x1fff)
	case capCompactPCI:
		l.printf("CompactPCI central resource control <?>\n")
	case capHotPlug:
		l.printf("Hot-plug capable\n")
	case capSubsystem:
		l.printf("Subsystem: %s\n", l.ids.subsystemPair(d, c.u16(4), c.u16(6)))
	case capSecure:
		l.printf("Secure device <?>\n")
	case capExpress:
		l.express(d, c, more)
	case capMSIX:
		v := c.u16(2)
		l.printf("MSI-X: Enable%c Count=%d Masked%c\n", sign(v, 15), v&0x7ff+1, sign(v, 14))
		if more && c.has(4, 8) {
			table, pending := c.u32(4), c.u32(8)
			l.printf("\t\tVector table: BAR=%d offset=%08x\n\t\tPBA: BAR=%d offset=%08x\n", table&7, table&^7, pending&7, pending&^7)
		}
	case capSATA:
		l.sata(c, more)
	case capAdvanced:
		l.printf("PCI Advanced Features\n")
		if more && c.has(3, 3) {
			l.printf("\t\tAFCap: %s\n\t\tAFCtrl: %s\n\t\tAFStatus: %s\n", marks(c.u8(3), mark{"TP", 0}, mark{"FLR", 1}),
				marks(c.u8(4), mark{"FLR", 0}), marks(c.u8(5), mark{"TP", 0}))
		}
	case capEnhanced:
		l.enhanced(d, c, more)
	default:
		l.printf("Capability ID %#02x [%04x]\n", id, c.u16(2))
	}
}

// power writes the capability of the power management.
func (l *lister) power(c config, more bool) {
	v := c.u16(2)
	l.printf("Power Management version %d\n", v&7)
	if !more {
		return
	}
	aux := [8]int{0, 55, 100, 160, 220, 270, 320, 375}[bits(v, 6, 3)]
	l.printf("\t\tFlags: %s AuxCurrent=%dmA PME(D0%c,D1%c,D2%c,D3hot%c,D3cold%c)\n",
		marks(v, mark{"PMEClk", 3}, mark{"DSI", 5}, mark{"D1", 9}, mark{"D2", 10}), aux,
		sign(v, 11), sign(v, 12), sign(v, 13), sign(v, 14), sign(v, 15))
	if !c.has(4, 4) {
		return
	}
	s := c.u16(4)
	l.printf("\t\tStatus: D%d %s DSel=%d DScale=%d PME%c\n", s&3, marks(s, mark{"NoSoftRst", 3}, mark{"PME-Enable", 8}),
		bits(s, 9, 4), bits(s, 13, 2), sign(s, 15))
	if b := c.u8(6); b != 0 {
		l.printf("\t\tBridge: PM%c B3%c\n", sign(b, 7), sign(^b, 6))
	}
}

// msi writes the capability of the interrupts that are messages.
func (l *lister) msi(c config, more bool) {
	v := c.u16(2)
	l.printf("MSI: Enable%c Count=%d/%d %s\n", sign(v, 0), 1<<bits(v, 4, 3), 1<<bits(v, 1, 3), marks(v, mark{"Maskable", 8}, mark{"64bit", 7}))
	if !more {
		return
	}
	at := 8
	if v&(1<<7) != 0 {
		at = 12
	}
	if !c.has(at, 2) {
		return
	}
	l.printf("\t\tAddress: ")
	if at == 12 {
		l.printf("%08x", c.u32(8))
	}
	l.printf("%08x  Data: %04x\n", c.u32(4), c.u16(at))
	if v&(1<<8) != 0 && c.has(at+4, 8) {
		l.printf("\t\tMasking: %08x  Pending: %08x\n", c.u32(at+4), c.u32(at+8))
	}
}

// agp writes the capability of the port for graphics.
func (l *lister) agp(c config, id int, more bool) {
	if id == capAGP3 {
		l.printf("AGP3 <?>\n")
		return
	}
	v := c.u8(2)
	l.printf("AGP version %x.%x\n", v>>4, v&0xf)
	if !more || !c.has(4, 8) {
		return
	}
	status, cmd := c.u32(4), c.u32(8)
	fast := v >= 0x30 && status&8 != 0
	l.printf("\t\tStatus: RQ=%d Iso%c ArqSz=%d Cal=%d %s Rate=%s\n", status>>24+1, sign(status, 16), bits(status, 13, 3), bits(status, 10, 3),
		marks(status, mark{"SBA", 9}, mark{"ITACoh", 8}, mark{"GART64", 7}, mark{"HTrans", 6}, mark{"64bit", 5}, mark{"FW", 4}, mark{"AGP3", 3}),
		agpRate(status, fast))
	l.printf("\t\tCommand: RQ=%d ArqSz=%d Cal=%d %s Rate=%s\n", cmd>>24+1, bits(cmd, 13, 3), bits(cmd, 10, 3),
		marks(cmd, mark{"SBA", 9}, mark{"AGP", 8}, mark{"GART64", 7}, mark{"64bit", 5}, mark{"FW", 4}), agpRate(cmd, fast))
}

// agpRate returns the speeds in the low bits of v. The speeds of version 3
// are four times as high.
func agpRate(v uint32, fast bool) string {
	names := []string{"x1", "x2", "x4"}
	if fast {
		names = []string{"x4", "x8", "x16"}
	}
	var list []string
	for i, n := range names {
		if v>>i&1 != 0 {
			list = append(list, n)
		}
	}
	if len(list) == 0 {
		return "<none>"
	}
	return strings.Join(list, ",")
}

// pcix writes the capability of PCI-X.
func (l *lister) pcix(d *device, c config, more bool) {
	place := func(v uint32) string {
		return fmt.Sprintf("%02x:%02x.%d", bits(v, 8, 8), bits(v, 3, 5), v&7)
	}
	if d.conf.headerType() == headerBridge {
		l.printf("PCI-X bridge device\n")
		if !more || !c.has(4, 12) {
			return
		}
		side := []mark{{"64bit", 0}, {"133MHz", 1}, {"SCD", 2}, {"USC", 3}, {"SCO", 4}, {"SRD", 5}}
		s := c.u16(2)
		speed := bits(s, 6, 3)
		l.printf("\t\tSecondary Status: %s Freq=%s\n", marks(s, side...), pick([]string{"conv", "66MHz", "100MHz", "133MHz"}, speed, fmt.Sprintf("?%d", speed)))
		s = c.u32(4)
		l.printf("\t\tStatus: Dev=%s %s\n", place(s), marks(s>>16, side...))
		for i, name := range []string{"Upstream", "Downstream"} {
			v := c.u32(8 + 4*i)
			l.printf("\t\t%s: Capacity=%d CommitmentLimit=%d\n", name, v&0xffff, v>>16)
		}
		return
	}
	l.printf("PCI-X non-bridge device\n")
	if !more || !c.has(4, 4) {
		return
	}
	most := [8]int{1, 2, 3, 4, 8, 12, 16, 32}
	cmd, s := c.u16(2), c.u32(4)
	l.printf("\t\tCommand: %s RBC=%d OST=%d\n", marks(cmd, mark{"DPERE", 0}, mark{"ERO", 1}), 512<<bits(cmd, 2, 2), most[bits(cmd, 4, 3)])
	kind := "simple"
	if s&(1<<20) != 0 {
		kind = "bridge"
	}
	l.printf("\t\tStatus: Dev=%s %s DC=%s DMMRBC=%d DMOST=%d DMCRS=%d %s\n", place(s),
		marks(s, mark{"64bit", 16}, mark{"133MHz", 17}, mark{"SCD", 18}, mark{"USC", 19}), kind,
		512<<bits(s, 21, 2), most[bits(s, 23, 3)], 8<<bits(s, 26, 3), marks(s, mark{"RSCEM", 29}, mark{"266MHz", 30}, mark{"533MHz", 31}))
}

// hyperName returns the name of a capability of HyperTransport, from its
// register of the command. hail does not decode what follows.
func hyperName(cmd uint32) string {
	switch kind := cmd >> 11; {
	case kind < 4:
		return "Slave or Primary Interface"
	case kind < 8:
		return "Host or Secondary Interface"
	case kind == 0x11:
		return fmt.Sprintf("Revision ID: %d.%02d", bits(cmd, 5, 3), cmd&0x1f)
	case kind == 0x15:
		return "MSI Mapping " + marks(cmd, mark{"Enable", 0}, mark{"Fixed", 1})
	default:
		return pick([]string{
			0x08: "Switch", 0x10: "Interrupt Discovery and Configuration", 0x12: "UnitID Clumping",
			0x13: "Extended Configuration Space Access", 0x14: "Address Mapping", 0x16: "DirectRoute",
			0x17: "VCSet", 0x18: "Retry Mode", 0x19: "X86 (reserved)",
		}, kind, fmt.Sprintf("#%02x", kind))
	}
}

// vendorSpecific writes a capability whose form the vendor chose. The devices
// of virtio describe their regions there.
func (l *lister) vendorSpecific(d *device, c config, more bool) {
	length := c.u8(2)
	if d.vendor != virtioVendor || d.device < virtioFirst || d.device > virtioLast || length < 16 || !c.has(0, int(length)) {
		l.printf("Vendor Specific Information: Len=%02x <?>\n", length)
		return
	}
	kind := c.u8(3)
	l.printf("Vendor Specific Information: VirtIO: %s\n",
		pick([]string{1: "CommonCfg", 2: "Notify", 3: "ISR", 4: "DeviceCfg", 8: "SharedMemory"}, kind, "<unknown>"))
	if !more {
		return
	}
	offset, size := uint64(c.u32(8)), uint64(c.u32(12))
	switch {
	case kind == 8 && length < 24:
		// The device says that a part is missing.
	case kind == 8:
		offset |= uint64(c.u32(16)) << 32
		size |= uint64(c.u32(20)) << 32
		l.printf("\t\tBAR=%d offset=%016x size=%016x id=%d\n", c.u8(4), offset, size, c.u8(5))
	case kind == 2 && length >= 20:
		l.printf("\t\tBAR=%d offset=%08x size=%08x multiplier=%08x\n", c.u8(4), offset, size, c.u32(16))
	default:
		l.printf("\t\tBAR=%d offset=%08x size=%08x\n", c.u8(4), offset, size)
	}
}

// sata writes the capability of a controller of SATA.
func (l *lister) sata(c config, more bool) {
	v := c.u8(2)
	l.printf("SATA HBA v%d.%d", v>>4, v&0xf)
	if more && c.has(4, 4) {
		switch r := c.u32(4); {
		case r&0xf >= 4 && r&0xf <= 9:
			l.printf(" BAR%d Offset=%08x", r&0xf-4, bits(r, 4, 20))
		case r&0xf == 0xf:
			l.printf(" InCfgSpace")
		default:
			l.printf(" BAR??%d", r&0xf)
		}
	}
	l.printf("\n")
}

// enhancedKinds holds the kinds of a region of the enhanced allocation.
var enhancedKinds = []string{
	0: "memory space, non-prefetchable",
	1: "memory space, prefetchable",
	2: "I/O space",
	3: "VF memory space, prefetchable",
	4: "VF memory space, non-prefetchable",
	5: "allocation behind bridge, non-prefetchable memory",
	6: "allocation behind bridge, prefetchable memory",
	7: "allocation behind bridge, I/O space",
}

// enhanced writes the enhanced allocation, where a device has fixed regions.
func (l *lister) enhanced(d *device, c config, more bool) {
	count := int(bits(c.u16(2), 0, 6))
	l.printf("Enhanced Allocation (EA): NumEntries=%d", count)
	at := 4
	if d.conf.headerType() == headerBridge && c.has(4, 4) {
		l.printf(", secondary=%d, subordinate=%d", c.u8(4), c.u8(5))
		at = 8
	}
	l.printf("\n")
	if !more {
		return
	}
	for i := range count {
		if !c.has(at, 4) {
			return
		}
		v := c.u32(at)
		words := int(v & 7)
		l.printf("\t\tEntry %d: %s EntrySize=%d\n", i, marks(v, mark{"Enable", 31}, mark{"Writable", 30}), words)
		l.printf("\t\t\t BAR Equivalent Indicator: %s\n", enhancedBAR(bits(v, 4, 4)))
		first, second := bits(v, 8, 8), bits(v, 16, 8)
		l.printf("\t\t\t PrimaryProperties: %s\n", enhancedKind(first))
		l.printf("\t\t\t SecondaryProperties: %s%s\n", enhancedKind(second),
			text(second == 0xff, ", PrimaryProperties should be used"))
		if words >= 2 && c.has(at+4, 4*words) {
			base, limit := c.u32(at+4), c.u32(at+8)
			next := at + 12
			l.printf("\t\t\t Base: ")
			if base&2 != 0 {
				l.printf("%x", c.u32(next))
				next += 4
			}
			l.printf("%08x\n\t\t\t MaxOffset: ", base&^3)
			if limit&2 != 0 {
				l.printf("%x", c.u32(next))
			}
			l.printf("%08x\n", limit|3)
		}
		at += 4 + 4*words
	}
}

// enhancedKind returns the name of a kind of region.
func enhancedKind(kind uint32) string {
	switch kind {
	case 0xfd:
		return "memory space resource unavailable for use"
	case 0xfe:
		return "I/O space resource unavailable for use"
	case 0xff:
		return "entry unavailable for use"
	}
	return pick(enhancedKinds, kind, fmt.Sprintf("[%02x]", kind))
}

// enhancedBAR returns what a region of the enhanced allocation stands for.
func enhancedBAR(n uint32) string {
	switch {
	case n <= 5:
		return fmt.Sprintf("BAR %d", n)
	case n == 6:
		return "resource behind function"
	case n == 7:
		return "not indicated"
	case n == 8:
		return "expansion ROM"
	case n <= 14:
		return fmt.Sprintf("VF-BAR %d", n-9)
	}
	return "reserved"
}
