// Package vmstat is the applet vmstat, which follows vmstat of procps-ng
// (D47, D51). It reads /proc/stat, /proc/meminfo, /proc/vmstat,
// /proc/diskstats and /proc/slabinfo through the part Procs of the host.
package vmstat

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/ptrsort"
	"github.com/xo/ox"
)

// Vmstat is the applet vmstat.
var Vmstat = &applet.Command{Name: "vmstat", Run: run}

// The modes of vmstat. A second flag of a mode is a usage error.
const (
	modeVM = iota
	modeDisk
	modeDiskSum
	modePartition
	modeSlab
	modeStats
)

// defaultHeight is the number of rows between two headers when the
// standard output is not a terminal.
const defaultHeight = 21

// options holds what the flags ask for.
type options struct {
	mode      int
	active    bool
	oneHeader bool
	wide      bool
	stamp     bool
	noFirst   bool
	partition string
	// unit is the divisor of a size in bytes, and unitName its letter.
	unit     uint64
	unitName string
}

// run runs vmstat.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{unit: 1024, unitName: "K"}
	forks := false
	conflict := false
	setMode := func(m int) func(*ox.Context) error {
		return func(*ox.Context) error {
			if o.mode != modeVM {
				conflict = true
			}
			o.mode = m
			return nil
		}
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "show the use of memory, processors and disks",
		Operands:     "[DELAY [COUNT]]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("active", "show the active and inactive memory", ox.Short("a"), ox.Bind(&o.active)).
			Bool("forks", "show the number of forks since boot", ox.Short("f"), ox.Bind(&forks)).
			Hook("slabs", "show the caches of the slab allocator", setMode(modeSlab), ox.Short("m")).
			Bool("one-header", "show the header only once", ox.Short("n"), ox.Bind(&o.oneHeader)).
			Hook("stats", "show a table of counters of events", setMode(modeStats), ox.Short("s")).
			Hook("disk", "show the counters of each disk", setMode(modeDisk), ox.Short("d")).
			Hook("disk-sum", "show the sums of the counters of the disks", setMode(modeDiskSum), ox.Short("D")).
			Var("partition", "show the counters of the partition DEV", ox.HookT, ox.Short("p"), ox.Spec("DEV"), ox.Default(func(c *ox.Context, s string) error {
				o.partition = strings.TrimPrefix(s, "/dev/")
				return setMode(modePartition)(c)
			})).
			Var("unit", "show sizes in the unit CHAR: k, K, m or M", ox.HookT, ox.Short("S"), ox.Spec("CHAR"), ox.Default(func(_ *ox.Context, s string) error {
				switch s {
				case "k":
					o.unit = 1000
				case "K":
					o.unit = 1024
				case "m":
					o.unit = 1000 * 1000
				case "M":
					o.unit = 1024 * 1024
				default:
					inv.Errorf("-S requires k, K, m or M (default is KiB)")
					return &applet.Stop{Status: 1}
				}
				o.unitName = s
				return nil
			})).
			Bool("wide", "show wide columns", ox.Short("w"), ox.Bind(&o.wide)).
			Bool("timestamp", "show the time of each line", ox.Short("t"), ox.Bind(&o.stamp)).
			Bool("no-first", "skip the first line, which shows the averages since boot", ox.Short("y"), ox.Bind(&o.noFirst)),
	})
	if !ok {
		return res
	}
	v := &vm{ctx: ctx, inv: inv, o: o, out: bufio.NewWriter(inv.Stdout)}
	if forks {
		st := v.readStat()
		fmt.Fprintf(v.out, "%13d forks\n", st.num("processes"))
		return v.flush()
	}
	if conflict || len(operands) > 2 {
		return inv.Usage(1, "")
	}
	delay, count := int64(0), int64(1)
	if len(operands) > 0 {
		n, ok := parseNumber(inv, operands[0])
		if !ok {
			return applet.Exit(1)
		}
		if n < 1 {
			inv.Errorf("delay must be positive integer")
			return applet.Exit(1)
		}
		delay, count = n, -1
	}
	if len(operands) > 1 {
		n, ok := parseNumber(inv, operands[1])
		if !ok {
			return applet.Exit(1)
		}
		count = max(n, 1)
	}
	var err error
	switch o.mode {
	case modeStats:
		v.stats()
	case modeDisk:
		err = v.disks(delay, count)
	case modeDiskSum:
		v.diskSum()
	case modePartition:
		err = v.partitionStats(delay, count)
	case modeSlab:
		err = v.slabs(delay, count)
	default:
		err = v.report(delay, count)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			_ = v.out.Flush()
			return applet.Canceled(ctx)
		}
		if res, ok := err.(*writeError); ok {
			return inv.WriteError(res.err)
		}
		_ = v.out.Flush()
		inv.Errorf("%s", err.Error())
		return applet.Exit(1)
	}
	return v.flush()
}

