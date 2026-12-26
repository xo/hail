package lsscsi

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// maxDevices bounds the number of devices.
const maxDevices = 1 << 16

// types holds the short and the long names of the types of devices, from the
// field PERIPHERAL DEVICE TYPE of SPC.
var types = [32]struct{ short, long string }{
	0x00: {"disk", "Direct-Access"},
	0x01: {"tape", "Sequential-Access"},
	0x02: {"printer", "Printer"},
	0x03: {"process", "Processor"},
	0x04: {"worm", "Write-once"},
	0x05: {"cd/dvd", "CD-ROM"},
	0x06: {"scanner", "Scanner"},
	0x07: {"optical", "Optical memory"},
	0x08: {"mediumx", "Medium Changer"},
	0x09: {"comms", "Communications"},
	0x0c: {"storage", "Storage array"},
	0x0d: {"enclosu", "Enclosure"},
	0x0e: {"sim dsk", "Simplified direct-access"},
	0x0f: {"opti rd", "Optical card read/writer"},
	0x10: {"bridge", "Bridge controller"},
	0x11: {"osd", "Object based storage"},
	0x12: {"adi", "Automation Drive interface"},
	0x13: {"sec man", "Security manager"},
	0x14: {"zbc", "Zoned Block"},
	0x1e: {"wlun", "Well known LU"},
	0x1f: {"no dev", "No device"},
}

// device is a logical unit of SCSI or a namespace of NVMe.
type device struct {
	address
	// dir is the folder of the device in sysfs.
	dir string
	// kind is the type of the device, or -1.
	kind int
	// block is the folder of its block device or its tape in sysfs, or "".
	block string
}

// text returns the first line of the file name of the folder of the device.
func (l *lister) text(d *device, name string) (string, bool) {
	return l.sys.Text(d.dir + "/" + name)
}

// showDevices writes the devices of SCSI.
func (l *lister) showDevices(ctx context.Context) {
	names, _ := l.sys.Names("/bus/scsi/devices")
	var devs []*device
	for _, name := range names[:min(len(names), maxDevices)] {
		if a, ok := readAddress(name); ok && l.filter.keep(a) {
			devs = append(devs, &device{address: a, dir: "/bus/scsi/devices/" + name})
		}
	}
	slices.SortFunc(devs, func(a, b *device) int { return a.compare(b.address) })
	switch {
	case l.classic && len(devs) == 0:
		l.printf("Attached devices: none\n")
	case l.classic:
		l.printf("Attached devices: \n")
	}
	for _, d := range devs {
		if ctx.Err() != nil {
			return
		}
		d.kind = -1
		if n, ok := l.sys.Uint(d.dir+"/type", 10); ok && n < uint64(len(types)) {
			d.kind = int(n)
		}
		d.block = l.findBlock(d)
		if l.classic {
			l.classicDevice(d)
		} else {
			l.device(d)
		}
		l.details(d)
		if l.verbose > 0 {
			l.printf("  dir: %s  [%s]\n", l.sys.At(d.dir), l.sys.Real(d.dir))
		}
	}
}

// findBlock returns the folder of the block device, the tape or the changer
// of the device d.
func (l *lister) findBlock(d *device) string {
	names, _ := l.sys.Names(d.dir)
	for _, name := range names {
		switch {
		case name == "tape", strings.HasPrefix(name, "scsi_tape:"), strings.HasPrefix(name, "scsi_changer:"), strings.HasPrefix(name, "block:"):
			return d.dir + "/" + name
		case name == "block", name == "scsi_changer":
			if l.sys.Exists(d.dir + "/" + name + "/dev") {
				return d.dir + "/" + name
			}
			list, _ := l.sys.Names(d.dir + "/" + name)
			if len(list) > 0 {
				return d.dir + "/" + name + "/" + list[0]
			}
		}
	}
	return ""
}

// field returns the first line of a file of the device in a column, or
// question marks when it is not there.
func (l *lister) field(d *device, name string, width int, none string) string {
	s, ok := l.text(d, name)
	if !ok {
		s = none
	}
	return fmt.Sprintf("%-*s", width, cut(s, width))
}

// cut returns at most n bytes of s.
func cut(s string, n int) string {
	return s[:min(len(s), n)]
}

