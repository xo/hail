package lspci

import (
	"fmt"
	"iter"
	"slices"
	"strconv"
	"strings"
)

// This file reads the chain of the extended capabilities of a device of PCI
// Express, and writes them. The registers come from the base specification of
// PCI Express.

// The IDs of the extended capabilities that hail decodes.
const (
	extNull       = 0x00
	extErrors     = 0x01
	extChannel    = 0x02
	extSerial     = 0x03
	extCollector  = 0x07
	extChannelMF  = 0x09
	extVendor     = 0x0b
	extAccess     = 0x0d
	extRouting    = 0x0e
	extAddress    = 0x0f
	extVirtual    = 0x10
	extRequests   = 0x13
	extResize     = 0x15
	extHints      = 0x17
	extLatency    = 0x18
	extSecondary  = 0x19
	extProcess    = 0x1b
	extContain    = 0x1d
	extSubstates  = 0x1e
	extTime       = 0x1f
	extDesignated = 0x23
	extResizeVF   = 0x24
	extPhy16      = 0x26
	extMargin     = 0x27
	extPhy32      = 0x2a
	extObjects    = 0x2e
	extPhy64      = 0x31
)

// extraNames holds the names of the extended capabilities that hail does not
// decode.
var extraNames = map[int]string{
	0x04: "Power Budgeting", 0x05: "Root Complex Link", 0x06: "Root Complex Internal Link",
	0x08: "Multi-Function Virtual Channel", 0x0a: "Root Complex Register Block",
	0x11: "Multi-Root I/O Virtualization", 0x12: "Multicast", 0x16: "Dynamic Power Allocation",
	0x1a: "Protocol Multiplexing", 0x1c: "LN Requester", 0x20: "PCI Express over M_PHY",
	0x21: "FRS Queueing", 0x22: "Readiness Time Reporting", 0x25: "Data Link Feature",
	0x28: "Hierarchy ID", 0x29: "Native PCIe Enclosure Management", 0x2f: "Device 3",
	0x30: "Integrity & Data Encryption", 0x32: "Flit Logging", 0x34: "Flit Error Injection",
}

// extendedCapabilities gives the extended capabilities of the device, in the
// order of the chain.
func (d *device) extendedCapabilities() iter.Seq[capability] {
	return func(yield func(capability) bool) {
		// An element has at least 4 bytes, so a chain that does not come
		// back has fewer elements than this.
		seen := make(map[int]bool)
		for at := standardSize; at >= standardSize && d.conf.has(at, 4); {
			v := d.conf.u32(at)
			if v == 0 || v == 0xffffffff {
				return
			}
			c := capability{at: at, id: int(v & 0xffff), version: int(bits(v, 16, 4)), looped: seen[at]}
			seen[at] = true
			if !yield(c) || c.looped {
				return
			}
			at = int(v>>20) &^ 3
		}
	}
}

// extended writes the extended capabilities of the device.
func (l *lister) extended(d *device) {
	for c := range d.extendedCapabilities() {
		l.printf("\tCapabilities: [%03x", c.at)
		if l.verbosity > 1 {
			l.printf(" v%d", c.version)
		}
		l.printf("] ")
		if c.looped {
			l.printf("<chain looped>\n")
			return
		}
		l.extendedCapability(d, c, d.conf.from(c.at))
	}
}

