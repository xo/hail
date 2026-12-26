package lspci

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// This file writes the text of -v for the header of a device. The fields and
// their places come from the specifications of PCI, of the bridge from PCI to
// PCI and of CardBus.

// The kinds of a header.
const (
	headerNormal = iota
	headerBridge
	headerCardbus
)

// The bits of the register of the command and of that of the status.
const (
	commandIO       = 1 << 0
	commandMemory   = 1 << 1
	commandMaster   = 1 << 2
	commandNoINTx   = 1 << 10
	statusCapList   = 1 << 4
	classBridgePCI  = 0x0604
	classCardbus    = 0x0607
	classMostBridge = 0x06
)

// mark is the name of a bit of a register.
type mark struct {
	name string
	bit  int
}

// marks returns the names of the bits, each with + for a bit of v that is set
// and - for one that is not.
func marks(v uint32, list ...mark) string {
	var b strings.Builder
	for i, m := range list {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(m.name)
		b.WriteByte(sign(v, m.bit))
	}
	return b.String()
}

// sign returns + when the bit at the place bit of v is set, and - when not.
func sign(v uint32, bit int) byte {
	if v>>bit&1 != 0 {
		return '+'
	}
	return '-'
}

// pick returns the entry i of list, or other when there is none.
func pick(list []string, i uint32, other string) string {
	if int64(i) < int64(len(list)) && list[i] != "" {
		return list[i]
	}
	return other
}

// verbose writes the details of the device d.
func (l *lister) verbose(d *device) {
	kind := d.conf.headerType()
	class := d.class
	l.card(d)
	if d.numbers {
		l.printf("\tThe system does not give the configuration space.\n")
		return
	}
	switch {
	case kind > headerCardbus:
		l.printf("\t!!! Unknown header type %02x\n", kind)
		return
	case kind == headerNormal && class == classBridgePCI,
		kind == headerBridge && class>>8 != classMostBridge,
		kind == headerCardbus && class>>8 != classMostBridge:
		l.printf("\t!!! Invalid class %04x for header type %02x\n", class, kind)
	}
	if d.slot != "" {
		l.printf("\tPhysical Slot: %s\n", d.slot)
	}
	if l.verbosity > 1 {
		l.longState(d)
	} else {
		l.shortState(d)
	}
	if d.conf.u8(regBIST)&0x80 != 0 {
		if d.conf.u8(regBIST)&0x40 != 0 {
			l.printf("\tBIST is running\n")
		} else {
			l.printf("\tBIST result: %02x\n", d.conf.u8(regBIST)&0x0f)
		}
	}
	switch kind {
	case headerNormal:
		l.regions(d, 6)
		l.rom(d, 0x30)
		l.capabilities(d)
	case headerBridge:
		l.regions(d, 2)
		l.bridge(d)
		l.capabilities(d)
	case headerCardbus:
		l.regions(d, 1)
		l.cardbus(d)
		l.capabilities(d)
	}
}

// card writes the name that the firmware gives to the device, and the maker
// of the card.
func (l *lister) card(d *device) {
	if d.label != "" {
		l.printf("\tDeviceName: %s\n", d.label)
	}
	if v, dev, ok := d.subsystem(); ok {
		l.printf("\tSubsystem: %s\n", l.ids.subsystemPair(d, v, dev))
	}
}

// devselNames holds how fast a device answers.
var devselNames = []string{"fast", "medium", "slow", "??"}

