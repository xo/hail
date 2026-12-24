package lsblk

import (
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/vfs"
)

// kind is the type of the data of a column, which decides how JSON writes
// it.
type kind int

const (
	kindString kind = iota
	kindNumber
	kindBool
	// kindSize is a size, which is a string with a unit, or a number with
	// --bytes.
	kindSize
)

// column describes a column of lsblk.
type column struct {
	name string
	kind kind
	// hint is the width that a column takes when its data is wider than its
	// heading, or 0.
	hint  int
	right bool
	// lines tells that a value holds lines, which the table writes one
	// below the other and JSON writes as an array.
	lines bool
	help  string
}

// typeName returns the type of c, as --list-columns writes it.
func (c *column) typeName() string {
	switch c.kind {
	case kindNumber:
		return "<integer>"
	case kindBool:
		return "<boolean>"
	case kindSize:
		return "<string|number>"
	}
	return "<string>"
}

// columns holds the columns of lsblk, in the order of util-linux.
var columns = []column{
	{name: "NAME", help: "device name"},
	{name: "ALIGNMENT", kind: kindNumber, hint: 6, right: true, help: "alignment offset"},
	{name: "ID-LINK", help: "the shortest udev /dev/disk/by-id link name"},
	{name: "ID", help: "udev ID (based on ID-LINK)"},
	{name: "DISC-ALN", kind: kindNumber, hint: 6, right: true, help: "discard alignment offset"},
	{name: "DAX", kind: kindBool, hint: 1, right: true, help: "dax-capable device"},
	{name: "DISC-GRAN", kind: kindSize, hint: 6, right: true, help: "discard granularity"},
	{name: "DISK-SEQ", kind: kindNumber, hint: 1, right: true, help: "disk sequence number"},
	{name: "DISC-MAX", kind: kindSize, hint: 6, right: true, help: "discard max bytes"},
	{name: "DISC-ZERO", kind: kindBool, hint: 1, right: true, help: "discard zeroes data"},
	{name: "FSAVAIL", kind: kindSize, hint: 5, right: true, help: "filesystem size available for unprivileged users"},
	{name: "FSROOTS", lines: true, help: "mounted filesystem roots"},
	{name: "FSSIZE", kind: kindSize, hint: 5, right: true, help: "filesystem size"},
	{name: "FSTYPE", help: "filesystem type"},
	{name: "FSUSED", kind: kindSize, hint: 5, right: true, help: "filesystem size used"},
	{name: "FSUSE%", hint: 3, right: true, help: "filesystem use percentage"},
	{name: "FSVER", help: "filesystem version"},
	{name: "GROUP", help: "group name"},
	{name: "HCTL", hint: 10, help: "Host:Channel:Target:Lun for SCSI"},
	{name: "HOTPLUG", kind: kindBool, hint: 1, right: true, help: "removable or hotplug device (usb, pcmcia, ...)"},
	{name: "KNAME", help: "internal kernel device name"},
	{name: "LABEL", help: "filesystem LABEL"},
	{name: "LOG-SEC", kind: kindNumber, hint: 7, right: true, help: "logical sector size"},
	{name: "MAJ:MIN", hint: 6, help: "major:minor device number"},
	{name: "MAJ", hint: 3, help: "major device number"},
	{name: "MIN", hint: 3, help: "minor device number"},
	{name: "MIN-IO", kind: kindNumber, hint: 6, right: true, help: "minimum I/O size"},
	{name: "MODE", hint: 10, help: "device node permissions"},
	{name: "MODEL", help: "device identifier"},
	{name: "MQ", hint: 3, right: true, help: "device queues"},
	{name: "OPT-IO", kind: kindNumber, hint: 6, right: true, help: "optimal I/O size"},
	{name: "OWNER", help: "user name"},
	{name: "PARTFLAGS", hint: 36, help: "partition flags"},
	{name: "PARTLABEL", help: "partition LABEL"},
	{name: "PARTN", kind: kindNumber, hint: 2, right: true, help: "partition number as read from the partition table"},
	{name: "PARTTYPE", hint: 36, help: "partition type code or UUID"},
	{name: "PARTTYPENAME", help: "partition type name"},
	{name: "PARTUUID", hint: 36, help: "partition UUID"},
	{name: "PATH", help: "path to the device node"},
	{name: "PHY-SEC", kind: kindNumber, hint: 7, right: true, help: "physical sector size"},
	{name: "PKNAME", help: "internal parent kernel device name"},
	{name: "PTTYPE", help: "partition table type"},
	{name: "PTUUID", hint: 36, help: "partition table identifier (usually UUID)"},
	{name: "RA", kind: kindNumber, hint: 3, right: true, help: "read-ahead of the device"},
	{name: "RAND", kind: kindBool, hint: 1, right: true, help: "adds randomness"},
	{name: "REV", hint: 4, right: true, help: "device revision"},
	{name: "RM", kind: kindBool, hint: 1, right: true, help: "removable device"},
	{name: "RO", kind: kindBool, hint: 1, right: true, help: "read-only device"},
	{name: "ROTA", kind: kindBool, hint: 1, right: true, help: "rotational device"},
	{name: "RQ-SIZE", kind: kindNumber, hint: 5, right: true, help: "request queue size"},
	{name: "SCHED", help: "I/O scheduler name"},
	{name: "SERIAL", help: "disk serial number"},
	{name: "SIZE", kind: kindSize, hint: 5, right: true, help: "size of the device"},
	{name: "START", kind: kindNumber, hint: 5, right: true, help: "partition start offset (in 512-byte sectors)"},
	{name: "STATE", hint: 7, help: "state of the device"},
	{name: "SUBSYSTEMS", help: "de-duplicated chain of subsystems"},
	{name: "MOUNTPOINT", help: "where the device is mounted"},
	{name: "MOUNTPOINTS", lines: true, help: "all locations where device is mounted"},
	{name: "TRAN", hint: 6, help: "device transport type"},
	{name: "TYPE", hint: 4, help: "device type"},
	{name: "UUID", hint: 36, help: "filesystem UUID"},
	{name: "VENDOR", help: "device vendor"},
	{name: "WSAME", kind: kindSize, hint: 6, right: true, help: "write same max bytes"},
	{name: "WWN", hint: 18, help: "unique storage identifier"},
	{name: "ZONED", help: "zone model"},
	{name: "ZONE-SZ", kind: kindSize, hint: 9, right: true, help: "zone size"},
	{name: "ZONE-WGRAN", kind: kindSize, hint: 10, right: true, help: "zone write granularity"},
	{name: "ZONE-APP", kind: kindSize, hint: 11, right: true, help: "zone append max bytes"},
	{name: "ZONE-NR", kind: kindNumber, hint: 8, right: true, help: "number of zones"},
	{name: "ZONE-OMAX", kind: kindNumber, hint: 10, right: true, help: "maximum number of open zones"},
	{name: "ZONE-AMAX", kind: kindNumber, hint: 10, right: true, help: "maximum number of active zones"},
}