// extendedCapability writes the extended capability e, whose bytes are c.
func (l *lister) extendedCapability(d *device, e capability, c config) {
	more := l.verbosity > 1
	switch e.id {
	case extNull:
		l.printf("Null\n")
	case extErrors:
		l.errors(d, c, more)
	case extChannel, extChannelMF:
		l.channels(e, c, more)
	case extSerial:
		l.printf("Device Serial Number ")
		for i := range 8 {
			l.printf("%s%02x", text(i > 0, "-"), c.u8(11-i))
		}
		l.printf("\n")
	case extCollector:
		l.collector(e, c, more)
	case extVendor:
		v := c.u32(4)
		l.printf("Vendor Specific Information: ID=%04x Rev=%d Len=%03x <?>\n", v&0xffff, bits(v, 16, 4), v>>20)
	case extAccess:
		l.printf("Access Control Services\n")
		if more && c.has(4, 4) {
			list := []mark{{"SrcValid", 0}, {"TransBlk", 1}, {"ReqRedir", 2}, {"CmpltRedir", 3}, {"UpstreamFwd", 4}, {"EgressCtrl", 5}, {"DirectTrans", 6}}
			l.printf("\t\tACSCap:\t%s\n\t\tACSCtl:\t%s\n", marks(c.u16(4), list...), marks(c.u16(6), list...))
		}
	case extRouting:
		l.printf("Alternative Routing-ID Interpretation (ARI)\n")
		if more && c.has(4, 4) {
			v, w := c.u16(4), c.u16(6)
			list := []mark{{"MFVC", 0}, {"ACS", 1}}
			l.printf("\t\tARICap:\t%s, Next Function: %d\n\t\tARICtl:\t%s, Function Group: %d\n", marks(v, list...), v>>8, marks(w, list...), bits(w, 4, 3))
		}
	case extAddress:
		l.printf("Address Translation Service (ATS)\n")
		if more && c.has(4, 4) {
			v, w := c.u16(4), c.u16(6)
			l.printf("\t\tATSCap:\tInvalidate Queue Depth: %02x\n\t\tATSCtl:\tEnable%c, Smallest Translation Unit: %02x\n", v&0x1f, sign(w, 15), w&0x1f)
		}
	case extVirtual:
		l.virtualization(c, more)
	case extRequests:
		l.printf("Page Request Interface (PRI)\n")
		if more && c.has(4, 12) {
			l.printf("\t\tPRICtl: %s\n\t\tPRISta: %s\n", marks(c.u16(4), mark{"Enable", 0}, mark{"Reset", 1}),
				marks(c.u16(6), mark{"RF", 0}, mark{"UPRGI", 1}, mark{"Stopped", 8}, mark{"PASID", 15}))
			l.printf("\t\tPage Request Capacity: %08x, Page Request Allocation: %08x\n", c.u32(8), c.u32(12))
		}
	case extResize:
		l.resizable("Physical", c, more)
	case extResizeVF:
		l.resizable("Virtual", c, more)
	case extHints:
		l.hints(c, more)
	case extLatency:
		l.printf("Latency Tolerance Reporting\n")
		if more && c.has(4, 4) {
			l.printf("\t\tMax snoop latency: %s\n\t\tMax no snoop latency: %s\n", tolerance(c.u16(4)), tolerance(c.u16(6)))
		}
	case extSecondary:
		l.secondary(c, more)
	case extProcess:
		l.printf("Process Address Space ID (PASID)\n")
		if more && c.has(4, 4) {
			v, w := c.u16(4), c.u16(6)
			l.printf("\t\tPASIDCap: %s, Max PASID Width: %02x\n", marks(v, mark{"Exec", 1}, mark{"Priv", 2}), bits(v, 8, 5))
			l.printf("\t\tPASIDCtl: %s\n", marks(w, mark{"Enable", 0}, mark{"Exec", 1}, mark{"Priv", 2}))
		}
	case extContain:
		l.containment(c, more)
	case extSubstates:
		l.substates(c, more)
	case extTime:
		l.precision(c, more)
	case extDesignated:
		v := c.u32(4)
		l.printf("Designated Vendor-Specific: Vendor=%04x ID=%04x Rev=%d Len=%d <?>\n", v&0xffff, c.u16(8), bits(v, 16, 4), v>>20)
	case extPhy16:
		l.printf("Physical Layer 16.0 GT/s\n")
		if more && c.has(12, 4) {
			l.printf("\t\tPhy16Sta: %s\n", marks(c.u32(12), equalized...))
		}
	case extMargin:
		l.printf("Lane Margining at the Receiver\n")
		if more && c.has(4, 4) {
			l.printf("\t\tPortCap: Uses Driver%c\n\t\tPortSta: %s\n", sign(c.u16(4), 0), marks(c.u16(6), mark{"MargReady", 0}, mark{"MargSoftReady", 1}))
		}
	case extPhy32:
		l.phy32(c, more)
	case extObjects:
		l.objects(c, more)
	case extPhy64:
		l.printf("Physical Layer 64.0 GT/s\n")
		if more && c.has(12, 4) {
			v := c.u32(12)
			l.printf("\t\tPhy64Sta: %s\n\t\t\t  %s\n", marks(v, equalized...),
				marks(v, mark{"TxPrecodeOn", 5}, mark{"TxPrecodeReq", 6}, mark{"NoEqualizationNeededRecv", 7}))
		}
	default:
		if name := extraNames[e.id]; name != "" {
			l.printf("%s <?>\n", name)
			return
		}
		l.printf("Extended Capability ID %#x\n", e.id)
	}
}