// writeError is a failed write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// parseNumber reads the delay or the count, as strtol_or_err of util-linux
// reads it.
func parseNumber(inv *applet.Invocation, s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			inv.Errorf("failed to parse argument: '%s': Numerical result out of range", s)
		} else {
			inv.Errorf("failed to parse argument: '%s'", s)
		}
		return 0, false
	}
	return n, true
}

// vm holds a run of vmstat.
type vm struct {
	ctx context.Context
	inv *applet.Invocation
	o   options
	out *bufio.Writer
}

// flush writes what v holds, and returns the result of vmstat.
func (v *vm) flush() applet.Result {
	if err := v.out.Flush(); err != nil {
		return v.inv.WriteError(err)
	}
	return applet.Exit(0)
}

// wait flushes the output and sleeps for delay seconds.
func (v *vm) wait(delay int64) error {
	if err := v.out.Flush(); err != nil {
		return &writeError{err}
	}
	return v.inv.Sleep(v.ctx, time.Duration(delay)*time.Second)
}

// table is a file of /proc of the form "name value...", by name.
type table map[string][]uint64

// num returns the first value of name in t, or 0.
func (t table) num(name string) uint64 {
	if vals := t[name]; len(vals) > 0 {
		return vals[0]
	}
	return 0
}

// readFile returns the file name of /proc, or nil.
func (v *vm) readFile(name string) []byte {
	if v.inv.Host.Procs == nil {
		return nil
	}
	buf, _ := v.inv.Host.Procs.ReadFile(0, name)
	return buf
}

// readTable reads the file name of /proc as a table. A name may end in
// ":", which readTable drops.
func (v *vm) readTable(name string) table {
	t := make(table)
	for _, line := range strings.Split(string(v.readFile(name)), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		var vals []uint64
		for _, s := range f[1:] {
			n, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				break
			}
			vals = append(vals, n)
		}
		t[strings.TrimSuffix(f[0], ":")] = vals
	}
	return t
}

// readStat reads /proc/stat.
func (v *vm) readStat() table {
	return v.readTable("stat")
}

// sample is what one line of vmstat shows, before the rates.
type sample struct {
	running, blocked                      uint64
	swpd, free, buff, cache, inact, act   uint64
	pswpin, pswpout, pgpgin, pgpgout      uint64
	intr, ctxt                            uint64
	user, sys, idle, iowait, steal, guest uint64
	uptime                                float64
}

// take reads a sample.
func (v *vm) take() sample {
	st, mem, vms := v.readStat(), v.readTable("meminfo"), v.readTable("vmstat")
	cpu := st["cpu"]
	for len(cpu) < 10 {
		cpu = append(cpu, 0)
	}
	s := sample{
		running: st.num("procs_running"), blocked: st.num("procs_blocked"),
		swpd: mem.num("SwapTotal") - min(mem.num("SwapFree"), mem.num("SwapTotal")),
		free: mem.num("MemFree"), buff: mem.num("Buffers"),
		cache: mem.num("Cached") + mem.num("SReclaimable"),
		inact: mem.num("Inactive"), act: mem.num("Active"),
		pswpin: vms.num("pswpin"), pswpout: vms.num("pswpout"),
		pgpgin: vms.num("pgpgin"), pgpgout: vms.num("pgpgout"),
		intr: st.num("intr"), ctxt: st.num("ctxt"),
		user: cpu[0] + cpu[1] - cpu[8] - cpu[9], sys: cpu[2] + cpu[5] + cpu[6], idle: cpu[3], iowait: cpu[4],
		steal: cpu[7], guest: cpu[8] + cpu[9],
	}
	if f := strings.Fields(string(v.readFile("uptime"))); len(f) > 0 {
		s.uptime, _ = strconv.ParseFloat(f[0], 64)
	}
	return s
}

