package applet

import (
	"encoding/binary"
	"strconv"
	"strings"
)

// Blocks lists the block devices of a system without /sys/block, for lsblk.
type Blocks interface {
	// BlockDevices returns the devices, each after its parents. A field
	// that the system does not say, or says only to root, is empty.
	BlockDevices() ([]BlockDevice, error)
}

// BlockDevice is a disk, a partition, or a device on top of one.
type BlockDevice struct {
	// Name is the name of the node in /dev, such as ada0p2.
	Name string
	// Aliases are other names of the node, such as gpt/root, or the drive
	// C: of Windows.
	Aliases []string
	// Parents are the names of the devices that this one is on. A disk has
	// none.
	Parents []string
	// Type is the type as lsblk names it, such as disk, part or crypt.
	Type string
	// Major and Minor are the numbers of the node.
	Major, Minor uint64
	// Size is the size in bytes, and Start the place of a partition on its
	// disk. Size is 0 when it is not known.
	Size, Start uint64
	// Sector is the size of a sector in bytes.
	Sector uint64

	ReadOnly, Removable   bool
	Vendor, Model, Serial string
	Transport             string
	FSType, Label         string
	PartTable, PartType   string
	PartLabel, PartUUID   string
	PartNumber            uint64
}

// alias adds the alias name to d, once.
func (d *BlockDevice) alias(name string) {
	for _, a := range d.Aliases {
		if a == name {
			return
		}
	}
	d.Aliases = append(d.Aliases, name)
}

// geomTypes gives the type of lsblk for a class of GEOM of FreeBSD. Another
// class has its own name in lower case.
var geomTypes = map[string]string{
	"DISK": "disk", "PART": "part", "ELI": "crypt", "BDE": "crypt",
	"MIRROR": "raid1", "STRIPE": "raid0", "CONCAT": "linear", "MULTIPATH": "mpath",
}

// geomDevices reads text, the parameter kern.geom.conftxt of FreeBSD. Each
// line is a provider: its level, its class, its name, its size and the size
// of its sectors, and then pairs of a key and a value that depend on the
// class:
//
//	0 DISK ada0 17179869184 512 hd 16 sc 63
//	1 PART ada0p2 17178800128 512 i 2 o 544768 ty freebsd-ufs xs GPT xt 516e7cb6-6ecf-11d6-8ff8-00022d09712b
//
// A provider is on the provider before it with a lower level. A provider of
// the class LABEL is another name of the one that it is on.
func geomDevices(text string) []*BlockDevice {
	var devs []*BlockDevice
	byName := make(map[string]*BlockDevice)
	// path holds the last provider of each level.
	var path []*BlockDevice
	for line := range strings.SplitSeq(strings.Trim(text, "\x00\n"), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		level, err := strconv.ParseUint(f[0], 10, 16)
		if err != nil || int(level) > len(path) {
			continue
		}
		path = path[:level]
		class, name := f[1], f[2]
		if class == "LABEL" && level > 0 {
			path[level-1].alias(name)
			path = append(path, path[level-1])
			continue
		}
		d := byName[name]
		if d == nil {
			d = &BlockDevice{Name: name, Type: geomTypes[class]}
			if d.Type == "" {
				d.Type = strings.ToLower(class)
			}
			if d.Type == "disk" {
				d.Type = diskType(name)
			}
			d.Size, _ = strconv.ParseUint(f[3], 10, 64)
			d.Sector, _ = strconv.ParseUint(f[4], 10, 32)
			geomPairs(d, f[5:])
			byName[name] = d
			devs = append(devs, d)
		}
		if level > 0 {
			addParent(d, path[level-1].Name)
		}
		path = append(path, d)
	}
	return devs
}

// addParent adds the parent name to d, once.
func addParent(d *BlockDevice, name string) {
	for _, p := range d.Parents {
		if p == name {
			return
		}
	}
	if name != d.Name {
		d.Parents = append(d.Parents, name)
	}
}

// geomPairs reads the pairs of a key and a value of a partition into d.
func geomPairs(d *BlockDevice, f []string) {
	var scheme, typ string
	for ; len(f) >= 2; f = f[2:] {
		switch f[0] {
		case "i":
			d.PartNumber, _ = strconv.ParseUint(f[1], 10, 32)
		case "o":
			d.Start, _ = strconv.ParseUint(f[1], 10, 64)
		case "xs":
			scheme = f[1]
		case "xt":
			typ = f[1]
		}
	}
	d.PartTable = strings.ToLower(scheme)
	d.PartType = typ
	if scheme == "MBR" {
		// lsblk names the table of an MBR dos, and its types in
		// hexadecimal.
		d.PartTable = "dos"
		if n, err := strconv.ParseUint(typ, 10, 8); err == nil {
			d.PartType = "0x" + strconv.FormatUint(n, 16)
		}
	}
}