// equalized holds the bits of a link that finds its levels.
var equalized = []mark{{"EquComplete", 0}, {"EquPhase1", 1}, {"EquPhase2", 2}, {"EquPhase3", 3}, {"LinkEquRequest", 4}}

// errors writes the capability of the reports of errors.
func (l *lister) errors(d *device, c config, more bool) {
	l.printf("Advanced Error Reporting\n")
	if !more || !c.has(4, 0x28) {
		return
	}
	for i, name := range []string{"UESta", "UEMsk", "UESvrt"} {
		v := c.u32(4 + 4*i)
		l.printf("\t\t%s:\t%s\n\t\t\t%s\n\t\t\t%s\n", name,
			marks(v, mark{"DLP", 4}, mark{"SDES", 5}, mark{"TLP", 12}, mark{"FCP", 13}, mark{"CmpltTO", 14}, mark{"CmpltAbrt", 15},
				mark{"UnxCmplt", 16}, mark{"RxOF", 17}, mark{"MalfTLP", 18}),
			marks(v, mark{"ECRC", 19}, mark{"UnsupReq", 20}, mark{"ACSViol", 21}, mark{"UncorrIntErr", 22}, mark{"BlockedTLP", 23},
				mark{"AtomicOpBlocked", 24}, mark{"TLPBlockedErr", 25}),
			marks(v, mark{"PoisonTLPBlocked", 26}, mark{"DMWrReqBlocked", 27}, mark{"IDECheck", 28}, mark{"MisIDETLP", 29},
				mark{"PCRC_CHECK", 30}, mark{"TLPXlatBlocked", 31}))
	}
	for i, name := range []string{"CESta", "CEMsk"} {
		l.printf("\t\t%s:\t%s\n", name, marks(c.u32(0x10+4*i), mark{"RxErr", 0}, mark{"BadTLP", 6}, mark{"BadDLLP", 7}, mark{"Rollover", 8},
			mark{"Timeout", 12}, mark{"AdvNonFatalErr", 13}, mark{"CorrIntErr", 14}, mark{"HeaderOF", 15}))
	}
	v := c.u32(0x18)
	l.printf("\t\tAERCap:\tFirst Error Pointer: %02x, %s\n\t\t\t%s\n", v&0x1f,
		marks(v, mark{"ECRCGenCap", 5}, mark{"ECRCGenEn", 6}, mark{"ECRCChkCap", 7}, mark{"ECRCChkEn", 8}),
		marks(v, mark{"MultHdrRecCap", 9}, mark{"MultHdrRecEn", 10}, mark{"TLPPfxPres", 11}, mark{"HdrLogCap", 12}))
	l.printf("\t\tHeaderLog: %08x %08x %08x %08x\n", c.u32(0x1c), c.u32(0x20), c.u32(0x24), c.u32(0x28))
	if kind := d.expressKind(); kind != expRootPort && kind != expCollector || !c.has(0x2c, 12) {
		return
	}
	l.printf("\t\tRootCmd: %s\n", marks(c.u32(0x2c), mark{"CERptEn", 0}, mark{"NFERptEn", 1}, mark{"FERptEn", 2}))
	v = c.u32(0x30)
	l.printf("\t\tRootSta: %s\n\t\t\t %s IntMsgNum %d\n", marks(v, mark{"CERcvd", 0}, mark{"MultCERcvd", 1}, mark{"UERcvd", 2}, mark{"MultUERcvd", 3}),
		marks(v, mark{"FirstFatal", 4}, mark{"NonFatalMsg", 5}, mark{"FatalMsg", 6}), v>>27)
	v = c.u32(0x34)
	l.printf("\t\tErrorSrc: ERR_COR: %04x ERR_FATAL/NONFATAL: %04x\n", v&0xffff, v>>16)
}