// size returns the size kb, in kilobytes, in the unit of -S, through a
// double as procps computes it.
func (v *vm) size(kb uint64) uint64 {
	f := float64(kb) * 1024 / float64(v.o.unit)
	if f >= 1<<64 {
		// C gives 0 for a double past 64 bits on x86-64.
		return 0
	}
	return uint64(f)
}

// available returns MemAvailable of mem, or MemFree when MemAvailable is 0
// or past MemTotal, as procps reads it.
func available(mem table) uint64 {
	if a := mem.num("MemAvailable"); a > 0 && a <= mem.num("MemTotal") {
		return a
	}
	return mem.num("MemFree")
}

// pageKB is the size of a page in kilobytes, which /proc/vmstat counts
// swaps in.
const pageKB = 4

// field is a number of a line and the width of its column.
type field struct {
	n     uint64
	width int
}

// line writes the fields, each after a space but the first. A number wider
// than its column pushes the next columns right, and the next columns
// shrink to take the push back, as procps does.
func line(w io.StringWriter, fields []field) {
	debt := 0
	for i, f := range fields {
		if i > 0 {
			w.WriteString(" ")
		}
		s := strconv.FormatUint(f.n, 10)
		width := max(f.width-debt, 0)
		if len(s) < width {
			s = strings.Repeat(" ", width-len(s)) + s
		}
		debt = max(debt+len(s)-f.width, 0)
		w.WriteString(s)
	}
}

// percent returns 100 n / total, rounded.
func percent(n, total uint64) uint64 {
	return (100*n + total/2) / total
}

// header writes the two lines of the header.
func (v *vm) header() {
	w := v.out
	if v.o.wide {
		w.WriteString("--procs-- -----------------------memory---------------------- ---swap-- -----io---- -system-- ----------cpu----------")
	} else {
		w.WriteString("procs -----------memory---------- ---swap-- -----io---- -system-- -------cpu-------")
	}
	if v.o.stamp {
		w.WriteString(" -----timestamp-----")
	}
	w.WriteString("\n")
	switch {
	case v.o.wide && v.o.active:
		w.WriteString("   r    b         swpd         free        inact       active   si   so    bi    bo   in   cs  us  sy  id  wa  st  gu")
	case v.o.wide:
		w.WriteString("   r    b         swpd         free         buff        cache   si   so    bi    bo   in   cs  us  sy  id  wa  st  gu")
	case v.o.active:
		w.WriteString(" r  b   swpd   free  inact active   si   so    bi    bo   in   cs us sy id wa st gu")
	default:
		w.WriteString(" r  b   swpd   free   buff  cache   si   so    bi    bo   in   cs us sy id wa st gu")
	}
	if v.o.stamp {
		fmt.Fprintf(w, " %19s", v.now().Format("MST"))
	}
	w.WriteString("\n")
}

// now returns the time of the clock of the host, in the zone of TZ.
func (v *vm) now() time.Time {
	return v.inv.Now().In(v.inv.Zone())
}

// height returns the number of lines between two headers.
func (v *vm) height() int {
	if terms := v.inv.Host.Terms; terms != nil {
		if ws, err := terms.Size(v.inv.Stdout); err == nil && ws.Rows > 3 {
			return int(ws.Rows) - 3
		}
	}
	return defaultHeight
}