// columnID returns the index of the column name, in any case, or -1.
func columnID(name string) int {
	for i := range columns {
		if strings.EqualFold(columns[i].name, name) {
			return i
		}
	}
	return -1
}

// shellName returns the name of the column name as a variable of the
// shell, as -y gives it: FSUSE% is FSUSE_PCT, and MAJ:MIN is MAJ_MIN.
func shellName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '%':
			b.WriteString("_PCT")
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9' && i > 0:
			b.WriteByte(c)
		case c >= '0' && c <= '9':
			b.WriteString("_")
			b.WriteByte(c)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// human returns the size n in bytes with a unit of one letter, as
// size_to_human_string of util-linux writes it: 0B, 512M, 238.5G.
func human(n uint64) string {
	const letters = "BKMGTPE"
	exp := 0
	for shift := 10; shift <= 60; shift += 10 {
		if n < 1<<shift {
			break
		}
		exp = shift
	}
	if exp == 0 {
		return strconv.FormatUint(n, 10) + "B"
	}
	dec := n >> exp
	frac := n & (1<<exp - 1)
	if frac != 0 {
		// The fraction in thousandths, rounded to tenths.
		if frac >= (1<<64-1)/1000 {
			frac = frac / 1024 * 1000 / (1 << (exp - 10))
		} else {
			frac = frac * 1000 / (1 << exp)
		}
		frac = (frac + 50) / 100 * 10
		if frac == 100 {
			dec++
			frac = 0
		}
	}
	c := letters[exp/10]
	if frac == 0 {
		return fmt.Sprintf("%d%c", dec, c)
	}
	s := fmt.Sprintf("%d.%02d", dec, frac)
	return strings.TrimSuffix(s, "0") + string(c)
}