// expressKind returns the kind of the device of PCI Express, or -1.
func (d *device) expressKind() int {
	for c := range d.capabilities() {
		if c.id == capExpress && !c.looped {
			return int(bits(d.conf.u16(c.at+2), 4, 4))
		}
	}
	return -1
}

// unknownMarks returns the bits of v from first on, up to bit 7, that are
// set and have no name.
func unknownMarks(v uint32, first int) string {
	var b strings.Builder
	for i := first; i < 8; i++ {
		if v>>i&1 != 0 {
			fmt.Fprintf(&b, " ??%d+", i)
		}
	}
	return b.String()
}

// channels writes the capability of the virtual channels.
func (l *lister) channels(e capability, c config, more bool) {
	l.printf("Virtual Channel\n")
	if !more || !c.has(4, 12) {
		return
	}
	arbiters := []string{"Fixed", "WRR32", "WRR64", "WRR128"}
	v := c.u32(4)
	last, clock := int(v&7), bits(v, 8, 2)
	l.printf("\t\tCaps:\tLPEVC=%d RefClk=%s PATEntryBits=%d\n", bits(v, 4, 3), pick([]string{"100ns"}, clock, fmt.Sprintf("??%d", clock)), 1<<bits(v, 10, 2))
	v = c.u32(8)
	l.printf("\t\tArb:\t%s%s\n", marks(v, mark{arbiters[0], 0}, mark{arbiters[1], 1}, mark{arbiters[2], 2}, mark{arbiters[3], 3}), unknownMarks(v, 4))
	table := int(v >> 24)
	n := bits(c.u16(12), 1, 3)
	l.printf("\t\tCtrl:\tArbSelect=%s\n\t\tStatus:\tInProgress%c\n", pick(arbiters, n, fmt.Sprintf("??%d", n)), sign(c.u16(14), 0))
	if table != 0 {
		l.printf("\t\tPort Arbitration Table [%03x] <?>\n", e.at+16*table)
	}
	ports := []string{"Fixed", "WRR32", "WRR64", "WRR128", "TWRR128", "WRR256"}
	for i := range last + 1 {
		at := 0x10 + 12*i
		if !c.has(at, 12) {
			return
		}
		v, w, s := c.u32(at), c.u32(at+4), c.u16(at+10)
		l.printf("\t\tVC%d:\tCaps:\tPATOffset=%02x MaxTimeSlots=%d RejSnoopTrans%c\n", i, v>>24, bits(v, 16, 7)+1, sign(v, 15))
		l.printf("\t\t\tArb:\t%s%s\n", marks(v, mark{ports[0], 0}, mark{ports[1], 1}, mark{ports[2], 2}, mark{ports[3], 3}, mark{ports[4], 4}, mark{ports[5], 5}),
			unknownMarks(v, 6))
		n := bits(w, 17, 3)
		l.printf("\t\t\tCtrl:\tEnable%c ID=%d ArbSelect=%s TC/VC=%02x\n", sign(w, 31), bits(w, 24, 3), pick(ports, n, fmt.Sprintf("??%d", n)), w&0xff)
		l.printf("\t\t\tStatus:\t%s\n", marks(s, mark{"NegoPending", 1}, mark{"InProgress", 0}))
		if v>>24 != 0 {
			l.printf("\t\t\tPort Arbitration Table <?>\n")
		}
	}
}