// report writes the lines of the processes, the memory and the processors:
// the averages since boot, and then the changes over each delay.
func (v *vm) report(delay, count int64) error {
	height := v.height()
	v.header()
	prev := v.take()
	widths := []int{2, 2, 6, 6, 6, 6, 4, 4, 5, 5, 4, 4, 2, 2, 2, 2, 2, 2}
	if v.o.wide {
		widths = []int{4, 4, 12, 12, 12, 12, 4, 4, 5, 5, 4, 4, 3, 3, 3, 3, 3, 3}
	}
	write := func(cur sample, first bool) {
		var si, so, bi, bo, in, cs uint64
		var dcpu [6]uint64
		cpu := [6]uint64{cur.user, cur.sys, cur.idle, cur.iowait, cur.steal, cur.guest}
		old := [6]uint64{prev.user, prev.sys, prev.idle, prev.iowait, prev.steal, prev.guest}
		total := uint64(0)
		for i := range cpu {
			if first {
				dcpu[i] = cpu[i]
			} else {
				dcpu[i] = cpu[i] - min(old[i], cpu[i])
			}
			total += dcpu[i]
		}
		if total == 0 {
			total, dcpu[2] = 1, 1
		}
		if first {
			up := cur.uptime
			if up <= 0 {
				up = 1
			}
			si = uint64(float64(v.size(cur.pswpin*pageKB)) / up)
			so = uint64(float64(v.size(cur.pswpout*pageKB)) / up)
			bi = uint64(float64(cur.pgpgin) / up)
			bo = uint64(float64(cur.pgpgout) / up)
			in = uint64(float64(cur.intr) / up)
			cs = cur.ctxt / total
		} else {
			d := float64(max(delay, 1))
			delta := func(a, b uint64) float64 { return float64(a - min(a, b)) }
			si = uint64(float64(v.size(uint64(delta(cur.pswpin, prev.pswpin))*pageKB)) / d)
			so = uint64(float64(v.size(uint64(delta(cur.pswpout, prev.pswpout))*pageKB)) / d)
			bi = uint64(delta(cur.pgpgin, prev.pgpgin) / d)
			bo = uint64(delta(cur.pgpgout, prev.pgpgout) / d)
			in = uint64(delta(cur.intr, prev.intr) / d)
			cs = uint64(delta(cur.ctxt, prev.ctxt) / d)
		}
		mem3, mem4 := cur.buff, cur.cache
		if v.o.active {
			mem3, mem4 = cur.inact, cur.act
		}
		running := cur.running
		if running > 0 {
			running--
		}
		// procps keeps the rates in 32 bits.
		u32 := func(n uint64) uint64 { return uint64(uint32(n)) }
		vals := []uint64{
			running, cur.blocked, v.size(cur.swpd), v.size(cur.free), v.size(mem3), v.size(mem4),
			u32(si), u32(so), u32(bi), u32(bo), u32(in), u32(cs),
			percent(dcpu[0], total), percent(dcpu[1], total), percent(dcpu[2], total),
			percent(dcpu[3], total), percent(dcpu[4], total), percent(dcpu[5], total),
		}
		fields := make([]field, len(vals))
		for i := range vals {
			fields[i] = field{vals[i], widths[i]}
		}
		line(v.out, fields)
		if v.o.stamp {
			fmt.Fprintf(v.out, " %s", v.now().Format("2006-01-02 15:04:05"))
		}
		v.out.WriteString("\n")
	}
	if !v.o.noFirst {
		write(prev, true)
		count--
	} else if count == 1 && delay == 0 {
		// -y without a delay shows the changes since the first sample.
		write(v.take(), false)
		return nil
	}
	rows := 1
	for count != 0 {
		if err := v.wait(delay); err != nil {
			return err
		}
		cur := v.take()
		if !v.o.oneHeader && rows%height == 0 {
			v.header()
		}
		write(cur, false)
		prev = cur
		rows++
		if count > 0 {
			count--
		}
	}
	return nil
}