// longState writes the state of the device for -vv.
func (l *lister) longState(d *device) {
	cmd, status := d.conf.u16(regCommand), d.conf.u16(regStatus)
	l.printf("\tControl: %s\n", marks(cmd,
		mark{"I/O", 0}, mark{"Mem", 1}, mark{"BusMaster", 2}, mark{"SpecCycle", 3}, mark{"MemWINV", 4},
		mark{"VGASnoop", 5}, mark{"ParErr", 6}, mark{"Stepping", 7}, mark{"SERR", 8}, mark{"FastB2B", 9}, mark{"DisINTx", 10}))
	l.printf("\tStatus: %s DEVSEL=%s %s\n", marks(status,
		mark{"Cap", 4}, mark{"66MHz", 5}, mark{"UDF", 6}, mark{"FastB2B", 7}, mark{"ParErr", 8}),
		devselNames[bits(status, 9, 2)], marks(status,
			mark{">TAbort", 11}, mark{"<TAbort", 12}, mark{"<MAbort", 13}, mark{">SERR", 14}, mark{"<PERR", 15}, mark{"INTx", 3}))
	if cmd&commandMaster != 0 {
		l.printf("\tLatency: %d", d.conf.u8(regLatency))
		if d.conf.headerType() == headerNormal {
			// The device counts these times in units of 250 ns.
			var times []string
			if n := d.conf.u8(0x3e); n != 0 {
				times = append(times, fmt.Sprintf("%dns min", n*250))
			}
			if n := d.conf.u8(0x3f); n != 0 {
				times = append(times, fmt.Sprintf("%dns max", n*250))
			}
			if len(times) > 0 {
				l.printf(" (%s)", strings.Join(times, ", "))
			}
		}
		if n := d.conf.u8(regCacheLine); n != 0 {
			l.printf(", Cache Line Size: %d bytes", n*4)
		}
		l.printf("\n")
	}
	if s := l.interrupts(d, cmd); s != "" {
		l.printf("\tInterrupts: %s\n", s)
	}
	if d.numa >= 0 {
		l.printf("\tNUMA node: %d\n", d.numa)
	}
	if d.iommu != "" {
		l.printf("\tIOMMU group: %s\n", d.iommu)
	}
}

// interrupts describes how the device interrupts the processor.
func (l *lister) interrupts(d *device, cmd uint32) string {
	var parts []string
	pin, irq := d.conf.u8(regIRQPin), l.irq(d)
	switch {
	case cmd&commandNoINTx != 0:
		if pin != 0 {
			parts = append(parts, pinName(pin)+" disabled")
		}
	case pin != 0 || irq != 0:
		s := pinName(pin)
		if irq != 0 {
			s += " routed to IRQ " + strconv.Itoa(irq)
		}
		parts = append(parts, s)
	}
	if len(d.msi) > 0 {
		parts = append(parts, "MSI(X) routed to IRQ "+ranges(d.msi))
	}
	return strings.Join(parts, ", ")
}

// pinName returns the name of the pin pin of an interrupt. The first pin is
// A. pciutils 3.15.0 writes B for it, which is a fault of that release.
func pinName(pin uint32) string {
	switch {
	case pin == 0:
		return "unknown pin"
	case pin <= 4:
		return "pin " + string(rune('A'+pin-1))
	}
	return fmt.Sprintf("pin #%d", pin)
}

// ranges writes numbers in order, with a hyphen between the ends of a run.
func ranges(list []int) string {
	list = slices.Compact(slices.Sorted(slices.Values(list)))
	var b strings.Builder
	for i := 0; i < len(list); {
		j := i
		for j+1 < len(list) && list[j+1] == list[j]+1 {
			j++
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Itoa(list[i]))
		if j > i {
			b.WriteString("-" + strconv.Itoa(list[j]))
		}
		i = j + 1
	}
	return b.String()
}

// irq returns the interrupt of the device, as the kernel or the bus sees it.
func (l *lister) irq(d *device) int {
	if l.busView || !d.known {
		return int(d.conf.u8(regIRQLine))
	}
	return d.irq
}

// shortState writes the state of the device for -v.
func (l *lister) shortState(d *device) {
	cmd, status := d.conf.u16(regCommand), d.conf.u16(regStatus)
	var list []string
	add := func(on bool, name string) {
		if on {
			list = append(list, name)
		}
	}
	add(cmd&commandMaster != 0, "bus master")
	add(cmd&(1<<5) != 0, "VGA palette snoop")
	add(cmd&(1<<7) != 0, "stepping")
	add(cmd&(1<<9) != 0, "fast Back2Back")
	add(status&(1<<5) != 0, "66MHz")
	add(status&(1<<6) != 0, "user-definable features")
	add(true, devselNames[bits(status, 9, 2)]+" devsel")
	add(cmd&commandMaster != 0, fmt.Sprintf("latency %d", d.conf.u8(regLatency)))
	irq := l.irq(d)
	add(irq != 0, "IRQ "+strconv.Itoa(irq))
	add(d.numa >= 0, "NUMA node "+strconv.Itoa(d.numa))
	add(d.iommu != "", "IOMMU group "+d.iommu)
	l.printf("\tFlags: %s\n", strings.Join(list, ", "))
}