// collector writes which devices report their events to this one.
func (l *lister) collector(e capability, c config, more bool) {
	l.printf("Root Complex Event Collector Endpoint Association\n")
	if !more || !c.has(4, 4) {
		return
	}
	v := c.u32(4)
	l.printf("\t\tRCiEPBitmap: ")
	if v == 0 {
		l.printf("%s[none]\n", text(l.verbosity > 2, "00000000 "))
	} else {
		var list []int
		for i := range 32 {
			if v>>i&1 != 0 {
				list = append(list, i)
			}
		}
		l.printf("RCiEP at Device(s): %s\n", ranges(list))
	}
	if e.version >= 2 && c.has(8, 4) {
		l.printf("\t\tAssociatedBusNumbers: %02x-%02x\n", c.u8(9), c.u8(10))
	}
}

// virtualization writes the capability of a device that shows itself as
// many.
func (l *lister) virtualization(c config, more bool) {
	l.printf("Single Root I/O Virtualization (SR-IOV)\n")
	if !more || !c.has(4, 0x3c) {
		return
	}
	v := c.u32(4)
	l.printf("\t\tIOVCap:\t%s IntMsgNum %d\n", marks(v, mark{"Migration", 0}, mark{"10BitTagReq", 2}), v>>21)
	l.printf("\t\tIOVCtl:\t%s\n", marks(c.u16(8), mark{"Enable", 0}, mark{"Migration", 1}, mark{"Interrupt", 2}, mark{"MSE", 3},
		mark{"ARIHierarchy", 4}, mark{"10BitTagReq", 5}))
	l.printf("\t\tIOVSta:\tMigration%c\n", sign(c.u16(10), 0))
	l.printf("\t\tInitial VFs: %d, Total VFs: %d, Number of VFs: %d, Function Dependency Link: %02x\n",
		c.u16(12), c.u16(14), c.u16(16), c.u8(18))
	l.printf("\t\tVF offset: %d, stride: %d, Device ID: %04x\n", c.u16(0x14), c.u16(0x16), c.u16(0x1a))
	l.printf("\t\tSupported Page Size: %08x, System Page Size: %08x\n", c.u32(0x1c), c.u32(0x20))
	for i := 0; i < 6; i++ {
		reg := c.u32(0x24 + 4*i)
		if reg == 0xffffffff {
			reg = 0
		}
		if reg == 0 {
			continue
		}
		// The reference calls each kind but the first 64-bit.
		kind, width := bits(reg, 1, 2), 32
		if kind != 0 {
			width = 64
		}
		l.printf("\t\tRegion %d: Memory at ", i)
		if kind == 2 {
			i++
			l.printf("%08x", c.u32(0x24+4*i))
		}
		l.printf("%08x (%d-bit, %sprefetchable)\n", reg&^0xf, width, non(reg&8 != 0))
	}
	v = c.u32(0x3c)
	l.printf("\t\tVF Migration: offset: %08x, BIR: %d\n", v&^7, v&7)
}

// barSize returns the size 1MB << n.
func barSize(n uint32) string {
	units := []string{"MB", "GB", "TB", "PB", "EB"}
	if n >= 44 {
		return "<unknown>"
	}
	return strconv.Itoa(1<<(n%10)) + units[n/10]
}

// resizable writes the capability of regions whose size can change.
func (l *lister) resizable(kind string, c config, more bool) {
	l.printf("%s Resizable BAR\n", kind)
	if !more || !c.has(4, 8) {
		return
	}
	count := int(bits(c.u32(8), 5, 3))
	if count < 1 || count > 6 {
		l.printf("\t\t<error in resizable BAR: num_bars=%d is out of specification>\n", count)
		return
	}
	for i := range count {
		at := 4 + 8*i
		if !c.has(at, 8) {
			return
		}
		sizes, control := c.u32(at), c.u32(at+4)
		l.printf("\t\tBAR %d: current size: %s", control&7, barSize(bits(control, 8, 6)))
		if sizes>>4 != 0 || control>>16 != 0 {
			l.printf(", supported:")
			for n := range uint32(28) {
				if sizes>>(n+4)&1 != 0 {
					l.printf(" %s", barSize(n))
				}
			}
			for n := range uint32(16) {
				if control>>(n+16)&1 != 0 {
					l.printf(" %s", barSize(n+28))
				}
			}
		}
		l.printf("\n")
	}
}