// classicDevice writes a device as /proc/scsi/scsi does.
func (l *lister) classicDevice(d *device) {
	l.printf("Host: scsi%d Channel: %02d Target: %02d Lun: %02d\n", d.host, d.channel, d.target, d.lun)
	l.printf("  Vendor: %s Model: %s Rev: %s\n", l.field(d, "vendor", 8, "?"), l.field(d, "model", 16, "?"), l.field(d, "rev", 4, "?"))
	long := "???"
	if d.kind >= 0 {
		long = types[d.kind].long
	}
	switch {
	case long != "":
	case d.kind == 0xa || d.kind == 0xb:
		// These two types are obsolete.
		long = fmt.Sprintf("Unknown (%#x)", d.kind)
	default:
		long = fmt.Sprintf("Reserved (%#x)", d.kind)
	}
	l.printf("  Type:   %-33s", long)
	level := "?"
	if n, ok := l.sys.Uint(d.dir+"/scsi_level", 10); ok {
		// Linux counts one more than the specification from SCSI-2 on.
		switch {
		case n == 0:
			level = "none"
		case n > 1:
			n--
			fallthrough
		default:
			level = fmt.Sprintf("%02x", n)
		}
	}
	l.printf("ANSI SCSI revision: %s\n", level)
	if l.generic {
		node, _ := l.node(d.dir + "/generic")
		l.printf("%s\n", node)
	}
}

// kindText returns the type of a device for a line.
func (l *lister) kindText(kind int) string {
	switch {
	case kind < 0 && l.pdt:
		return fmt.Sprintf("%-8d", kind)
	case kind < 0:
		return fmt.Sprintf("%-8s", "type???")
	case l.pdt:
		return fmt.Sprintf("0x%-6x", kind)
	case types[kind].short == "":
		return fmt.Sprintf("%-8s", fmt.Sprintf("(%#x)", kind))
	}
	return fmt.Sprintf("%-8s", types[kind].short)
}

// tupleText returns the address of a device in its column.
func (l *lister) tupleText(a address) string {
	width := 13
	switch {
	case l.hex == 1:
		width = 28
	case l.hex > 1:
		width = 28
	}
	s := fmt.Sprintf("%-*s", width, a.tuple(l.hex))
	if !strings.HasSuffix(s, " ") {
		s += " "
	}
	return s
}

// device writes the line of a device.
func (l *lister) device(d *device) {
	l.printf("%s", l.tupleText(d.address))
	if !l.brief || l.pdt {
		l.printf("%s", l.kindText(d.kind))
	}
	switch {
	case l.unit > 0:
		l.printf("%s", l.unitText(l.unitName(d)))
	case l.transport:
		l.printf("%-30s  ", l.link(d).text)
	case !l.brief:
		l.printf("%s %s %s  ", l.field(d, "vendor", 8, "vendor?"), l.field(d, "model", 16, "model?"), l.field(d, "rev", 4, "rev?"))
	}
	if l.wwn {
		l.printf("%s", wwnColumn(l.wwnLink(d)))
	}
	l.nodeColumn(d.block, "", "")
	if l.id {
		l.printf("  %s", cmp.Or(l.idLink(d), "-"))
	}
	if l.generic {
		l.nodeColumn(d.dir+"/generic", "  ", "")
	}
	if l.protection {
		dif, dix := l.protections(d)
		l.printf("  %-9s  %-16s", dif, dix)
	}
	if l.mode {
		l.printf("  %-4s", l.protectionMode(d))
	}
	l.sizeColumn(d.block, d.kind)
	l.printf("\n")
}

// nodeColumn writes the device file of the folder dir of sysfs, with its
// numbers after -d.
func (l *lister) nodeColumn(dir, before, between string) {
	name, dev := "-", ""
	if dir != "" {
		name, dev = l.node(dir)
	}
	l.printf("%s%-9s", before, name)
	if l.numbers && dev != "" {
		l.printf("%s[%s]", between, dev)
	}
}

// diskDir returns the folder of the driver sd of the device d, or "".
func (l *lister) diskDir(d *device) string {
	list, _ := l.sys.Names(d.dir + "/scsi_disk")
	if len(list) == 0 {
		return ""
	}
	return d.dir + "/scsi_disk/" + list[0]
}

// protections returns the protection of the target and that of the host.
func (l *lister) protections(d *device) (dif, dix string) {
	dif, dix = "-", "-"
	if dir := l.diskDir(d); dir != "" {
		if s, ok := l.sys.Text(dir + "/protection_type"); ok && s != "0" {
			dif = "DIF/Type" + s
		}
	}
	if d.block != "" {
		if s, ok := l.sys.Text(d.block + "/integrity/format"); ok {
			dix = s
		}
	}
	return dif, dix
}