// size returns the text of the size n, as in " [size=4K]".
func size(n uint64) string {
	if n == 0 {
		return ""
	}
	units := []string{"", "K", "M", "G", "T"}
	i := 0
	for n%1024 == 0 && i < len(units)-1 {
		n /= 1024
		i++
	}
	return fmt.Sprintf(" [size=%d%s]", n, units[i])
}

// The flags of a resource that tell its kind, as include/linux/ioport.h of
// Linux names them.
const (
	flagIO       = 0x100
	flagPrefetch = 0x2000
	flagMem64    = 0x100000
)

// bar is a region of a device.
type bar struct {
	index int
	// reg is the register, or one that says what the kernel says.
	reg uint32
	// addr is the address, and length the size when the kernel gave it.
	addr, length uint64
	// virtual tells that only the kernel knows the region, and ignored that
	// the kernel gave the region no address.
	virtual, ignored bool
}

// regions writes the first n regions of the device.
func (l *lister) regions(d *device, n int) {
	cmd := d.conf.u16(regCommand)
	for i := 0; i < n; i++ {
		reg := d.conf.u32(regBAR + 4*i)
		if !l.busView && d.hasRegions {
			if r := d.bars[i]; r.start != 0 || r.size != 0 {
				l.region(bar{
					index: i, reg: r.register(), addr: r.start, length: r.size,
					virtual: reg == 0, ignored: reg != 0 && reg != 0xffffffff,
				}, cmd)
			}
			continue
		}
		if reg == 0 || reg == 0xffffffff {
			continue
		}
		b := bar{index: i, reg: reg}
		switch {
		case reg&1 != 0:
			b.addr = uint64(reg &^ 3)
		case reg&6 != 4:
			b.addr = uint64(reg &^ 0xf)
		case i+1 < n:
			// The next register holds the high half of the address.
			i++
			b.addr = uint64(d.conf.u32(regBAR+4*i))<<32 | uint64(reg&^0xf)
		default:
			l.warnf("pcilib: %04x:%s: Invalid 64-bit address seen for BAR %d.", d.addr.domain, d.addr, i)
		}
		l.region(b, cmd)
	}
}

// hasMemory reports whether one of the regions of the device is memory.
func (l *lister) hasMemory(d *device) bool {
	n := 6
	if d.conf.headerType() == headerBridge {
		n = 2
	}
	for i := range n {
		v := uint64(d.conf.u32(regBAR + 4*i))
		if !l.busView && d.hasRegions {
			v = d.bars[i].start | uint64(d.bars[i].register())
		}
		if v != 0 && v&1 == 0 {
			return true
		}
	}
	return false
}

// register returns the low bits of a register that the flags of r stand for.
func (r resource) register() uint32 {
	var reg uint32
	if r.flags&flagIO != 0 {
		return 1
	}
	if r.flags&flagMem64 != 0 {
		reg |= 4
	}
	if r.flags&flagPrefetch != 0 {
		reg |= 8
	}
	return reg
}

// region writes the region b. cmd is the register of the command.
func (l *lister) region(b bar, cmd uint32) {
	l.printf("\t")
	if l.verbosity > 1 {
		l.printf("Region %d: ", b.index)
	}
	ports := b.reg&1 != 0
	if ports {
		l.printf("I/O ports at ")
	} else {
		l.printf("Memory at ")
	}
	switch {
	case b.addr != 0 && ports, ports && cmd&commandIO != 0:
		l.printf("%04x", b.addr)
	case b.addr != 0:
		l.printf("%08x", b.addr)
	case b.ignored:
		l.printf("<ignored>")
	default:
		l.printf("<unassigned>")
	}
	switch {
	case ports:
		l.printf("%s", text(cmd&commandIO == 0, " [disabled]"))
	default:
		l.printf(" (%s, %sprefetchable)", memoryKind(b.reg), non(b.reg&8 != 0))
		if b.virtual {
			l.printf(" [virtual]")
		} else if cmd&commandMemory == 0 {
			l.printf(" [disabled]")
		}
	}
	l.printf("%s\n", size(b.length))
}

// memoryKind returns where a region of memory can lie, from the bits 1 and 2
// of its register.
func memoryKind(reg uint32) string {
	return []string{"32-bit", "low-1M", "64-bit", "type 3"}[bits(reg, 1, 2)]
}

