package lspci

import (
	"fmt"
	"slices"
	"strings"
)

// This file writes the forms of lspci: the line of each device, the form for
// programs, the bytes of the configuration space and the tree.

// place returns the address of the device as the options ask for it: with the
// domain, or with the bridges on the way to it.
func (l *lister) place(d *device) string {
	var b strings.Builder
	// The lines for programs show the domain only where it is not 0.
	if l.domains || l.far && l.machineForm == 0 || d.addr.domain != 0 {
		fmt.Fprintf(&b, "%04x:", d.addr.domain)
	}
	if l.paths == 0 {
		return b.String() + d.addr.String()
	}
	// The bridges come from the device up.
	way := []*device{d}
	seen := map[*device]bool{d: true}
	for at := l.bridgeTo(d.addr); at != nil && !seen[at]; at = l.bridgeTo(at.addr) {
		seen[at] = true
		way = append(way, at)
	}
	slices.Reverse(way)
	for i, w := range way {
		switch {
		case i == 0:
			b.WriteString(w.addr.String())
		case l.paths > 1:
			b.WriteString("/" + w.addr.String())
		default:
			fmt.Fprintf(&b, "/%02x.%d", w.addr.dev, w.addr.fn)
		}
	}
	return b.String()
}

// revision returns the text of a revision that is not 0.
func revision(d *device) string {
	if d.revision == 0 {
		return ""
	}
	return fmt.Sprintf(" (rev %02x)", d.revision)
}

// line writes the line of the device.
func (l *lister) line(d *device) {
	l.printf("%s %s: %s%s", l.place(d), l.ids.class(d.class), l.ids.devicePair(d), revision(d))
	if l.verbosity > 0 {
		name := l.ids.progIf(d.class, d.progIf)
		switch {
		case name != "":
			l.printf(" (prog-if %02x [%s])", d.progIf, name)
		case d.progIf != 0:
			l.printf(" (prog-if %02x)", d.progIf)
		}
	}
	l.printf("\n")
}

// drivers writes the driver of the device and the modules that can drive it.
func (l *lister) drivers(d *device) {
	if d.driver != "" {
		l.printf("\tKernel driver in use: %s\n", d.driver)
	}
	if len(d.modules) > 0 {
		l.printf("\tKernel modules: %s\n", strings.Join(d.modules, ", "))
	}
}

// machineNames holds the five names that the form for programs shows.
type machineNames struct {
	class, vendor, device, subVendor, subDevice string
}

// machineNames returns the names of the device for a program.
func (l *lister) machineNames(d *device) machineNames {
	v, dev := hex4(d.vendor), hex4(d.device)
	m := machineNames{
		class:  l.ids.class(d.class),
		vendor: l.ids.one(l.ids.list.Name(v), "Vendor", v),
		device: l.ids.one(l.ids.list.Name(v, dev), "Device", dev),
	}
	if sv, sd, ok := d.subsystem(); ok {
		m.subVendor = l.ids.one(l.ids.list.Name(hex4(sv)), "Unknown vendor", hex4(sv))
		m.subDevice = l.ids.one(l.ids.subsystem(d, sv, sd), "Device", hex4(sd))
	}
	return m
}

// quoted returns s in quotes, as a shell reads it.
func quoted(s string) string {
	return `"` + strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(s) + `"`
}

