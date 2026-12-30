package iostat

import (
	"fmt"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/sysstat"
)

// sample holds the counters at a time.
type sample struct {
	at     time.Time
	uptime uint64
	stat   sysstat.Stat
	disks  table
}

// read takes a sample of the counters.
func (r *report) read() (s sample, err error) {
	s.at = r.inv.Now()
	if s.uptime, err = sysstat.Uptime(r.inv); err != nil {
		return s, err
	}
	if s.stat, err = sysstat.ReadStat(r.inv); err != nil {
		return s, err
	}
	if r.o.disk {
		s.disks, err = r.readDisks()
	}
	return s, err
}

// change holds what a device did in a report.
type change struct {
	counters
	centis uint64
	unit   *unit
	// members is the number of the devices of a group, or 1.
	members int
	has     has
}

// done returns the number of the finished requests.
func (c *change) done() uint64 {
	return c.kinds[reads].done + c.kinds[writes].done + c.kinds[discards].done
}

// ratio returns a / b, or 0 when b is 0.
func ratio(a, b uint64) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

// column is a column of the table of the disks.
type column struct {
	// head is the name in the text, and key in the JSON. UNIT stands for
	// the unit of the sizes.
	head, key string
	width     int
	kind      sysstat.Kind
	needs     has
	style     style
	value     func(c *change) float64
}

// style says how --human writes a number.
type style int

// The styles.
const (
	plain style = iota
	size
	total
	percent
)

// sizeRate returns the size of the requests of the kinds in a second.
func sizeRate(c *change, kinds ...int) float64 {
	n := uint64(0)
	for _, k := range kinds {
		n += c.kinds[k].sectors
	}
	return sysstat.Rate(n, c.centis) / float64(c.unit.sectors)
}

// sizeSum returns the size of the requests of the kinds in whole units.
func sizeSum(c *change, kinds ...int) float64 {
	n := uint64(0)
	for _, k := range kinds {
		n += c.kinds[k].sectors
	}
	return float64(n / c.unit.sectors)
}

// The columns that more than one table has.
var (
	tps = column{"tps", "tps", 9, sysstat.Count, 0, plain, func(c *change) float64 { return sysstat.Rate(c.done(), c.centis) }}
	aqu = column{"aqu-sz", "aqu-sz", 8, sysstat.Count, hasQueue, plain, func(c *change) float64 { return sysstat.Rate(c.queue, c.centis) / 1000 }}
	// A group shows the mean of its devices.
	util = column{"%util", "util", 7, sysstat.Load, hasBusy, percent, func(c *change) float64 {
		return sysstat.Rate(c.busy, c.centis) / 10 / float64(max(c.members, 1))
	}}
)

// basic returns the columns without -x.
func basic(short bool) []column {
	if short {
		return []column{
			tps,
			{"UNIT_read/s", "UNIT_read/s", 13, sysstat.Count, 0, size, func(c *change) float64 { return sizeRate(c, reads) }},
			{"UNIT_w+d/s", "UNIT_w+d/s", 13, sysstat.Count, 0, size, func(c *change) float64 { return sizeRate(c, writes, discards) }},
			{"UNIT_read", "UNIT_read", 11, sysstat.Count, 0, total, func(c *change) float64 { return sizeSum(c, reads) }},
			{"UNIT_w+d", "UNIT_w+d", 11, sysstat.Count, 0, total, func(c *change) float64 { return sizeSum(c, writes, discards) }},
		}
	}
	cols := []column{tps}
	for k, name := range []string{"read", "wrtn", "dscd"} {
		cols = append(cols, column{"UNIT_" + name + "/s", "UNIT_" + name + "/s", 13, sysstat.Count, needs(k, 0), size, func(c *change) float64 { return sizeRate(c, k) }})
	}
	for k, name := range []string{"read", "wrtn", "dscd"} {
		cols = append(cols, column{"UNIT_" + name, "UNIT_" + name, 11, sysstat.Count, needs(k, 0), total, func(c *change) float64 { return sizeSum(c, k) }})
	}
	return cols
}

// needs returns the counters h, with those of discards for the kind k.
func needs(k int, h has) has {
	if k == discards {
		return h | hasDiscards
	}
	return h
}