// non returns "non-" when ok is false.
func non(ok bool) string {
	if ok {
		return ""
	}
	return "non-"
}

// romMask holds the bits of the address in the register of the expansion ROM.
const romMask = 0xfffff800

// rom writes the expansion ROM of the device, whose register is at.
func (l *lister) rom(d *device, at int) {
	reg := d.conf.u32(at)
	addr, length := uint64(reg), uint64(0)
	if reg == 0xffffffff {
		addr = 0
	}
	if !l.busView && d.hasROM {
		addr, length = d.rom.start, d.rom.size
	}
	if addr == 0 && reg == 0 && length == 0 {
		return
	}
	virtual := addr != 0 && reg&romMask == 0 && d.hasROM && !l.busView
	l.printf("\tExpansion ROM at ")
	switch {
	case addr&^0x7ff != 0:
		l.printf("%08x", addr&^0x7ff)
	case reg&romMask != 0:
		l.printf("<ignored>")
	default:
		l.printf("<unassigned>")
	}
	if virtual {
		l.printf(" [virtual]")
	}
	if virtual || reg&1 == 0 {
		l.printf(" [disabled]")
	} else if d.conf.u16(regCommand)&commandMemory == 0 {
		l.printf(" [disabled by cmd]")
	}
	l.printf("%s\n", size(length))
}

// window is what a bridge passes on to the bus behind it.
type window struct {
	// name starts the line, and unknown is the name in the message about
	// types that do not fit.
	name, unknown string
	base, limit   uint64
	wide          bool
	// types holds the types of the base and of the limit, which must agree.
	types [2]uint32
	// digits holds the number of digits of an address, for a narrow and for a
	// wide window, and kinds their names.
	digits [2]int
	kinds  [2]string
	// optional tells that a bridge can lack this window. Its registers then
	// hold only zeros.
	optional bool
}

// bridge writes what the header of a bridge from PCI to PCI holds.
func (l *lister) bridge(d *device) {
	c := d.conf
	l.printf("\tBus: primary=%02x, secondary=%02x, subordinate=%02x, sec-latency=%d\n",
		c.u8(0x18), c.u8(0x19), c.u8(0x1a), c.u8(0x1b))
	io, limit := c.u8(0x1c), c.u8(0x1d)
	w := window{
		name: "I/O", unknown: "I/O", types: [2]uint32{io & 0xf, limit & 0xf},
		base: uint64(io&0xf0) << 8, limit: uint64(limit&0xf0)<<8 | 0xfff,
		digits: [2]int{4, 8}, kinds: [2]string{"16-bit", "32-bit"}, optional: true,
	}
	w.wide = w.types[0] == 1
	if w.wide {
		w.base |= uint64(c.u16(0x30)) << 16
		w.limit |= uint64(c.u16(0x32)) << 16
	}
	// The message shows the whole registers.
	l.window(d, 0, w, io, limit)

	mem, limit := c.u16(0x20), c.u16(0x22)
	l.window(d, 1, window{
		name: "Memory", unknown: "memory", types: [2]uint32{mem & 0xf, limit & 0xf},
		base: uint64(mem&0xfff0) << 16, limit: uint64(limit&0xfff0)<<16 | 0xfffff,
		digits: [2]int{8, 8}, kinds: [2]string{"32-bit", "32-bit"},
	}, mem, limit)

	pre, limit := c.u16(0x24), c.u16(0x26)
	w = window{
		name: "Prefetchable memory", unknown: "prefetchable memory", types: [2]uint32{pre & 0xf, limit & 0xf},
		base: uint64(pre&0xfff0) << 16, limit: uint64(limit&0xfff0)<<16 | 0xfffff,
		digits: [2]int{8, 16}, kinds: [2]string{"32-bit", "64-bit"}, optional: true,
	}
	w.wide = w.types[0] == 1
	if w.wide {
		w.base |= uint64(c.u32(0x28)) << 32
		w.limit |= uint64(c.u32(0x2c)) << 32
	}
	l.window(d, 2, w, pre, limit)

	if l.verbosity > 1 {
		status := c.u16(0x1e)
		l.printf("\tSecondary status: %s DEVSEL=%s %s\n",
			marks(status, mark{"66MHz", 5}, mark{"FastB2B", 7}, mark{"ParErr", 8}), devselNames[bits(status, 9, 2)],
			marks(status, mark{">TAbort", 11}, mark{"<TAbort", 12}, mark{"<MAbort", 13}, mark{"<SERR", 14}, mark{"<PERR", 15}))
	}
	l.rom(d, 0x38)
	if l.verbosity > 1 {
		control := c.u16(0x3e)
		l.printf("\tBridgeCtl: %s\n\t\t%s\n", marks(control,
			mark{"Parity", 0}, mark{"SERR", 1}, mark{"NoISA", 2}, mark{"VGA", 3}, mark{"VGA16", 4},
			mark{"MAbort", 5}, mark{">Reset", 6}, mark{"FastB2B", 7}),
			marks(control, mark{"PriDiscTmr", 8}, mark{"SecDiscTmr", 9}, mark{"DiscTmrStat", 10}, mark{"DiscTmrSERREn", 11}))
	}
}

