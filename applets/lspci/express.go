package lspci

import (
	"fmt"
	"strconv"
	"strings"
)

// This file writes the capability of PCI Express. The registers and their
// bits come from the base specification of PCI Express.

// The kinds of a device of PCI Express.
const (
	expEndpoint = iota
	expLegacy
	_
	_
	expRootPort
	expUpstream
	expDownstream
	expToPCI
	expFromPCI
	expIntegrated
	expCollector
)

// expressNames holds the names of the kinds.
var expressNames = []string{
	expEndpoint: "Endpoint", expLegacy: "Legacy Endpoint",
	expRootPort: "Root Port", expUpstream: "Upstream Port", expDownstream: "Downstream Port",
	expToPCI: "PCI-Express to PCI/PCI-X Bridge", expFromPCI: "PCI/PCI-X to PCI-Express Bridge",
	expIntegrated: "Root Complex Integrated Endpoint", expCollector: "Root Complex Event Collector",
}

// The latencies that a device accepts when its link leaves a state of low
// power.
var (
	latencyL0s = []string{"<64ns", "<128ns", "<256ns", "<512ns", "<1us", "<2us", "<4us", "unlimited"}
	latencyL1  = []string{"<1us", "<2us", "<4us", "<8us", "<16us", "<32us", "<64us", "unlimited"}
)

// linkSpeeds holds the speeds of a link by their number.
var linkSpeeds = []string{1: "2.5GT/s", 2: "5GT/s", 3: "8GT/s", 4: "16GT/s", 5: "32GT/s", 6: "64GT/s", 8: "128GT/s"}

// express writes the capability c.
func (l *lister) express(d *device, c config, more bool) {
	v := c.u16(2)
	version, kind := v&0xf, bits(v, 4, 4)
	slot := v&(1<<8) != 0
	l.printf("Express ")
	if more {
		l.printf("(v%d) ", version)
	}
	l.printf("%s", pick(expressNames, kind, fmt.Sprintf("Unknown type %d", kind)))
	// These kinds are the upper end of a link, and can have a slot.
	hasSlot := leadsDown(kind)
	if hasSlot {
		l.printf(" (Slot%c)", sign(v, 8))
	}
	l.printf(", IntMsgNum %d", bits(v, 9, 5))
	if v&(1<<15) != 0 {
		l.printf(", FLIT Mode Supported")
	}
	l.printf("\n")
	if !more || !c.has(0, 16) {
		return
	}
	l.expressDevice(c, kind)
	if kind != expIntegrated && kind != expCollector && c.has(0x0c, 8) {
		l.expressLink(c, kind)
	}
	if slot && hasSlot && c.has(0x14, 8) {
		l.expressSlot(c)
	}
	if (kind == expRootPort || kind == expCollector) && c.has(0x1c, 8) {
		l.expressRoot(c)
	}
	if version < 2 || !c.has(0x24, 16) {
		return
	}
	l.expressDevice2(d, c, kind)
	if kind != expIntegrated && kind != expCollector {
		l.expressLink2(d, c, kind)
	}
}

// leadsDown reports whether a port of this kind is the upper end of a link.
func leadsDown(kind uint32) bool {
	return kind == expRootPort || kind == expDownstream || kind == expFromPCI
}