// value returns the value of the column id for the device d below parent,
// as lsblk writes it before it escapes it. A value of a column of lines
// holds the lines with a newline between each.
func (w *writer) value(d, parent *device, id int) string {
	o := w.r.o
	size := func(n uint64) string {
		if o.bytes {
			return strconv.FormatUint(n, 10)
		}
		return human(n)
	}
	attrSize := func(s string, unit uint64) string {
		n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return ""
		}
		return size(n * unit)
	}
	p := d.properties()
	switch columns[id].name {
	case "NAME":
		if o.paths {
			return d.path()
		}
		return d.name
	case "KNAME":
		if o.paths {
			return "/dev/" + d.kname
		}
		return d.kname
	case "PKNAME":
		if parent == nil {
			return ""
		}
		if o.paths {
			return "/dev/" + parent.kname
		}
		return parent.kname
	case "PATH":
		return d.path()
	case "MAJ:MIN":
		if w.table() {
			return fmt.Sprintf("%3d:%-3d", d.maj, d.min)
		}
		return fmt.Sprintf("%d:%d", d.maj, d.min)
	case "MAJ":
		return strconv.FormatUint(d.maj, 10)
	case "MIN":
		return strconv.FormatUint(d.min, 10)
	case "FSTYPE":
		return p.fsType
	case "FSVER":
		return p.fsVersion
	case "LABEL":
		return p.label
	case "UUID":
		return p.uuid
	case "PTUUID":
		return p.ptUUID
	case "PTTYPE":
		return p.ptType
	case "PARTTYPE":
		return p.partType
	case "PARTTYPENAME":
		return partTypeName(p.partType, p.ptType)
	case "PARTLABEL":
		return p.partLabel
	case "PARTUUID":
		return p.partUUID
	case "PARTN":
		return p.partN
	case "PARTFLAGS":
		return p.partFlags
	case "WWN":
		return p.wwn
	case "ID-LINK":
		return p.idLink
	case "ID":
		if _, id, ok := strings.Cut(p.idLink, "-"); ok {
			return id
		}
		return ""
	case "SERIAL":
		if p.serial != "" || d.disk != nil {
			return p.serial
		}
		s, _ := d.r.attr(d.dir, "device/serial")
		return s
	case "MODEL":
		if p.model != "" || d.disk != nil {
			return p.model
		}
		s, _ := d.r.attr(d.dir, "device/model")
		return s
	case "VENDOR", "REV":
		if d.disk != nil {
			return ""
		}
		s, _ := d.r.attr(d.dir, "device/"+strings.ToLower(columns[id].name))
		return s
	case "STATE":
		return d.state()
	case "MODE", "OWNER", "GROUP":
		return w.perm(d, columns[id].name)
	case "MOUNTPOINT":
		return d.mountpoint()
	case "MOUNTPOINTS":
		return strings.Join(d.mountpoints(), "\n")
	case "FSROOTS":
		list, _ := d.mountsOf()
		roots := make([]string, 0, len(list))
		for _, m := range list {
			roots = append(roots, m.root)
		}
		return strings.Join(roots, "\n")
	case "FSAVAIL", "FSSIZE", "FSUSED", "FSUSE%":
		return w.fsStat(d, columns[id].name, size)
	case "SIZE":
		if d.host != nil && d.host.Size == 0 {
			// The system does not say the size.
			return ""
		}
		return size(d.size())
	case "START":
		s, _ := d.r.attr(d.dir, "start")
		return s
	case "RM":
		s, _ := d.r.attr(d.whole().dir, "removable")
		return s
	case "RO":
		s, _ := d.r.attr(d.dir, "ro")
		return s
	case "HOTPLUG":
		if d.hotplug() {
			return "1"
		}
		return "0"
	case "ALIGNMENT":
		s, _ := d.r.attr(d.dir, "alignment_offset")
		return s
	case "DISC-ALN":
		s, _ := d.r.attr(d.dir, "discard_alignment")
		return s
	case "DISK-SEQ":
		s, _ := d.r.attr(d.whole().dir, "diskseq")
		return s
	case "MIN-IO":
		return d.queue("minimum_io_size")
	case "OPT-IO":
		return d.queue("optimal_io_size")
	case "PHY-SEC":
		return d.queue("physical_block_size")
	case "LOG-SEC":
		return d.queue("logical_block_size")
	case "ROTA":
		return d.queue("rotational")
	case "RAND":
		return d.queue("add_random")
	case "DAX":
		return d.queue("dax")
	case "RQ-SIZE":
		return d.queue("nr_requests")
	case "RA":
		return d.queue("read_ahead_kb")
	case "SCHED":
		s := d.queue("scheduler")
		if i := strings.IndexByte(s, '['); i >= 0 {
			if j := strings.IndexByte(s[i:], ']'); j > 0 {
				return s[i+1 : i+j]
			}
		}
		return ""
	case "DISC-GRAN":
		return attrSize(d.queue("discard_granularity"), 1)
	case "DISC-MAX":
		return attrSize(d.queue("discard_max_bytes"), 1)
	case "DISC-ZERO":
		return d.queue("discard_zeroes_data")
	case "WSAME":
		return attrSize(d.queue("write_same_max_bytes"), 1)
	case "ZONED":
		return d.queue("zoned")
	case "ZONE-SZ":
		return attrSize(d.queue("chunk_sectors"), 512)
	case "ZONE-WGRAN":
		return attrSize(d.queue("zone_write_granularity"), 1)
	case "ZONE-APP":
		return attrSize(d.queue("zone_append_max_bytes"), 1)
	case "ZONE-NR":
		return d.queue("nr_zones")
	case "ZONE-OMAX":
		return d.queue("max_open_zones")
	case "ZONE-AMAX":
		return d.queue("max_active_zones")
	case "MQ":
		if n := d.mqueues(); n > 0 {
			return fmt.Sprintf("%3d", n)
		}
		if d.host != nil {
			return ""
		}
		return "1"
	case "HCTL":
		if h, ok := d.hctl(); ok {
			return fmt.Sprintf("%d:%d:%d:%d", h[0], h[1], h[2], h[3])
		}
		return ""
	case "TRAN":
		return d.transport()
	case "SUBSYSTEMS":
		return d.subsystems()
	case "TYPE":
		return d.devType()
	}
	return ""
}