// window writes the window i of a bridge. base and limit are its registers.
func (l *lister) window(d *device, i int, w window, base, limit uint32) {
	disabled := false
	if !l.busView && d.hasWindows {
		if r := d.windows[i]; r.size != 0 {
			w.base, w.limit, w.wide = r.start, r.start+r.size-1, false
			w.types = [2]uint32{}
		} else {
			if w.optional && w.base == 0 && w.limit <= 0xfffff {
				return
			}
			disabled = true
		}
	}
	if w.types[0] != w.types[1] || w.types[0] > 1 || i == 1 && w.types[0] != 0 {
		l.printf("\t!!! Unknown %s range types %x/%x\n", w.unknown, base, limit)
		return
	}
	k := 0
	if w.wide {
		k = 1
	}
	disabled = disabled || w.base > w.limit
	l.printf("\t%s behind bridge:", w.name)
	if w.base <= w.limit || l.verbosity > 2 {
		l.printf(" %0*x-%0*x", w.digits[k], w.base, w.digits[k], w.limit)
	}
	if disabled {
		l.printf(" [disabled]")
	} else {
		l.printf("%s", size(w.limit-w.base+1))
	}
	l.printf(" [%s]\n", w.kinds[k])
}

// cardbus writes what the header of a bridge to CardBus holds.
func (l *lister) cardbus(d *device) {
	c := d.conf
	l.printf("\tBus: primary=%02x, secondary=%02x, subordinate=%02x, sec-latency=%d\n",
		c.u8(0x18), c.u8(0x19), c.u8(0x1a), c.u8(0x1b))
	cmd, control := c.u16(regCommand), c.u16(0x3e)
	for i := range 2 {
		base, limit := c.u32(0x1c+8*i), c.u32(0x20+8*i)
		limit += 0xfff
		if base <= limit || l.verbosity > 2 {
			l.printf("\tMemory window %d: %08x-%08x%s%s\n", i, base, limit,
				text(cmd&commandMemory == 0, " [disabled]"), text(control&(0x100<<i) != 0, " (prefetchable)"))
		}
	}
	for i := range 2 {
		base, limit := c.u32(0x2c+8*i), c.u32(0x30+8*i)
		if base&1 == 0 {
			base, limit = base&0xffff, limit&0xffff
		}
		base, limit = base&^3, limit|3
		if base <= limit || l.verbosity > 2 {
			l.printf("\tI/O window %d: %08x-%08x%s\n", i, base, limit, text(cmd&commandIO == 0, " [disabled]"))
		}
	}
	if bits(c.u16(0x16), 14, 1) != 0 {
		l.printf("\tSecondary status: SERR\n")
	}
	if l.verbosity > 1 {
		l.printf("\tBridgeCtl: %s\n", marks(control, mark{"Parity", 0}, mark{"SERR", 1}, mark{"ISA", 2}, mark{"VGA", 3},
			mark{"MAbort", 5}, mark{">Reset", 6}, mark{"16bInt", 7}, mark{"PostWrite", 10}))
	}
	if len(c) < cardbusSize {
		l.printf("\t<access denied to the rest>\n")
		return
	}
	if ports := c.u16(0x44); ports != 0 {
		l.printf("\t16-bit legacy interface ports at %04x\n", ports)
	}
}

// text returns s when ok is true.
func text(ok bool, s string) string {
	if ok {
		return s
	}
	return ""
}
