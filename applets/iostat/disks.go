package iostat

import (
	"cmp"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysstat"
)

// sectorSize is the size of a sector in the files of Linux.
const sectorSize = 512

// The kinds of requests, in the order of /proc/diskstats.
const (
	reads = iota
	writes
	discards
	numKinds
)

// requests counts the requests of a kind.
type requests struct {
	// done is the number of the finished requests, and merged of those
	// that became a part of another one. ticks is the sum of their times
	// in milliseconds.
	done, merged, sectors, ticks uint64
}

// counters holds the counters of a device.
type counters struct {
	kinds [numKinds]requests
	// busy is the time with a request in progress, and queue the sum of
	// the times of all requests, in milliseconds.
	busy, queue         uint64
	flushes, flushTicks uint64
}

// unused reports whether the device did no work.
func (c counters) unused() bool {
	return c.kinds[reads].done|c.kinds[writes].done|c.kinds[discards].done == 0
}

// since returns the changes from prev to c. A device whose counters start
// again gives its counters.
func (c counters) since(prev counters) counters {
	if c.kinds[reads].done+c.kinds[writes].done+c.kinds[discards].done <
		prev.kinds[reads].done+prev.kinds[writes].done+prev.kinds[discards].done {
		return c
	}
	return c.combine(prev, sysstat.Diff)
}

// add returns the sums of c and d.
func (c counters) add(d counters) counters {
	return c.combine(d, func(a, b uint64) uint64 { return a + b })
}

// combine returns f of each counter of c and d.
func (c counters) combine(d counters, f func(a, b uint64) uint64) counters {
	for i := range c.kinds {
		a, b := &c.kinds[i], d.kinds[i]
		a.done, a.merged, a.sectors, a.ticks = f(a.done, b.done), f(a.merged, b.merged), f(a.sectors, b.sectors), f(a.ticks, b.ticks)
	}
	c.busy, c.queue = f(c.busy, d.busy), f(c.queue, d.queue)
	c.flushes, c.flushTicks = f(c.flushes, d.flushes), f(c.flushTicks, d.flushTicks)
	return c
}

// has is a set of the counters that not every system gives.
type has uint8

// The counters that not every system gives.
const (
	hasDiscards has = 1 << iota
	hasMerges
	hasTimes
	hasQueue
	hasBusy
	hasFlushes

	hasAll = hasDiscards | hasMerges | hasTimes | hasQueue | hasBusy | hasFlushes
)

// disk is a disk or a partition.
type disk struct {
	name string
	// key is the name that sorts the report.
	key string
	// whole is the name of the disk of a partition, or "" for a disk.
	whole string
	counters
}

// table holds the devices of a sample, in the order of the system.
type table struct {
	disks []disk
	has   has
}

// find returns the device name.
func (t *table) find(name string) (disk, bool) {
	for _, d := range t.disks {
		if d.name == name {
			return d, true
		}
	}
	return disk{}, false
}

// parseCounters reads the fields of a file stat of /sys/block, which are the
// fields of /proc/diskstats after the name.
func parseCounters(f []string) (c counters, ok bool) {
	var n [17]uint64
	if len(f) < 11 {
		return c, false
	}
	for i := range min(len(n), len(f)) {
		var err error
		if n[i], err = strconv.ParseUint(f[i], 10, 64); err != nil {
			return c, false
		}
	}
	c.kinds[reads] = requests{n[0], n[1], n[2], n[3]}
	c.kinds[writes] = requests{n[4], n[5], n[6], n[7]}
	c.kinds[discards] = requests{n[11], n[12], n[13], n[14]}
	c.busy, c.queue, c.flushes, c.flushTicks = n[9], n[10], n[15], n[16]
	return c, true
}