// partTypeName returns the name of the type code of a partition of a table
// of the type pttype, or "".
func partTypeName(code, pttype string) string {
	switch pttype {
	case "dos", "mbr":
		n, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimPrefix(code, "0x"), "0X"), 16, 64)
		if err != nil || n > 0xff {
			return ""
		}
		return mbrTypes[uint8(n)]
	case "gpt":
		return gptTypes[strings.ToLower(code)]
	}
	return ""
}

// perm returns the mode, the owner or the group of the node of d, which
// the file of the device can give under --sysroot. Else lsblk reads the
// node in /dev, also under --sysroot.
func (w *writer) perm(d *device, name string) string {
	p := d.properties()
	switch {
	case name == "MODE" && p.mode != "":
		return p.mode
	case name == "OWNER" && p.owner != "":
		return p.owner
	case name == "GROUP" && p.group != "":
		return p.group
	}
	info, err := w.inv.Stat(d.path())
	if err != nil {
		return ""
	}
	st, ok := vfs.StatOf(info)
	switch name {
	case "MODE":
		return modeString(info.Mode())
	case "OWNER":
		if !ok {
			return ""
		}
		if users := w.inv.Host.Users; users != nil {
			if u, err := users.LookupUser("", st.UID, true); err == nil {
				return u.Name
			}
		}
		return strconv.Itoa(st.UID)
	}
	if !ok {
		return ""
	}
	if users := w.inv.Host.Users; users != nil {
		if g, err := users.LookupGroup("", st.GID, true); err == nil {
			return g.Name
		}
	}
	return strconv.Itoa(st.GID)
}

// modeString returns the mode m as ls writes it, as brw-rw----.
func modeString(m fs.FileMode) string {
	b := []byte("----------")
	switch {
	case m&fs.ModeCharDevice != 0:
		b[0] = 'c'
	case m&fs.ModeDevice != 0:
		b[0] = 'b'
	case m.IsDir():
		b[0] = 'd'
	case m&fs.ModeSymlink != 0:
		b[0] = 'l'
	case m&fs.ModeNamedPipe != 0:
		b[0] = 'p'
	case m&fs.ModeSocket != 0:
		b[0] = 's'
	}
	for i, c := range "rwxrwxrwx" {
		if m&(1<<(8-i)) != 0 {
			b[i+1] = byte(c)
		}
	}
	set := func(i int, bit fs.FileMode, on, off byte) {
		if m&bit != 0 {
			if b[i] == 'x' {
				b[i] = on
			} else {
				b[i] = off
			}
		}
	}
	set(3, fs.ModeSetuid, 's', 'S')
	set(6, fs.ModeSetgid, 's', 'S')
	set(9, fs.ModeSticky, 't', 'T')
	return string(b)
}

// fsStat returns the column name of the statistics of the file system
// that is mounted from d.
func (w *writer) fsStat(d *device, name string, size func(uint64) string) string {
	mp := d.mountpoint()
	if mp == "" || mp == "[SWAP]" {
		return ""
	}
	fsys, p, err := w.inv.Resolve(mp)
	if err != nil {
		return ""
	}
	st, err := vfs.StatFilesystem(fsys, p)
	if err != nil {
		return ""
	}
	bs := uint64(st.Frsize)
	switch name {
	case "FSAVAIL":
		return size(bs * st.Bavail)
	case "FSSIZE":
		return size(bs * st.Blocks)
	case "FSUSED":
		return size(bs * (st.Blocks - st.Bfree))
	}
	if st.Blocks == 0 {
		return ""
	}
	return fmt.Sprintf("%.0f%%", float64(st.Blocks-st.Bfree)/float64(st.Blocks)*100)
}