// expressDevice writes the registers of the device.
func (l *lister) expressDevice(c config, kind uint32) {
	v := c.u32(4)
	l.printf("\t\tDevCap:\tMaxPayload %d bytes, PhantFunc %d", 128<<bits(v, 0, 3), 1<<bits(v, 3, 2)-1)
	endpoint := kind == expEndpoint || kind == expLegacy
	if endpoint {
		l.printf(", Latency L0s %s, L1 %s", latencyL0s[bits(v, 6, 3)], latencyL1[bits(v, 9, 3)])
	}
	l.printf("\n\t\t\tExtTag%c", sign(v, 5))
	if endpoint || kind == expUpstream || kind == expToPCI {
		l.printf(" %s", marks(v, mark{"AttnBtn", 12}, mark{"AttnInd", 13}, mark{"PwrInd", 14}))
	}
	l.printf(" RBE%c", sign(v, 15))
	if endpoint || kind == expIntegrated {
		l.printf(" FLReset%c", sign(v, 28))
	}
	if kind == expEndpoint || kind == expUpstream || kind == expToPCI {
		l.printf(" SlotPowerLimit %s", powerLimit(bits(v, 18, 8), bits(v, 26, 2)))
	}
	l.printf(" TEE-IO%c\n", sign(v, 30))

	w := c.u16(8)
	errs := []mark{{"CorrErr", 0}, {"NonFatalErr", 1}, {"FatalErr", 2}, {"UnsupReq", 3}}
	l.printf("\t\tDevCtl:\t%s\n\t\t\t%s", marks(w, errs...),
		marks(w, mark{"RlxdOrd", 4}, mark{"ExtTag", 8}, mark{"PhantFunc", 9}, mark{"AuxPwr", 10}, mark{"NoSnoop", 11}))
	if kind == expToPCI {
		l.printf(" BrConfRtry%c", sign(w, 15))
	}
	if (endpoint || kind == expIntegrated) && v&(1<<28) != 0 {
		l.printf(" FLReset%c", sign(w, 15))
	}
	l.printf("\n\t\t\tMaxPayload %d bytes, MaxReadReq %d bytes\n", 128<<bits(w, 5, 3), 128<<bits(w, 12, 3))
	l.printf("\t\tDevSta:\t%s\n", marks(c.u16(10), append(errs, mark{"AuxPwr", 4}, mark{"TransPend", 5})...))
}

// powerLimit returns the power that a slot gives, from its number and its
// scale. Above 239, a number of the first scale has a meaning of its own.
func powerLimit(n, scale uint32) string {
	if scale == 0 && n >= 0xf0 {
		if n > 0xfe {
			return ">600W"
		}
		return strconv.Itoa(250+25*int(n-0xf0)) + "W"
	}
	w := float64(n) / float64([4]int{1, 10, 100, 1000}[scale])
	return strconv.FormatFloat(w, 'g', 6, 64) + "W"
}

// readBoundary tells for which kinds the link has the size of a read
// completion.
func readBoundary(kind uint32) bool {
	return kind == expRootPort || kind == expEndpoint || kind == expLegacy || kind == expToPCI
}

// powerStates returns the states of low power in the two bits v.
func powerStates(v uint32) string {
	return [4]string{"", "L0s", "L1", "L0s L1"}[v&3]
}

// expressLink writes the registers of the link.
func (l *lister) expressLink(c config, kind uint32) {
	v := c.u32(0x0c)
	speed, width, aspm := v&0xf, bits(v, 4, 6), bits(v, 10, 2)
	l.printf("\t\tLnkCap:\tPort #%d, Speed %s, Width x%d, ASPM ", v>>24, pick(linkSpeeds, speed, "unknown"), width)
	if aspm == 0 {
		l.printf("not supported")
	} else {
		l.printf("%s, Exit Latency ", powerStates(aspm))
		if aspm&1 != 0 {
			l.printf("L0s %s", latencyL0s[bits(v, 12, 3)])
		}
		if aspm&2 != 0 {
			l.printf("%sL1 %s", text(aspm&1 != 0, ", "), latencyL1[bits(v, 15, 3)])
		}
	}
	l.printf("\n\t\t\t%s\n", marks(v, mark{"ClockPM", 18}, mark{"Surprise", 19}, mark{"LLActRep", 20}, mark{"BwNot", 21}, mark{"ASPMOptComp", 22}))

	w := c.u16(0x10)
	l.printf("\t\tLnkCtl:\tASPM ")
	if w&3 == 0 {
		l.printf("Disabled;")
	} else {
		l.printf("%s Enabled;", powerStates(w))
	}
	if readBoundary(kind) {
		l.printf(" RCB %d bytes,", 64<<bits(w, 3, 1))
	}
	l.printf(" %s\n\t\t\t%s\n", marks(w, mark{"LnkDisable", 4}, mark{"CommClk", 6}),
		marks(w, mark{"ExtSynch", 7}, mark{"ClockPM", 8}, mark{"AutWidDis", 9}, mark{"BWInt", 10}, mark{"AutBWInt", 11}, mark{"FltModeDis", 13}))

	w = c.u16(0x12)
	nowSpeed, nowWidth := w&0xf, bits(w, 4, 6)
	l.printf("\t\tLnkSta:\tSpeed %s%s, Width x%d%s\n\t\t\t%s\n",
		pick(linkSpeeds, nowSpeed, "unknown"), graded(nowSpeed, speed, kind), nowWidth, graded(nowWidth, width, kind),
		marks(w, mark{"TrErr", 10}, mark{"Train", 11}, mark{"SlotClk", 12}, mark{"DLActive", 13}, mark{"BWMgmt", 14}, mark{"ABWMgmt", 15}))
}