// machine writes the device for a program: a line, or with -v a line for
// each value.
func (l *lister) machine(d *device) {
	m := l.machineNames(d)
	if l.verbosity == 0 {
		l.printf("%s %s %s %s", l.place(d), quoted(m.class), quoted(m.vendor), quoted(m.device))
		if d.revision != 0 {
			l.printf(" -r%02x", d.revision)
		}
		l.printf(" -p%02x %s %s\n", d.progIf, quoted(m.subVendor), quoted(m.subDevice))
		return
	}
	put := func(name, value string) {
		if value != "" {
			l.printf("%s:\t%s\n", name, value)
		}
	}
	// The older form has the name Device twice.
	slot := "Slot"
	if l.machineForm == 1 {
		slot = "Device"
	}
	put(slot, l.place(d))
	put("Class", m.class)
	put("Vendor", m.vendor)
	put("Device", m.device)
	put("SVendor", m.subVendor)
	put("SDevice", m.subDevice)
	put("PhySlot", d.slot)
	if d.revision != 0 {
		put("Rev", fmt.Sprintf("%02x", d.revision))
	}
	put("ProgIf", fmt.Sprintf("%02x", d.progIf))
	if l.kernel {
		put("Driver", d.driver)
		for _, name := range d.modules {
			put("Module", name)
		}
	}
	if d.numa >= 0 {
		put("NUMANode", fmt.Sprint(d.numa))
	}
	put("IOMMUGroup", d.iommu)
}

// bytes writes the bytes of the configuration space.
func (l *lister) bytes(d *device) {
	if d.unreadable {
		l.printf("WARNING: Cannot show hex-dump of the config space\n")
		return
	}
	n := headerSize
	if d.conf.headerType() == headerCardbus && len(d.conf) >= cardbusSize {
		n = cardbusSize
	}
	if l.hex >= 3 && len(d.conf) >= standardSize {
		n = standardSize
	}
	if l.hex >= 4 && len(d.conf) >= extendedSize {
		n = extendedSize
	}
	for at := 0; at < n; at += 16 {
		l.printf("%02x:", at)
		for _, c := range d.conf[at : at+16] {
			l.printf(" %02x", c)
		}
		l.printf("\n")
	}
}

// busKey is a bus in a domain.
type busKey struct {
	domain uint32
	bus    uint8
}

// isBridge reports whether the device has a bus behind it that it can reach.
// A bridge that nobody has set up has the bus 0, and one that holds its own
// bus makes a circle, so neither counts.
func (d *device) isBridge() bool {
	kind := d.conf.headerType()
	if kind != headerBridge && kind != headerCardbus || d.class>>8 != classMostBridge {
		return false
	}
	second, last := uint8(d.conf.u8(0x19)), uint8(d.conf.u8(0x1a))
	return second != 0 && (d.addr.bus < second || d.addr.bus > last)
}

// neverSet reports whether the device is a bridge that nobody has set up.
func (d *device) neverSet() bool {
	kind := d.conf.headerType()
	return (kind == headerBridge || kind == headerCardbus) && d.class>>8 == classMostBridge && d.conf.u8(0x19) == 0
}

// bridgeTo returns the bridge that leads to the bus of the address a, or nil
// for a bus that starts at the processor. Of two bridges, the one with fewer
// buses wins, and then the last.
func (l *lister) bridgeTo(a address) *device {
	key := busKey{a.domain, a.bus}
	if b, ok := l.above[key]; ok {
		return b
	}
	var best *device
	span := 256
	for _, d := range l.bridges {
		second, last := int(d.conf.u8(0x19)), int(d.conf.u8(0x1a))
		if d.addr.domain == a.domain && second <= int(a.bus) && int(a.bus) <= last && last-second <= span {
			best, span = d, last-second
		}
	}
	l.above[key] = best
	return best
}

// tree writes the devices below their bridges.
type tree struct {
	l *lister
	// on holds the devices of each bus, and below the buses behind each
	// bridge, in order.
	on    map[busKey][]*device
	below map[*device][]busKey
	// done holds the buses that the tree has, so that a circle of bridges
	// ends.
	done map[busKey]bool
}

