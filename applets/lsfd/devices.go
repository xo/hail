package lsfd

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles"
	"github.com/xo/hail/vfs"
)

// device is the number of a device.
type device struct{ major, minor uint32 }

// newDevice returns the device that stat gives as dev.
func newDevice(dev uint64) device {
	a, b := openfiles.DeviceParts(dev)
	return device{uint32(a), uint32(b)}
}

// String returns the numbers of d.
func (d device) String() string {
	return fmt.Sprintf("%d:%d", d.major, d.minor)
}

// ttyDriver is a driver of terminals with a range of minor numbers.
type ttyDriver struct {
	name          string
	major, lo, hi uint32
}

// devices holds the names of the devices of the system. Each table is empty
// where its file cannot be read.
type devices struct {
	// char and block hold the first driver of each major number.
	char, block map[uint32]string
	misc        map[uint32]string
	ttys        []ttyDriver
	partitions  map[device]string
	// mounts holds the source of the files of a file system without a device.
	mounts map[device]string
}

// readDevices reads the tables of /proc.
func readDevices(procs applet.Procs) *devices {
	d := &devices{
		char: make(map[uint32]string), block: make(map[uint32]string), misc: make(map[uint32]string),
		partitions: make(map[device]string), mounts: make(map[device]string),
	}
	fields := func(name string, line func(f []string)) {
		b, err := procs.ReadFile(0, name)
		if err != nil {
			return
		}
		for l := range strings.Lines(string(b)) {
			line(strings.Fields(l))
		}
	}
	table := d.char
	fields("devices", func(f []string) {
		if len(f) == 2 && f[0] == "Block" {
			table = d.block
		}
		if n, ok := parseUint32(f, 0); ok && len(f) > 1 {
			table[n] = cmp.Or(table[n], f[1])
		}
	})
	fields("misc", func(f []string) {
		if n, ok := parseUint32(f, 0); ok && len(f) > 1 {
			d.misc[n] = f[1]
		}
	})
	// The fields are the name, the node, the major number, the range of the
	// minor numbers and the type.
	fields("tty/drivers", func(f []string) {
		major, ok := parseUint32(f, 2)
		if !ok || len(f) < 4 {
			return
		}
		first, last, _ := strings.Cut(f[3], "-")
		ends := []string{first, cmp.Or(last, first)}
		lo, ok1 := parseUint32(ends, 0)
		hi, ok2 := parseUint32(ends, 1)
		if ok1 && ok2 {
			d.ttys = append(d.ttys, ttyDriver{strings.TrimPrefix(f[1], "/dev/"), major, lo, hi})
		}
	})
	fields("partitions", func(f []string) {
		major, ok1 := parseUint32(f, 0)
		minor, ok2 := parseUint32(f, 1)
		if ok1 && ok2 && len(f) > 3 {
			d.partitions[device{major, minor}] = f[3]
		}
	})
	return d
}

// parseUint32 reads the field i of f.
func parseUint32(f []string, i int) (uint32, bool) {
	if i >= len(f) {
		return 0, false
	}
	n, err := strconv.ParseUint(f[i], 10, 32)
	return uint32(n), err == nil
}

// addMounts adds the file systems without a device in list, which the process
// pid mounts. A subvolume of btrfs has a device of its own, which only stat
// gives.
func (g *gatherer) addMounts(list []openfiles.Mount) {
	d := g.devices
	for _, m := range list {
		if m.Major != 0 {
			continue
		}
		d.mounts[device{0, m.Minor}] = m.Type
		if m.Type != "btrfs" {
			continue
		}
		info, err := g.inv.Stat(m.Point)
		if err != nil {
			continue
		}
		if st, ok := vfs.StatOf(info); ok {
			if dev := newDevice(st.Dev); dev.major == 0 && d.mounts[dev] == "" {
				d.mounts[dev] = fmt.Sprintf("%s:%d", m.Type, dev.minor)
			}
		}
	}
}

// partition returns the name of the block device dev, or its numbers.
func (d *devices) partition(dev device) string {
	return cmp.Or(d.partitions[dev], dev.String())
}

// fileSource returns the source of the files on the device dev.
func (d *devices) fileSource(dev device) string {
	if dev.major == 0 {
		return cmp.Or(d.mounts[dev], dev.String())
	}
	return d.partition(dev)
}

// miscMajor is the major number of the misc devices, and ptsMajor to
// lastPtsMajor are those of the terminals of devpts.
const (
	miscMajor    = 10
	ptsMajor     = 136
	lastPtsMajor = 143
)

// charSource returns the source of the character device dev.
func (d *devices) charSource(dev device) string {
	if dev.major == miscMajor {
		return "misc:" + d.miscName(dev)
	}
	for _, t := range d.ttys {
		if dev.major != t.major || dev.minor < t.lo || dev.minor > t.hi {
			continue
		}
		if t.lo == t.hi {
			return t.name
		}
		return fmt.Sprintf("%s:%d", t.name, dev.minor)
	}
	if name := d.char[dev.major]; name != "" {
		return fmt.Sprintf("%s:%d", name, dev.minor)
	}
	return dev.String()
}

// miscName returns the name of the misc device dev, or its minor number.
func (d *devices) miscName(dev device) string {
	return cmp.Or(d.misc[dev.minor], strconv.FormatUint(uint64(dev.minor), 10))
}