// graded tells how the value now compares with the most that a link can do. A
// port with nothing behind it is always below that, so only the lower end of a
// link says so.
func graded(now, most, kind uint32) string {
	switch {
	case now < most && leadsDown(kind):
		return ""
	case now < most:
		return " (downgraded)"
	case now > most:
		return " (overdriven)"
	}
	return ""
}

// indicators holds the states of a light on a slot.
var indicators = []string{"Unknown", "On", "Blink", "Off"}

// expressSlot writes the registers of the slot.
func (l *lister) expressSlot(c config) {
	v := c.u32(0x14)
	l.printf("\t\tSltCap:\t%s\n\t\t\tSlot #%d, PowerLimit %s; %s\n",
		marks(v, mark{"AttnBtn", 0}, mark{"PwrCtrl", 1}, mark{"MRL", 2}, mark{"AttnInd", 3}, mark{"PwrInd", 4}, mark{"HotPlug", 6}, mark{"Surprise", 5}),
		v>>19, powerLimit(bits(v, 7, 8), bits(v, 15, 2)), marks(v, mark{"Interlock", 17}, mark{"NoCompl", 18}))
	w := c.u16(0x18)
	l.printf("\t\tSltCtl:\tEnable: %s\n\t\t\tControl: AttnInd %s, PwrInd %s, %s\n",
		marks(w, mark{"AttnBtn", 0}, mark{"PwrFlt", 1}, mark{"MRL", 2}, mark{"PresDet", 3}, mark{"CmdCplt", 4}, mark{"HPIrq", 5}, mark{"LinkChg", 12}),
		indicators[bits(w, 6, 2)], indicators[bits(w, 8, 2)], marks(w, mark{"Power", 10}, mark{"Interlock", 11}))
	w = c.u16(0x1a)
	l.printf("\t\tSltSta:\tStatus: %s\n\t\t\tChanged: %s\n",
		marks(w, mark{"AttnBtn", 0}, mark{"PowerFlt", 1}, mark{"MRL", 5}, mark{"CmdCplt", 4}, mark{"PresDet", 6}, mark{"Interlock", 7}),
		marks(w, mark{"MRL", 2}, mark{"PresDet", 3}, mark{"LinkState", 8}))
}

// expressRoot writes the registers of a root port.
func (l *lister) expressRoot(c config) {
	l.printf("\t\tRootCap: CRSVisible%c\n", sign(c.u16(0x1e), 0))
	l.printf("\t\tRootCtl: %s\n", marks(c.u16(0x1c), mark{"ErrCorrectable", 0}, mark{"ErrNon-Fatal", 1}, mark{"ErrFatal", 2},
		mark{"PMEIntEna", 3}, mark{"CRSVisible", 4}))
	v := c.u32(0x20)
	l.printf("\t\tRootSta: PME ReqID %04x, %s\n", v&0xffff, marks(v, mark{"PMEStatus", 16}, mark{"PMEPending", 17}))
}