// readDisks reads the counters of all devices.
func (r *report) readDisks() (table, error) {
	t := table{has: hasAll}
	if !r.o.onlyAlternative {
		if r.inv.Host.DiskIO == nil {
			return t, errors.ErrUnsupported
		}
		counted, err := r.inv.Host.DiskIO.DiskCounters()
		switch {
		case errors.Is(err, applet.ErrDiskFiles):
			b, err := sysstat.Proc(r.inv, "diskstats")
			if err != nil {
				return t, err
			}
			t.disks = parseDiskstats(b, r.wholeDisks("/sys/block"))
		case err != nil:
			return t, err
		default:
			t = countedDisks(counted)
		}
	}
	if r.o.alternative != "" {
		t.disks = append(t.disks, r.readAlternative()...)
	}
	return t, nil
}

// wholeDisks returns the names in the folder dir, which names each disk but
// no partition.
func (r *report) wholeDisks(dir string) map[string]bool {
	whole := make(map[string]bool)
	for _, name := range sysstat.Names(r.inv, dir) {
		// A name of sysfs has "!" in place of "/".
		whole[strings.ReplaceAll(name, "!", "/")] = true
	}
	return whole
}

// parseDiskstats reads the file /proc/diskstats, where whole holds the names
// of the disks.
func parseDiskstats(b []byte, whole map[string]bool) []disk {
	var disks []disk
	last := ""
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		c, ok := parseCounters(f[3:])
		if !ok {
			continue
		}
		d := disk{name: f[2], counters: c}
		// The partitions of a disk follow it.
		if whole[d.name] || last == "" || !strings.HasPrefix(d.name, last) {
			last = d.name
		} else {
			d.whole = last
		}
		disks = append(disks, d)
	}
	return disks
}

// readAlternative reads the counters in the folder of -f, which has the form
// of /sys for disks, and a file diskstats for -p.
func (r *report) readAlternative() []disk {
	dir := r.o.alternative
	if r.o.partitions {
		return parseDiskstats(r.read64k(path.Join(dir, "diskstats")), r.wholeDisks(path.Join(dir, "block")))
	}
	var disks []disk
	for _, name := range sysstat.Names(r.inv, path.Join(dir, "block")) {
		if c, ok := parseCounters(strings.Fields(string(r.read64k(path.Join(dir, "block", name, "stat"))))); ok {
			disks = append(disks, disk{name: name, counters: c})
		}
	}
	return disks
}

// read64k returns the start of the file name, or nil.
func (r *report) read64k(name string) []byte {
	f, err := r.inv.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil
	}
	return b
}

// countedDisks turns the counters of the host into those of Linux.
func countedDisks(counted []applet.DiskCounter) table {
	t := table{has: hasAll &^ (hasMerges | hasFlushes)}
	ms := func(d time.Duration) uint64 { return uint64(max(d, 0) / time.Millisecond) }
	for _, d := range counted {
		for _, h := range []struct {
			count applet.DiskCounts
			has   has
		}{
			{applet.DiskDiscards, hasDiscards}, {applet.DiskTimes, hasTimes},
			{applet.DiskQueue, hasQueue}, {applet.DiskBusy, hasBusy},
		} {
			if d.Has&h.count == 0 {
				t.has &^= h.has
			}
		}
		t.disks = append(t.disks, disk{name: d.Name, counters: counters{
			kinds: [numKinds]requests{
				{done: d.Reads, sectors: d.ReadBytes / sectorSize, ticks: ms(d.ReadTime)},
				{done: d.Writes, sectors: d.WriteBytes / sectorSize, ticks: ms(d.WriteTime)},
				{done: d.Discards, sectors: d.DiscardBytes / sectorSize, ticks: ms(d.DiscardTime)},
			},
			busy: ms(d.BusyTime), queue: ms(d.QueueTime),
		}})
	}
	return t
}

// names holds other names of the devices.
type names struct {
	// persistent holds the names of -j by the device, and links the
	// devices by the name.
	persistent, links map[string]string
}

// readPersistent reads the names of the type of -j. It returns false when
// the system does not have the type.
func (r *report) readPersistent() bool {
	dir := "/dev/disk/by-" + strings.ToLower(r.o.persistent)
	fsys, rel, err := r.inv.Resolve(dir)
	if err != nil {
		return false
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return false
	}
	r.names = names{persistent: make(map[string]string), links: make(map[string]string)}
	for _, e := range entries {
		target, err := fs.ReadLink(fsys, path.Join(rel, e.Name()))
		if err != nil {
			continue
		}
		dev := path.Base(target)
		r.names.links[e.Name()] = dev
		if _, ok := r.names.persistent[dev]; !ok {
			r.names.persistent[dev] = e.Name()
		}
	}
	return true
}