// protectionMode returns the mode of the protection.
func (l *lister) protectionMode(d *device) string {
	if dir := l.diskDir(d); dir != "" {
		if s, ok := l.sys.Text(dir + "/protection_mode"); ok && s != "none" {
			return s
		}
	}
	return "-"
}

// sizeColumn writes the size of the block device in the folder dir. Only the
// devices that work like a disk have one: a disk, a CD, a simple disk and a
// disk with zones.
func (l *lister) sizeColumn(dir string, kind int) {
	if l.size == 0 {
		return
	}
	// The kernel counts in sectors of 512 bytes, whatever the disk does.
	const sector = 512
	n, ok := uint64(0), false
	if dir != "" && slices.Contains([]int{0x00, 0x05, 0x0e, 0x14}, kind) {
		n, ok = l.sys.Uint(dir+"/size", 10)
	}
	if n >= 1<<64/sector {
		n, ok = 0, false
	}
	block, good := l.sys.Uint(dir+"/queue/logical_block_size", 10)
	if !good || block < sector {
		block = sector
	}
	l.sizeOf(n*sector, block, ok)
}

// sizeOf writes a size in bytes in its column: in units, or in blocks after
// -sss and -S. ok is false for a size that nobody knows.
func (l *lister) sizeOf(n, block uint64, ok bool) {
	switch {
	case l.size == 0:
	case !ok, l.size < 3 && (n == 0 || n > math.MaxInt64):
		l.printf("  %6s", "-")
	case l.size < 3:
		l.printf("  %6s", sizeText(n, l.size > 1))
	default:
		l.printf("  %12d", n/block)
		if l.size > 3 {
			l.printf(",%d", block)
		}
	}
}

// sizeText returns the size n in bytes with three digits, or four when it is
// near the next unit. It leaves the rest away and does not round.
func sizeText(n uint64, binary bool) string {
	base, tail := uint64(1000), "B"
	prefixes := []string{"", "k", "M", "G", "T", "P", "E"}
	if binary {
		base, tail = 1024, "iB"
		prefixes[1] = "K"
	}
	unit, i := uint64(1), 0
	for n/unit >= base && i < len(prefixes)-1 {
		unit *= base
		i++
	}
	if i == 0 {
		return strconv.FormatUint(n, 10) + "B"
	}
	whole := n / unit
	// The rest is below 1024 to the power of 6, so 100 times the rest can
	// be more than 64 bits hold.
	part := uint64(float64(n%unit) / float64(unit) * 100)
	switch {
	case whole < 10:
		return fmt.Sprintf("%d.%02d%s%s", whole, part, prefixes[i], tail)
	case whole < 100:
		return fmt.Sprintf("%d.%d%s%s", whole, part/10, prefixes[i], tail)
	}
	return fmt.Sprintf("%d%s%s", whole, prefixes[i], tail)
}

// attributes writes each file of names that is there on a line, after
// indent.
func (l *lister) attributes(indent, dir string, names ...string) {
	for _, name := range names {
		if s, ok := l.sys.Text(dir + "/" + name); ok {
			l.printf("%s%s=%s\n", indent, name, s)
		}
	}
}

// valueOr returns the first line of a file, or none when it is not there.
func (l *lister) valueOr(name, none string) string {
	if s, ok := l.sys.Text(name); ok {
		return s
	}
	return none
}

// details writes what -l, -ll and -L add to a device.
func (l *lister) details(d *device) {
	if l.long == 0 {
		return
	}
	if l.transport {
		l.linkDetails(d)
		return
	}
	line := func(names ...string) {
		for i, name := range names {
			if i > 0 {
				l.printf(" ")
			}
			l.printf("%s=%s", name, l.valueOr(d.dir+"/"+name, "?"))
		}
		l.printf("\n")
	}
	if l.long >= 3 {
		l.attributes("  ", d.dir, "device_blocked", "iocounterbits", "iodone_cnt", "ioerr_cnt", "iorequest_cnt",
			"queue_depth", "queue_type", "scsi_level", "state", "timeout", "type")
		return
	}
	l.printf("  ")
	line("state", "queue_depth", "scsi_level", "type", "device_blocked", "timeout")
	if l.long == 2 {
		l.printf("  ")
		line("iocounterbits", "iodone_cnt", "ioerr_cnt", "iorequest_cnt")
		l.printf("  ")
		line("queue_type")
	}
}