// The tables of the second registers. An entry that is not there has no
// meaning in the specification.
var (
	timeoutRanges = []string{
		0: "Not Supported", 1: "Range A", 2: "Range B", 3: "Range AB", 6: "Range BC", 7: "Range ABC", 14: "Range BCD", 15: "Range ABCD",
	}
	timeoutValues = []string{
		0: "50us to 50ms", 1: "50us to 100us", 2: "1ms to 10ms", 5: "16ms to 55ms", 6: "65ms to 210ms",
		9: "260ms to 900ms", 10: "1s to 3.5s", 13: "4s to 13s", 14: "17s to 64s",
	}
	obffSupport    = []string{"Not Supported", "Via message", "Via WAKE#", "Via message/WAKE#"}
	obffStates     = []string{"Disabled", "Via message A", "Via message B", "Via WAKE#"}
	powerReduction = []string{"Not Supported", "Dev Specific", "Form Factor Dev Specific", "Reserved"}
	lightweight    = []string{"Not Supported", "64byte cachelines", "128byte cachelines", "Reserved"}
	margins        = []string{
		"Normal Operating Range", "800-1200mV(full-swing)/400-700mV(half-swing)",
		"200-400mV(full-swing)/100-200mV(half-swing)", "200-400mV(full-swing)/100-200mV(half-swing)",
		"200-400mV(full-swing)/100-200mV(half-swing)", "200-400mV(full-swing)/100-200mV(half-swing)",
	}
	presets = []string{
		"-6dB de-emphasis, 0dB preshoot", "-3.5dB de-emphasis, 0dB preshoot", "-4.4dB de-emphasis, 0dB preshoot",
		"-2.5dB de-emphasis, 0dB preshoot", "0dB de-emphasis, 0dB preshoot", "0dB de-emphasis, 1.9dB preshoot",
		"0dB de-emphasis, 2.5dB preshoot", "-6.0dB de-emphasis, 3.5dB preshoot", "-3.5dB de-emphasis, 3.5dB preshoot",
		"0dB de-emphasis, 3.5dB preshoot",
	}
	crosslinks      = []string{"unsupported", "Upstream Port", "Downstream Port", "incomplete"}
	downstreamPeers = []string{
		0: "Link Down - Not Determined", 1: "Link Down - Not Present", 2: "Link Down - Present",
		4: "Link Up - Present", 5: "Link Up - Present and DRS Received",
	}
)

// expressDevice2 writes the second registers of the device.
func (l *lister) expressDevice2(d *device, c config, kind uint32) {
	v := c.u32(0x24)
	root, downstream := kind == expRootPort, kind == expDownstream
	l.printf("\t\tDevCap2: Completion Timeout: %s, %s\n", pick(timeoutRanges, v&0xf, "Unknown"),
		marks(v, mark{"TimeoutDis", 4}, mark{"NROPrPrP", 10}, mark{"LTR", 11}))
	l.printf("\t\t\t %s OBFF %s, %s", marks(v, mark{"10BitTagComp", 16}, mark{"10BitTagReq", 17}), obffSupport[bits(v, 18, 2)],
		marks(v, mark{"ExtFmt", 20}, mark{"EETLPPrefix", 21}))
	if v&(1<<21) != 0 {
		n := bits(v, 22, 2)
		if n == 0 {
			n = 4
		}
		l.printf(", MaxEETLPPrefixes %d", n)
	}
	l.printf("\n\t\t\t EmergencyPowerReduction %s, EmergencyPowerReductionInit%c\n", powerReduction[bits(v, 24, 2)], sign(v, 26))
	l.printf("\t\t\t FRS%c", sign(v, 31))
	if root {
		l.printf(" LN System CLS %s,", lightweight[bits(v, 14, 2)])
	}
	if root || kind == expEndpoint {
		l.printf(" ")
		// The value 2 of this field has no meaning.
		if tph := bits(v, 12, 2); tph != 2 {
			l.printf("TPHComp%c ExtTPHComp%c", sign(tph, 0), sign(tph, 1))
		}
	}
	if root || downstream {
		l.printf(" ARIFwd%c", sign(v, 5))
	}
	l.printf("\n")
	ops := make([]string, 0, 2)
	if root || downstream || kind == expUpstream {
		ops = append(ops, marks(v, mark{"Routing", 6}))
	}
	if root || l.hasMemory(d) {
		// The operations need a region of memory to work on.
		ops = append(ops, marks(v, mark{"32bit", 7}, mark{"64bit", 8}, mark{"128bitCAS", 9}))
	}
	if len(ops) > 0 {
		l.printf("\t\t\t AtomicOpsCap: %s\n", strings.Join(ops, " "))
	}

	w := c.u16(0x28)
	l.printf("\t\tDevCtl2: Completion Timeout: %s, TimeoutDis%c", pick(timeoutValues, w&0xf, "Unknown"), sign(w, 4))
	if root || downstream {
		l.printf(" ARIFwd%c", sign(w, 5))
	}
	l.printf("\n")
	var atomic []mark
	if root || kind == expEndpoint || kind == expIntegrated || kind == expLegacy {
		atomic = append(atomic, mark{"ReqEn", 6})
	}
	if root || downstream || kind == expUpstream {
		atomic = append(atomic, mark{"EgressBlck", 7})
	}
	if len(atomic) > 0 {
		l.printf("\t\t\t AtomicOpsCtl: %s\n", marks(w, atomic...))
	}
	l.printf("\t\t\t %s\n\t\t\t 10BitTagReq%c OBFF %s, EETLPPrefixBlk%c\n",
		marks(w, mark{"IDOReq", 8}, mark{"IDOCompl", 9}, mark{"LTR", 10}, mark{"EmergencyPowerReductionReq", 11}),
		sign(w, 12), obffStates[bits(w, 13, 2)], sign(w, 15))
}