// hints writes the capability of the hints about where data goes.
func (l *lister) hints(c config, more bool) {
	l.printf("Transaction Processing Hints\n")
	if !more || !c.has(4, 4) {
		return
	}
	v := c.u32(4)
	for _, m := range []mark{{"Interrupt vector mode", 1}, {"Device specific mode", 2}} {
		if v>>m.bit&1 != 0 {
			l.printf("\t\t%s supported\n", m.name)
		}
	}
	if v&(1<<8) != 0 {
		l.printf("\t\tExtended requester support\n")
	}
	l.printf("\t\t%s\n", []string{
		"No steering table available", "Steering table in TPH capability structure",
		"Steering table in MSI-X table", "Reserved steering table location",
	}[bits(v, 9, 2)])
}

// tolerance returns a latency from its number and its scale.
func tolerance(v uint32) string {
	return strconv.FormatUint(uint64(v&0x3ff)<<(5*bits(v, 10, 3)), 10) + "ns"
}

// secondary writes the capability of a link of the speed 8GT/s.
func (l *lister) secondary(c config, more bool) {
	l.printf("Secondary PCI Express\n")
	if !more || !c.has(4, 8) {
		return
	}
	l.printf("\t\tLnkCtl3: %s\n", marks(c.u32(4), mark{"LnkEquIntrruptEn", 1}, mark{"PerformEqu", 0}))
	v := c.u16(8)
	l.printf("\t\tLaneErrStat: ")
	if v == 0 {
		l.printf("0\n")
		return
	}
	l.printf("LaneErr at lane:")
	for i := range 16 {
		if v>>i&1 != 0 {
			l.printf(" %d", i)
		}
	}
	l.printf("\n")
}

// containment writes the capability of a port that stops errors.
func (l *lister) containment(c config, more bool) {
	l.printf("Downstream Port Containment\n")
	if !more || !c.has(4, 8) {
		return
	}
	v, w, s := c.u16(4), c.u16(6), c.u16(8)
	l.printf("\t\tDpcCap:\tIntMsgNum %d, %s RP PIO Log %d, DL_ActiveErr%c\n", v&0x1f,
		marks(v, mark{"RPExt", 5}, mark{"PoisonedTLP", 6}, mark{"SwTrigger", 7}), bits(v, 8, 4), sign(v, 12))
	l.printf("\t\tDpcCtl:\tTrigger:%d %s\n", w&3,
		marks(w, mark{"Cmpl", 2}, mark{"INT", 3}, mark{"ErrCor", 4}, mark{"PoisonedTLP", 5}, mark{"SwTrigger", 6}, mark{"DL_ActiveErr", 7}))
	l.printf("\t\tDpcSta:\tTrigger%c Reason:%02x %s TriggerExt:%02x RP PIO ErrPtr:%02x\n", sign(s, 0), bits(s, 1, 2),
		marks(s, mark{"INT", 3}, mark{"RPBusy", 4}), bits(s, 5, 2), bits(s, 8, 5))
	l.printf("\t\tSource:\t%04x\n", c.u16(10))
}

// powerOn returns the time that a port needs to turn its power on, from the
// scale and the value of a register.
func powerOn(scale, n uint32) string {
	if scale > 2 {
		return "<error>"
	}
	return fmt.Sprintf("%dus", n*[3]uint32{2, 10, 100}[scale])
}

// substates writes the capability of the states below L1.
func (l *lister) substates(c config, more bool) {
	l.printf("L1 PM Substates\n")
	if !more || !c.has(4, 12) {
		return
	}
	list := []mark{{"PCI-PM_L1.2", 0}, {"PCI-PM_L1.1", 1}, {"ASPM_L1.2", 2}, {"ASPM_L1.1", 3}}
	v, w, x := c.u32(4), c.u32(8), c.u32(12)
	l.printf("\t\tL1SubCap: %s\n", marks(v, append(slices.Clone(list), mark{"L1_PM_Substates", 4})...))
	deep := v&5 != 0
	if deep {
		l.printf("\t\t\t  PortCommonModeRestoreTime=%dus PortTPowerOnTime=%s\n", bits(v, 8, 8), powerOn(bits(v, 16, 2), bits(v, 19, 5)))
	}
	l.printf("\t\tL1SubCtl1: %s\n", marks(w, list...))
	if deep {
		l.printf("\t\t\t   T_CommonMode=%dus", bits(w, 8, 8))
		if v&4 != 0 {
			l.printf(" LTR1.2_Threshold=")
			if scale := bits(w, 29, 3); scale > 5 {
				l.printf("<error>")
			} else {
				l.printf("%s", tolerance(bits(w, 16, 10)|scale<<10))
			}
		}
		l.printf("\n")
	}
	l.printf("\t\tL1SubCtl2:")
	if deep {
		l.printf(" T_PwrOn=%s", powerOn(x&3, bits(x, 3, 5)))
	}
	l.printf("\n")
}