// stats writes the table of counters of -s.
func (v *vm) stats() {
	w := v.out
	st, mem, vms := v.readStat(), v.readTable("meminfo"), v.readTable("vmstat")
	size := v.size
	u := v.o.unitName
	total := mem.num("MemTotal")
	swapTotal, swapFree := mem.num("SwapTotal"), mem.num("SwapFree")
	for _, r := range []struct {
		n    uint64
		name string
	}{
		{size(total), "total memory"},
		{size(total - available(mem)), "used memory"},
		{size(mem.num("Active")), "active memory"},
		{size(mem.num("Inactive")), "inactive memory"},
		{size(mem.num("MemFree")), "free memory"},
		{size(mem.num("Buffers")), "buffer memory"},
		{size(mem.num("Cached") + mem.num("SReclaimable")), "swap cache"},
		{size(swapTotal), "total swap"},
		{size(swapTotal - min(swapFree, swapTotal)), "used swap"},
		{size(swapFree), "free swap"},
	} {
		fmt.Fprintf(w, "%13d %s %s\n", r.n, u, r.name)
	}
	cpu := st["cpu"]
	for len(cpu) < 10 {
		cpu = append(cpu, 0)
	}
	for i, name := range []string{
		"non-nice user cpu ticks", "nice user cpu ticks", "system cpu ticks", "idle cpu ticks",
		"IO-wait cpu ticks", "IRQ cpu ticks", "softirq cpu ticks", "stolen cpu ticks",
		"non-nice guest cpu ticks", "nice guest cpu ticks",
	} {
		fmt.Fprintf(w, "%13d %s\n", cpu[i], name)
	}
	for _, r := range []struct {
		n    uint64
		name string
	}{
		{vms.num("pgpgin"), "K paged in"},
		{vms.num("pgpgout"), "K paged out"},
		{vms.num("pswpin"), "pages swapped in"},
		{vms.num("pswpout"), "pages swapped out"},
		{vms.num("pgalloc_dma"), "pages alloc in dma"},
		{vms.num("pgalloc_dma32"), "pages alloc in dma32"},
		{vms.num("pgalloc_high"), "pages alloc in high"},
		{vms.num("pgalloc_movable"), "pages alloc in movable"},
		{vms.num("pgalloc_normal"), "pages alloc in normal"},
		{vms.num("pgfree"), "pages free"},
		{st.num("intr"), "interrupts"},
		{st.num("ctxt"), "CPU context switches"},
		{st.num("btime"), "boot time"},
		{st.num("processes"), "forks"},
	} {
		fmt.Fprintf(w, "%13d %s\n", r.n, r.name)
	}
}

// disk is one line of /proc/diskstats.
type disk struct {
	name string
	// stats holds the counters after the name: reads, merged reads,
	// sectors read, milliseconds of reading, and the same for writes,
	// then the requests in progress, the milliseconds of I/O and the
	// weighted milliseconds.
	stats  [11]uint64
	isDisk bool
}

// readDisks reads /proc/diskstats. A disk is a name that /sys/block holds.
// The other names are partitions.
func (v *vm) readDisks() []disk {
	var disks []disk
	for _, l := range strings.Split(string(v.readFile("diskstats")), "\n") {
		f := strings.Fields(l)
		if len(f) < 14 {
			continue
		}
		d := disk{name: f[2]}
		for i := range d.stats {
			d.stats[i], _ = strconv.ParseUint(f[3+i], 10, 64)
		}
		if _, err := v.inv.Stat("/sys/block/" + d.name); err == nil {
			d.isDisk = true
		}
		disks = append(disks, d)
	}
	return disks
}