// diskType returns the type of the disk name: rom for a drive of CDs, whose
// driver has the name cd on every BSD system.
func diskType(name string) string {
	if rest, ok := strings.CutPrefix(name, "cd"); ok && isDecimal(rest) {
		return "rom"
	}
	return "disk"
}

// diskNames returns the names in list, the parameter hw.disknames of NetBSD
// and OpenBSD, or kern.disks of DragonFly BSD. A blank or a comma splits the
// names, and OpenBSD adds a ":" and an identifier to each.
func diskNames(list string) []string {
	var names []string
	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == ' ' || r == ',' || r == 0 || r == '\n' }) {
		if name, _, _ := strings.Cut(f, ":"); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// namedDisks returns the disks names, and the partitions of them that mounts
// uses. NetBSD, OpenBSD and DragonFly BSD list only the disks, and the label
// of a disk is only for root.
func namedDisks(names []string, mounts []MountPoint) []*BlockDevice {
	var devs []*BlockDevice
	byName := make(map[string]*BlockDevice)
	add := func(d *BlockDevice) {
		if byName[d.Name] == nil {
			byName[d.Name] = d
			devs = append(devs, d)
		}
	}
	for _, n := range names {
		add(&BlockDevice{Name: n, Type: diskType(n)})
	}
	for _, m := range mounts {
		name, ok := strings.CutPrefix(m.Source, "/dev/")
		if !ok || name == "" || byName[name] != nil {
			continue
		}
		// The disk is the longest name at the start of name. sd1 is not
		// the disk of sd10a.
		disk := ""
		for _, n := range names {
			rest, ok := strings.CutPrefix(name, n)
			if ok && len(n) > len(disk) && (rest[0] < '0' || rest[0] > '9') {
				disk = n
			}
		}
		if disk == "" {
			continue
		}
		add(&BlockDevice{Name: name, Type: "part", Parents: []string{disk}, Size: m.Size})
	}
	return devs
}

// darwinDisks returns the disks of macOS among names, the names in /dev. The
// disk disk0 has the partitions disk0s1 and disk0s2, and a snapshot of APFS
// adds a part, as in disk3s1s1.
func darwinDisks(names []string) []*BlockDevice {
	var devs []*BlockDevice
	known := make(map[string]bool)
	for depth := 1; depth <= 4; depth++ {
		for _, name := range names {
			rest, ok := strings.CutPrefix(name, "disk")
			if !ok || known[name] {
				continue
			}
			parts := strings.Split(rest, "s")
			if len(parts) != depth {
				continue
			}
			for _, p := range parts {
				ok = ok && isDecimal(p)
			}
			if !ok {
				continue
			}
			d := &BlockDevice{Name: name, Type: "disk"}
			if depth > 1 {
				d.Type = "part"
				d.PartNumber, _ = strconv.ParseUint(parts[depth-1], 10, 32)
				if parent := name[:strings.LastIndexByte(name, 's')]; known[parent] {
					d.Parents = []string{parent}
				}
			}
			known[name] = true
			devs = append(devs, d)
		}
	}
	return devs
}

// wedgeSize is the size of a struct dkwedge_info of NetBSD.
const wedgeSize = 208

// readWedge reads b, a struct dkwedge_info of NetBSD, into the wedge d: the
// name in 16 bytes, the label in 128, the disk in 16, the offset and the size
// in sectors, and the type in 32. NetBSD counts sectors of 512 bytes.
func readWedge(d *BlockDevice, b []byte) {
	if len(b) < wedgeSize {
		return
	}
	text := func(b []byte) string {
		s, _, _ := strings.Cut(string(b), "\x00")
		return s
	}
	d.PartLabel = text(b[16:144])
	if parent := text(b[144:160]); parent != "" {
		addParent(d, parent)
	}
	d.Start = binary.NativeEndian.Uint64(b[160:]) * 512
	d.Size = binary.NativeEndian.Uint64(b[168:]) * 512
	d.FSType = text(b[176:wedgeSize])
}

// mediaSize returns the number of bytes in b, an off_t.
func mediaSize(b []byte) uint64 {
	if len(b) < 8 {
		return 0
	}
	return binary.NativeEndian.Uint64(b)
}

// parentsFirst returns devs with the disks before the devices on them, in
// their order.
func parentsFirst(devs []*BlockDevice) []*BlockDevice {
	var disks, rest []*BlockDevice
	for _, d := range devs {
		if len(d.Parents) == 0 {
			disks = append(disks, d)
		} else {
			rest = append(rest, d)
		}
	}
	return append(disks, rest...)
}

// values returns the devices as values.
func values(devs []*BlockDevice) []BlockDevice {
	list := make([]BlockDevice, len(devs))
	for i, d := range devs {
		list[i] = *d
	}
	return list
}