// extended returns the tables of the columns with -x. The report without
// --pretty has one line for all of them.
func extended(short bool) [][]column {
	if short {
		sum := func(c *change, f func(q requests) uint64) (n uint64) {
			for _, q := range c.kinds {
				n += f(q)
			}
			return n
		}
		return [][]column{{
			tps,
			{"UNIT/s", "UNIT/s", 10, sysstat.Count, 0, size, func(c *change) float64 { return sizeRate(c, reads, writes, discards) }},
			{"rqm/s", "rqm/s", 9, sysstat.Count, hasMerges, plain, func(c *change) float64 {
				return sysstat.Rate(sum(c, func(q requests) uint64 { return q.merged }), c.centis)
			}},
			{"await", "await", 8, sysstat.Count, hasQueue, plain, func(c *change) float64 {
				if c.has&hasTimes == 0 {
					return ratio(c.queue, c.done())
				}
				return ratio(sum(c, func(q requests) uint64 { return q.ticks }), c.done())
			}},
			{"areq-sz", "areq-sz", 9, sysstat.Count, 0, size, func(c *change) float64 {
				return ratio(sum(c, func(q requests) uint64 { return q.sectors }), c.done()) / 2
			}},
			aqu, util,
		}}
	}
	var tables [][]column
	for k, l := range []string{"r", "w", "d"} {
		tables = append(tables, []column{
			{l + "/s", l + "/s", 8, sysstat.Count, needs(k, 0), plain, func(c *change) float64 { return sysstat.Rate(c.kinds[k].done, c.centis) }},
			{l + "UNIT/s", l + "UNIT/s", 10, sysstat.Count, needs(k, 0), size, func(c *change) float64 { return sizeRate(c, k) }},
			{l + "rqm/s", l + "rqm/s", 9, sysstat.Count, needs(k, hasMerges), plain, func(c *change) float64 { return sysstat.Rate(c.kinds[k].merged, c.centis) }},
			{"%" + l + "rqm", l + "rqm", 7, sysstat.Merge, needs(k, hasMerges), percent, func(c *change) float64 {
				q := c.kinds[k]
				return sysstat.Percent(q.merged, q.merged+q.done)
			}},
			{l + "_await", l + "_await", 8, sysstat.Count, needs(k, hasTimes), plain, func(c *change) float64 { return ratio(c.kinds[k].ticks, c.kinds[k].done) }},
			{l + "areq-sz", l + "areq-sz", 9, sysstat.Count, needs(k, 0), size, func(c *change) float64 { return ratio(c.kinds[k].sectors, c.kinds[k].done) / 2 }},
		})
	}
	return append(tables, []column{
		{"f/s", "f/s", 8, sysstat.Count, hasFlushes, plain, func(c *change) float64 { return sysstat.Rate(c.flushes, c.centis) }},
		{"f_await", "f_await", 8, sysstat.Count, hasFlushes, plain, func(c *change) float64 { return ratio(c.flushTicks, c.flushes) }},
		aqu, util,
	})
}

// jsonOrder returns the order of the columns of -x in the JSON, by the place
// in the tables of extended.
func jsonOrder(tables [][]column) []column {
	if len(tables) == 1 {
		return tables[0]
	}
	last := tables[len(tables)-1]
	var cols []column
	for i := range tables[0] {
		for _, t := range tables[:numKinds] {
			cols = append(cols, t[i])
		}
		switch i {
		case 0:
			cols = append(cols, last[0])
		case 4:
			cols = append(cols, last[1])
		}
	}
	return append(cols, last[2:]...)
}

// write writes the report of the time from prev to cur.
func (r *report) write(prev, cur sample, lines []line) {
	centis := cur.uptime - min(prev.uptime, cur.uptime)
	sep := ""
	if r.o.JSON {
		if r.written {
			r.out.WriteString(",\n")
		}
		r.written = true
		r.out.WriteString("\t\t\t\t{\n")
	}
	if r.o.stamp {
		if at := r.o.Time(r.inv, cur.at, true); r.o.JSON {
			fmt.Fprintf(r.out, "\t\t\t\t\t\"timestamp\": \"%s\"", at)
			sep = ",\n"
		} else {
			r.out.WriteString(at + "\n")
		}
	}
	if r.o.cpu {
		r.out.WriteString(sep)
		if r.o.JSON {
			sep = ",\n"
		}
		r.writeCPU(cur.stat.Total.Since(prev.stat.Total))
	}
	if r.o.disk {
		r.out.WriteString(sep)
		r.writeDisks(lines, cur.disks.has, centis)
	}
	if r.o.JSON {
		r.out.WriteString("\n\t\t\t\t}")
	} else {
		r.out.WriteString("\n\n")
	}
}

// writeCPU writes the use of all processors.
func (r *report) writeCPU(t sysstat.Times, sum uint64) {
	cols := []struct {
		head, key string
		n         uint64
		kind      sysstat.Kind
	}{
		{"%user", "user", t[sysstat.User], sysstat.Load},
		{"%nice", "nice", t[sysstat.Nice], sysstat.Load},
		{"%system", "system", t[sysstat.System] + t[sysstat.IRQ] + t[sysstat.SoftIRQ], sysstat.Load},
		{"%iowait", "iowait", t[sysstat.IOWait], sysstat.Load},
		{"%steal", "steal", t[sysstat.Steal], sysstat.Load},
		{"%idle", "idle", t[sysstat.Idle], sysstat.Rest},
	}
	if r.o.JSON {
		r.out.WriteString("\t\t\t\t\t\"avg-cpu\":  {")
		for i, c := range cols {
			if i > 0 {
				r.out.WriteString(", ")
			}
			fmt.Fprintf(r.out, "\"%s\": %.*f", c.key, r.o.Decimals, sysstat.Percent(c.n, sum))
		}
		r.out.WriteString("}")
		return
	}
	r.out.WriteString("avg-cpu:")
	for i, c := range cols {
		fmt.Fprintf(r.out, " %*s", min(6+i, 7), c.head)
	}
	r.out.WriteString("\n       ")
	for _, c := range cols {
		r.number(sysstat.Percent(c.n, sum), 8, c.kind, percent)
	}
	r.out.WriteString("\n\n")
}