// disks writes the counters of each disk.
func (v *vm) disks(delay, count int64) error {
	w := v.out
	for {
		if v.o.wide {
			w.WriteString("disk- -------------------reads------------------- -------------------writes------------------ ------IO-------\n")
			w.WriteString("          total    merged     sectors          ms     total    merged     sectors          ms     cur     sec\n")
		} else {
			w.WriteString("disk- ------------reads------------ ------------writes----------- -----IO------\n")
			w.WriteString("       total merged sectors      ms  total merged sectors      ms    cur    sec\n")
		}
		for _, d := range v.readDisks() {
			if !d.isDisk {
				continue
			}
			s := d.stats
			if v.o.wide {
				fmt.Fprintf(w, "%-5s %9d %9d %11d %11d %9d %9d %11d %11d %7d %7d\n", d.name,
					s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9]/1000)
			} else {
				fmt.Fprintf(w, "%-5s %6d %6d %7d %7d %6d %6d %7d %7d %6d %6d\n", d.name,
					s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9]/1000)
			}
		}
		if count--; count == 0 {
			return nil
		}
		if err := v.wait(delay); err != nil {
			return err
		}
	}
}

// diskSum writes the sums of the counters of the disks.
func (v *vm) diskSum() {
	var disks, parts uint64
	var sum [11]uint64
	for _, d := range v.readDisks() {
		if !d.isDisk {
			parts++
			continue
		}
		disks++
		for i, n := range d.stats {
			if i >= 9 {
				n /= 1000
			}
			sum[i] += n
		}
	}
	w := v.out
	fmt.Fprintf(w, "%13d disks\n", disks)
	fmt.Fprintf(w, "%13d partitions\n", parts)
	for i, name := range []string{
		"total reads", "merged reads", "read sectors", "milli reading", "writes", "merged writes",
		"written sectors", "milli writing", "inprogress IO", "milli spent IO", "milli weighted IO",
	} {
		fmt.Fprintf(w, "%13d %s\n", sum[i], name)
	}
}

// partitionStats writes the counters of the partition of -p.
func (v *vm) partitionStats(delay, count int64) error {
	w := v.out
	fmt.Fprintf(w, "%-10s %10s %17s %11s %17s\n", v.o.partition, "reads", "read sectors", "writes", "requested writes")
	for {
		i := slices.IndexFunc(v.readDisks(), func(d disk) bool { return d.name == v.o.partition })
		if i < 0 {
			w.Reset(v.inv.Stdout)
			return fmt.Errorf("Disk/Partition %s not found", v.o.partition)
		}
		d := v.readDisks()[i]
		fmt.Fprintf(w, "%21d %17d %11d %17d\n", d.stats[0], d.stats[2], d.stats[4], d.stats[6])
		if count--; count == 0 {
			return nil
		}
		if err := v.wait(delay); err != nil {
			return err
		}
	}
}

// slabs writes the caches of /proc/slabinfo, by name.
func (v *vm) slabs(delay, count int64) error {
	w := v.out
	for {
		procs := v.inv.Host.Procs
		if procs == nil {
			return errors.New("Unable to create slabinfo structure: " + applet.ErrorText(errors.ErrUnsupported))
		}
		buf, err := procs.ReadFile(0, "slabinfo")
		if err != nil {
			return errors.New("Unable to create slabinfo structure: " + applet.ErrorText(err))
		}
		type slab struct {
			name                   string
			active, num, size, per uint64
		}
		var list []slab
		for _, l := range strings.Split(string(buf), "\n") {
			f := strings.Fields(l)
			if len(f) < 6 || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "slabinfo") {
				continue
			}
			s := slab{name: f[0]}
			s.active, _ = strconv.ParseUint(f[1], 10, 64)
			s.num, _ = strconv.ParseUint(f[2], 10, 64)
			s.size, _ = strconv.ParseUint(f[3], 10, 64)
			s.per, _ = strconv.ParseUint(f[4], 10, 64)
			list = append(list, s)
		}
		ptrsort.Func(list, func(a, b *slab) int { return strings.Compare(a.name, b.name) })
		w.WriteString("Cache                       Num  Total   Size  Pages\n")
		for _, s := range list {
			fmt.Fprintf(w, "%-24.24s %6d %6d %6d %6d\n", s.name, s.active, s.num, s.size, s.per)
		}
		if count--; count == 0 {
			return nil
		}
		if err := v.wait(delay); err != nil {
			return err
		}
		w.WriteString("\n")
	}
}