// expressLink2 writes the second registers of the link.
func (l *lister) expressLink2(d *device, c config, kind uint32) {
	most := c.u32(0x2c)
	// Only the first function of an endpoint speaks for the link.
	if kind != expEndpoint && kind != expLegacy || d.addr.dev == 0 && d.addr.fn == 0 {
		if most != 0 {
			l.printf("\t\tLnkCap2: Supported Link Speeds: %s, %s\n", speedRange(bits(most, 1, 7)),
				marks(most, mark{"Crosslink", 8}, mark{"Retimer", 23}, mark{"2Retimers", 24}, mark{"DRS", 31}))
		}
		l.linkControl2(c.u16(0x30), kind)
	}

	w := c.u16(0x32)
	l.printf("\t\tLnkSta2: Current De-emphasis Level: %s, %s\n\t\t\t %s\n\t\t\t %s CrosslinkRes: %s, FltMode%c", deemphasis(w),
		marks(w, mark{"EqualizationComplete", 1}, mark{"EqualizationPhase1", 2}),
		marks(w, mark{"EqualizationPhase2", 3}, mark{"EqualizationPhase3", 4}, mark{"LinkEqualizationRequest", 5}),
		marks(w, mark{"Retimer", 6}, mark{"2Retimers", 7}), crosslinks[bits(w, 8, 2)], sign(w, 10))
	if leadsDown(kind) && most&(1<<31) != 0 {
		l.printf(", DRS%c\n\t\t\t DownstreamComp: %s", sign(w, 15), pick(downstreamPeers, bits(w, 12, 3), "Reserved"))
	}
	l.printf("\n")
}

// linkControl2 writes the second register w that controls the link.
func (l *lister) linkControl2(w, kind uint32) {
	speed := w & 0xf
	if speed == 0 {
		speed = 1
	}
	l.printf("\t\tLnkCtl2: Target Link Speed: %s, %s", pick(linkSpeeds, speed, "Unknown"), marks(w, mark{"EnterCompliance", 4}, mark{"SpeedDis", 5}))
	if kind == expDownstream {
		l.printf(", Selectable De-emphasis: %s", deemphasis(w>>6))
	}
	l.printf("\n\t\t\t Transmit Margin: %s, %s\n", pick(margins, bits(w, 7, 3), "Unknown"),
		marks(w, mark{"EnterModifiedCompliance", 10}, mark{"ComplianceSOS", 11}))
	l.printf("\t\t\t Compliance Preset/De-emphasis: %s\n", pick(presets, bits(w, 12, 4), "Unknown"))
}

// deemphasis returns the level that the low bit of v chooses.
func deemphasis(v uint32) string {
	if v&1 != 0 {
		return "-3.5dB"
	}
	return "-6dB"
}

// speedRange returns the speeds in the bits of v, which start at 2.5GT/s. A
// link has each speed below its highest.
func speedRange(v uint32) string {
	if v == 0 {
		return "Unknown"
	}
	speeds := []string{"2.5GT/s", "5GT/s", "8GT/s", "16GT/s", "32GT/s", "64GT/s", "128GT/s"}
	top := 0
	for i := range speeds {
		if v>>i&1 != 0 {
			top = i
		}
	}
	if top == 0 {
		return speeds[0]
	}
	return "2.5-" + speeds[top]
}