// tree writes the devices of list as a tree. The bridges on the way to a
// device come along, and so does all that is behind a bridge of list.
func (l *lister) tree(list []*device) {
	t := &tree{l: l, on: make(map[busKey][]*device), below: make(map[*device][]busKey), done: make(map[busKey]bool)}
	chosen, shown := make(map[*device]bool), make(map[*device]bool)
	for _, d := range list {
		chosen[d] = true
		for at := d; at != nil && !shown[at]; at = l.bridgeTo(at.addr) {
			shown[at] = true
		}
	}
	for _, d := range l.all {
		seen := make(map[*device]bool)
		for at := l.bridgeTo(d.addr); at != nil && !seen[at] && !shown[d]; at = l.bridgeTo(at.addr) {
			seen[at] = true
			shown[d] = chosen[at]
		}
	}
	var roots, others []busKey
	for _, d := range l.all {
		if !shown[d] {
			continue
		}
		key := busKey{d.addr.domain, d.addr.bus}
		if len(t.on[key]) == 0 {
			if b := l.bridgeTo(d.addr); b != nil {
				t.below[b] = append(t.below[b], key)
				others = append(others, key)
			} else {
				roots = append(roots, key)
			}
		}
		t.on[key] = append(t.on[key], d)
	}
	if len(l.all) == 0 {
		l.printf("-\n")
	}
	for i, d := range l.all {
		if i > 0 && l.all[i-1].addr.domain == d.addr.domain {
			continue
		}
		n := 0
		for n < len(roots) && roots[n].domain == d.addr.domain {
			n++
		}
		if n == 0 {
			// The filter leaves nothing of this domain.
			l.printf("-\n")
		}
		t.buses("-", " ", roots[:n])
		roots = roots[n:]
	}
	// What the roots do not reach is a circle of bridges.
	for _, key := range others {
		if !t.done[key] {
			t.buses("-", " ", []busKey{key})
		}
	}
}

// buses writes the buses keys. line is the start of the first line, and bars
// that of each later line, which has a bar below each branch that goes on.
func (t *tree) buses(line, bars string, keys []busKey) {
	for i, key := range keys {
		start, next := line, bars
		if len(keys) > 1 {
			start, next = fork(line, bars, i, len(keys))
		}
		name := fmt.Sprintf("[%04x:%02x]-", key.domain, key.bus)
		t.devices(start+name, next+strings.Repeat(" ", len(name)), key)
	}
}

// fork returns the starts of the lines of the branch i of n.
func fork(line, bars string, i, n int) (string, string) {
	if i > 0 {
		line = bars
	}
	if i == n-1 {
		return line + `\-`, bars + "  "
	}
	return line + "+-", bars + "| "
}

// devices writes the devices of the bus key.
func (t *tree) devices(line, bars string, key busKey) {
	list := t.on[key]
	if t.done[key] {
		list = nil
	}
	t.done[key] = true
	switch len(list) {
	case 0:
		t.l.printf("%s\n", line)
	case 1:
		t.device(line+"--", bars+"  ", list[0])
	default:
		for i, d := range list {
			start, next := fork(line, bars, i, len(list))
			t.device(start, next, d)
		}
	}
}

// device writes the device d and what is behind it.
func (t *tree) device(line, bars string, d *device) {
	name := fmt.Sprintf("%02x.%d", d.addr.dev, d.addr.fn)
	if d.neverSet() {
		t.l.printf("%s%s--\n", line, name)
		return
	}
	if !d.isBridge() {
		t.l.printf("%s%s", line, name)
		if t.l.verbosity > 0 {
			t.l.printf("  %s", t.l.ids.devicePair(d))
		}
		t.l.printf("\n")
		return
	}
	second, last := uint8(d.conf.u8(0x19)), uint8(d.conf.u8(0x1a))
	if second == last {
		name += fmt.Sprintf("-[%02x]--", second)
	} else {
		name += fmt.Sprintf("-[%02x-%02x]--", second, last)
	}
	line, bars = line+name, bars+strings.Repeat(" ", len(name))
	own := busKey{d.addr.domain, second}
	keys := t.below[d]
	if len(keys) == 0 || len(keys) == 1 && keys[0] == own {
		if len(keys) == 0 {
			t.l.printf("%s\n", line)
			return
		}
		t.devices(line, bars, own)
		return
	}
	if keys[0] != own {
		keys = append([]busKey{own}, keys...)
	}
	t.buses(line, bars, keys)
}