// writeDisks writes the tables of the disks.
func (r *report) writeDisks(lines []line, has has, centis uint64) {
	tables := [][]column{basic(r.o.short)}
	if r.o.extended {
		tables = extended(r.o.short)
		if r.o.JSON {
			tables = [][]column{jsonOrder(tables)}
		} else if !r.o.pretty || r.o.compact {
			var all []column
			for _, t := range tables {
				all = append(all, t...)
			}
			tables = [][]column{all}
		}
	}
	unit := r.o.unit
	if r.o.human {
		// --human starts from kilobytes with each unit.
		unit = kilobytes
	}
	var changes []change
	var shown []string
	for _, l := range lines {
		c := change{centis: centis, unit: unit, members: 1, has: has, counters: l.since(r.last[l.name])}
		name := r.shown(l.name)
		if l.members != nil {
			var cur, prev counters
			for _, d := range l.members {
				cur, prev = cur.add(d.counters), prev.add(r.last[d.name])
			}
			c.counters, c.members = cur.since(prev), len(l.members)+l.idle
			name = " " + l.name
		}
		if r.o.active && c.unused() {
			continue
		}
		changes, shown = append(changes, c), append(shown, sysstat.Clean(name))
	}
	if r.o.JSON {
		r.writeJSON(tables[0], shown, changes, has)
		return
	}
	for i, t := range tables {
		if i > 0 {
			r.out.WriteString("\n")
		}
		if !r.o.pretty {
			fmt.Fprintf(r.out, "%-13s", "Device")
		}
		for _, c := range t {
			if c.needs&^has == 0 {
				fmt.Fprintf(r.out, " %*s", c.width-1, r.head(c.head))
			}
		}
		if r.o.pretty {
			r.out.WriteString(" Device")
		}
		r.out.WriteString("\n")
		for j := range changes {
			if !r.o.pretty {
				r.out.WriteString(r.colors.Item(fmt.Sprintf("%-13s", shown[j])))
			}
			for _, c := range t {
				if c.needs&^has == 0 {
					r.number(c.value(&changes[j]), c.width, c.kind, c.style)
				}
			}
			if r.o.pretty {
				r.out.WriteString(r.colors.Item(" " + shown[j]))
			}
			r.out.WriteString("\n")
		}
	}
}

// head returns the name of a column with the unit of the sizes.
func (r *report) head(s string) string {
	name := r.o.unit.name
	if r.o.extended && r.o.unit == blocks {
		name = "sec"
	}
	return strings.ReplaceAll(s, "UNIT", name)
}

// writeJSON writes the table of the disks as JSON.
func (r *report) writeJSON(cols []column, shown []string, changes []change, has has) {
	r.out.WriteString("\t\t\t\t\t\"disk\": [\n")
	for i := range changes {
		if i > 0 {
			r.out.WriteString(",\n")
		}
		fmt.Fprintf(r.out, "\t\t\t\t\t\t{\"disk_device\": %s", sysstat.Quote(shown[i]))
		for _, c := range cols {
			if c.needs&^has != 0 {
				continue
			}
			dec := r.o.Decimals
			if c.style == total {
				dec = 0
			}
			fmt.Fprintf(r.out, ", \"%s\": %.*f", r.head(c.key), dec, c.value(&changes[i]))
		}
		r.out.WriteString("}")
	}
	r.out.WriteString("\n\t\t\t\t\t]")
}

// letters holds the units of --human, from kilobytes.
const letters = "kMGTPE"

// number writes the number v in a column of width characters.
func (r *report) number(v float64, width int, kind sysstat.Kind, s style) {
	dec := r.o.Decimals
	if s == total {
		dec = 0
	}
	suffix := ""
	if r.o.human && s != plain {
		width--
		dec = min(r.o.Decimals, 1)
		if s == percent {
			suffix = "%"
		} else {
			step := 0
			for v >= 1024 && step < len(letters)-1 {
				v /= 1024
				step++
			}
			suffix = letters[step : step+1]
		}
	}
	r.out.WriteString(r.colors.Number(r.numbers.Swap(fmt.Sprintf(" %*.*f", width-1, dec, v)), v, kind) + suffix)
}