// precision writes the capability of the shared clock.
func (l *lister) precision(c config, more bool) {
	l.printf("Precision Time Measurement\n")
	if !more || !c.has(4, 8) {
		return
	}
	grain := func(n uint32, zero string) string {
		switch n {
		case 0:
			return zero
		case 0xff:
			return "Greater than 254ns"
		}
		return fmt.Sprintf("%dns", n)
	}
	v, w := c.u32(4), c.u32(8)
	l.printf("\t\tPTMCap: %s\n\t\tPTMClockGranularity: %s\n", marks(v, mark{"Requester", 0}, mark{"Responder", 1}, mark{"Root", 2}),
		grain(bits(v, 8, 8), "Unimplemented"))
	l.printf("\t\tPTMControl: %s\n\t\tPTMEffectiveGranularity: %s\n", marks(w, mark{"Enabled", 0}, mark{"RootSelected", 1}),
		grain(bits(w, 8, 8), "Unknown"))
}

// phy32 writes the capability of a link of the speed 32GT/s.
func (l *lister) phy32(c config, more bool) {
	l.printf("Physical Layer 32.0 GT/s\n")
	if !more || !c.has(4, 12) {
		return
	}
	v, w, s := c.u32(4), c.u32(8), c.u32(12)
	mode, behavior := bits(w, 8, 3), bits(s, 6, 2)
	l.printf("\t\tPhy32Cap: %s\n\t\t\t  %s\n", marks(v, mark{"EqualizationBypass", 0}, mark{"NoEqualizationNeeded", 1}),
		marks(v, mark{"ModTsMode0", 8}, mark{"ModTsMode1", 9}, mark{"ModTsMode2", 10}))
	l.printf("\t\tPhy32Ctl: %s\n\t\t\t  Modified TS Usage Mode: %s\n",
		marks(w, mark{"EqualizationBypassDis", 0}, mark{"NoEqualizationNeededDis", 1}),
		pick([]string{"PCI Express", "Training Set Messages", "Alternate Protocol Negotiation"}, mode, fmt.Sprintf("??%d", mode)))
	l.printf("\t\tPhy32Sta: %s\n\t\t\t  Received Enhanced Link Behavior Control: %s\n\t\t\t  %s\n", marks(s, equalized...),
		[]string{"Full Equalization required", "Equalization bypass to highest rate support", "No Equalization Needed", "Modified TS1/TS2 Ordered Sets supported"}[behavior],
		marks(s, mark{"ModTsRecv", 5}, mark{"TxPrecodeOn", 8}, mark{"TxPrecodeReq", 9}, mark{"NoEqualizationNeededRecv", 10}))
}

// objects writes the capability of the exchange of data objects.
func (l *lister) objects(c config, more bool) {
	l.printf("Data Object Exchange\n")
	if !more || !c.has(4, 12) {
		return
	}
	v := c.u32(4)
	l.printf("\t\tDOECap: IntSup%c\n", sign(v, 0))
	if v&1 != 0 {
		l.printf("\t\t\tIntMsgNum %d\n", bits(v, 1, 11))
	}
	l.printf("\t\tDOECtl: IntEn%c\n\t\tDOESta: %s\n", sign(c.u32(8), 1), marks(c.u32(12), mark{"Busy", 0}, mark{"IntSta", 1}, mark{"Error", 2}, mark{"ObjectReady", 31}))
}