// mapped returns the name of the device mapper for the device name, or "".
func (r *report) mapped(name string) string {
	if !strings.HasPrefix(name, "dm-") {
		return ""
	}
	return strings.TrimSpace(string(r.read64k("/sys/block/" + name + "/dm/name")))
}

// shown returns the name of the device name in a report.
func (r *report) shown(name string) string {
	if n, ok := r.names.persistent[name]; ok {
		return n
	}
	if r.o.mapper {
		if n := r.mapped(name); n != "" {
			return n
		}
	}
	return name
}

// resolve finds the devices of the operands.
func (r *report) resolve() {
	for i := range r.o.devices {
		d := &r.o.devices[i]
		if dev, ok := r.names.links[d.name]; ok {
			d.given, d.name = dev, dev
			continue
		}
		if r.o.mapper {
			for _, name := range sysstat.Names(r.inv, "/sys/block") {
				if r.mapped(name) == d.name {
					d.name = name
				}
			}
		}
		if strings.HasPrefix(d.name, "/") {
			if p, err := r.inv.PhysicalPath(d.name, false); err == nil {
				d.name = strings.TrimPrefix(p, "/dev/")
				d.given = d.name
			}
		}
	}
	devices := make([]device, 0, len(r.o.devices))
	for _, d := range r.o.devices {
		i := len(devices)
		if d.sorted {
			i, _ = slices.BinarySearchFunc(devices, d.given, func(d device, s string) int { return cmp.Compare(d.given, s) })
		}
		devices = slices.Insert(devices, i, d)
	}
	r.o.devices = devices
}

// line is a line of a report: a device, or the sums of a group.
type line struct {
	disk
	// members holds the devices of a group, and is nil for a device.
	members []disk
	// idle is the number of the devices of a group that did no work since
	// the start of the system, which the report leaves out.
	idle int
}

// lines returns the lines of a report of the devices of t.
func (r *report) lines(t table) []line {
	// The first of the groups holds the devices before -g.
	groups := make([][]disk, len(r.o.groups)+1)
	seen := make(map[string]bool)
	add := func(group int, d disk) {
		if !seen[d.name] {
			d.key = cmp.Or(d.key, d.name)
			seen[d.name] = true
			groups[group+1] = append(groups[group+1], d)
		}
	}
	for _, o := range r.o.devices {
		if d, ok := t.find(o.name); ok {
			d.key = o.given
			add(o.group, d)
		}
	}
	for _, o := range r.o.devices {
		for _, d := range t.disks {
			if o.partitions && !r.o.partitions && d.whole == o.name {
				add(len(r.o.groups)-1, d)
			}
		}
	}
	idle := 0
	if len(r.o.devices) == 0 || r.o.all || r.o.partitions {
		for _, d := range t.disks {
			switch {
			case !r.o.partitions && d.whole != "":
			case r.o.all || len(r.o.devices) > 0 || !d.unused():
				add(len(r.o.groups)-1, d)
			default:
				idle++
			}
		}
	}
	if !r.o.partitions && len(r.o.groups) == 0 {
		slices.SortStableFunc(groups[0], func(a, b disk) int { return cmp.Compare(a.key, b.key) })
	}
	var lines []line
	for i, g := range groups {
		if i > 0 && i < len(groups)-1 && len(r.o.devices) == 0 && !r.o.partitions {
			// All devices are in the last group.
			continue
		}
		if i == 0 || !r.o.onlyGroups {
			for _, d := range g {
				lines = append(lines, line{disk: d})
			}
		}
		if i > 0 && (!r.o.extended || len(g) > 0) {
			lines = append(lines, line{disk: disk{name: r.o.groups[i-1]}, members: append([]disk{}, g...), idle: idle})
		}
	}
	return lines
}
