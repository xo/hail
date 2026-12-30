// Package free is the applet free, which follows free of procps-ng (D47,
// D51). It writes the use of memory and swap from /proc/meminfo, through
// the part Procs of the host.
package free

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Free is the applet free.
var Free = &applet.Command{Name: "free", Run: run}

// options holds what the flags of free ask for.
type options struct {
	// shift is the power of 1024, or of 1000 with si, of the unit, from
	// 0 for bytes. human writes each value in the unit that fits it.
	shift int
	si    bool
	human bool
	// numbers gives the decimal sign of human.
	numbers   numeric.Locale
	lohi      bool
	line      bool
	total     bool
	committed bool
	wide      bool
	seconds   time.Duration
	count     int64
}

// run runs free.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{shift: 1, count: -1}
	unit := func(shift int, si bool) func(*ox.Context) {
		return func(*ox.Context) { o.shift, o.si, o.human = shift, si, false }
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "write the use of memory and swap",
		VersionShort: "V",
		Flags: ox.Flags().
			Hook("bytes", "write in bytes", unit(0, false), ox.Short("b")).
			Hook("kilo", "write in kilobytes", unit(1, true)).
			Hook("mega", "write in megabytes", unit(2, true)).
			Hook("giga", "write in gigabytes", unit(3, true)).
			Hook("tera", "write in terabytes", unit(4, true)).
			Hook("peta", "write in petabytes", unit(5, true)).
			Hook("kibi", "write in kibibytes, the default", unit(1, false), ox.Short("k")).
			Hook("mebi", "write in mebibytes", unit(2, false), ox.Short("m")).
			Hook("gibi", "write in gibibytes", unit(3, false), ox.Short("g")).
			Hook("tebi", "write in tebibytes", unit(4, false)).
			Hook("pebi", "write in pebibytes", unit(5, false)).
			Bool("human", "write each value in a unit that fits it", ox.Short("h"), ox.Bind(&o.human)).
			Bool("si", "use powers of 1000, not 1024", ox.Bind(&o.si)).
			Bool("lohi", "write the low and the high memory", ox.Short("l"), ox.Bind(&o.lohi)).
			Bool("line", "write everything on one line", ox.Short("L"), ox.Bind(&o.line)).
			Bool("total", "write the sum of memory and swap", ox.Short("t"), ox.Bind(&o.total)).
			Bool("committed", "write the committed memory and its limit", ox.Short("v"), ox.Bind(&o.committed)).
			Var("seconds", "write again every N seconds", ox.HookT, ox.Short("s"), ox.Spec("N"), ox.Default(func(_ *ox.Context, s string) error {
				d, err := seconds(s)
				if err != nil {
					inv.Errorf("%s", err)
					return &applet.Stop{Status: 1}
				}
				o.seconds = d
				return nil
			})).
			Var("count", "write N times, then exit", ox.HookT, ox.Short("c"), ox.Spec("N"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := strconv.ParseInt(s, 10, 64)
				switch {
				case err != nil && !errors.Is(err, strconv.ErrRange):
					inv.Errorf("failed to parse count argument: '%s'", s)
					return &applet.Stop{Status: 1}
				case err != nil || n < 1:
					inv.Errorf("failed to parse count argument: '%s': Numerical result out of range", s)
					return &applet.Stop{Status: 1}
				}
				o.count = n
				return nil
			})).
			Bool("wide", "write the buffers and the cache apart", ox.Short("w"), ox.Bind(&o.wide)),
	})
	if !ok {
		return res
	}
	if o.human {
		o.numbers = inv.Numbers()
	}
	if len(operands) > 0 {
		return inv.Usage(1, "")
	}
	out := bufio.NewWriter(inv.Stdout)
	if o.count > 0 && o.seconds == 0 {
		o.seconds = time.Second
	}
	for n := int64(1); ; n++ {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		m, err := read(inv)
		if err != nil {
			inv.Errorf("cannot read /proc/meminfo: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
		write(out, &o, m)
		if err := out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		if o.seconds == 0 || o.count > 0 && n >= o.count {
			return applet.Exit(0)
		}
		if !o.line {
			out.WriteString("\n")
		}
		if err := inv.Sleep(ctx, o.seconds); err != nil {
			return applet.Canceled(ctx)
		}
	}
}

// seconds reads the interval of -s: digits with an optional fraction after a
// point or a comma, above 0.
func seconds(s string) (time.Duration, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if t == "" || strings.Trim(t, "+-0123456789.,") != "" || strings.Count(t, ".")+strings.Count(t, ",") > 1 {
		return 0, fmt.Errorf("seconds argument failed: '%s': Invalid argument", s)
	}
	v, err := strconv.ParseFloat(strings.Replace(t, ",", ".", 1), 64)
	if err != nil {
		return 0, fmt.Errorf("seconds argument failed: '%s': Invalid argument", s)
	}
	if v <= 0 || v > float64(math.MaxInt32) {
		return 0, fmt.Errorf("seconds argument `%s' is not positive number", s)
	}
	return time.Duration(v * float64(time.Second)), nil
}

// meminfo holds the fields of /proc/meminfo, in kibibytes.
type meminfo map[string]uint64

// read reads /proc/meminfo.
func read(inv *applet.Invocation) (meminfo, error) {
	if inv.Host.Procs == nil {
		return nil, errors.ErrUnsupported
	}
	buf, err := inv.Host.Procs.ReadFile(0, "meminfo")
	if err != nil {
		return nil, err
	}
	m := make(meminfo)
	for _, line := range strings.Split(string(buf), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) > 0 {
			n, _ := strconv.ParseUint(f[0], 10, 64)
			m[k] = n
		}
	}
	return m, nil
}

// sub returns a less b, or 0 when b is larger.
func sub(a, b uint64) uint64 {
	if b > a {
		return 0
	}
	return a - b
}

// write writes one report of the memory m.
func write(out *bufio.Writer, o *options, m meminfo) {
	total, free := m["MemTotal"], m["MemFree"]
	buffers := m["Buffers"]
	cache := m["Cached"] + m["SReclaimable"]
	avail, ok := m["MemAvailable"]
	if !ok {
		avail = free
	}
	if avail > total {
		avail = total
	}
	used := sub(total, avail)
	swapTotal, swapFree := m["SwapTotal"], m["SwapFree"]
	swapUsed := sub(swapTotal, swapFree)
	f := func(kib uint64) string { return o.format(kib) }
	if o.line {
		fmt.Fprintf(out, "SwapUse %11s CachUse %11s  MemUse %11s MemFree %11s \n", f(swapUsed), f(buffers+cache), f(used), f(free))
		return
	}
	if o.wide {
		row(out, "", "total", "used", "free", "shared", "buffers", "cache", "available")
		row(out, "Mem:", f(total), f(used), f(free), f(m["Shmem"]), f(buffers), f(cache), f(avail))
	} else {
		row(out, "", "total", "used", "free", "shared", "buff/cache", "available")
		row(out, "Mem:", f(total), f(used), f(free), f(m["Shmem"]), f(buffers+cache), f(avail))
	}
	if o.lohi {
		lowTotal, lowFree := total, free
		if v, ok := m["LowTotal"]; ok {
			lowTotal, lowFree = v, m["LowFree"]
		}
		highTotal, highFree := m["HighTotal"], m["HighFree"]
		row(out, "Low:", f(lowTotal), f(sub(lowTotal, lowFree)), f(lowFree))
		row(out, "High:", f(highTotal), f(sub(highTotal, highFree)), f(highFree))
	}
	row(out, "Swap:", f(swapTotal), f(swapUsed), f(swapFree))
	if o.total {
		row(out, "Total:", f(total+swapTotal), f(used+swapUsed), f(free+swapFree))
	}
	if o.committed {
		limit, committed := m["CommitLimit"], m["Committed_AS"]
		// free subtracts in bytes without a sign, so a commit over the
		// limit wraps.
		left := (limit*1024 - committed*1024) / 1024
		row(out, "Comm:", f(limit), f(committed), f(left))
	}
}

// format writes the value kib, in kibibytes, in the unit of o.
func (o *options) format(kib uint64) string {
	bytes := kib * 1024
	if o.human {
		return o.numbers.Swap(human(bytes, o.si))
	}
	base := uint64(1024)
	if o.si {
		base = 1000
	}
	v := bytes
	for i := 0; i < o.shift; i++ {
		v /= base
	}
	return strconv.FormatUint(v, 10)
}

// human writes bytes in the largest unit in which the value is at least 1:
// one decimal below 10, and no decimals above.
func human(bytes uint64, si bool) string {
	base := 1024.0
	units := []string{"Ki", "Mi", "Gi", "Ti", "Pi", "Ei"}
	if si {
		base = 1000
		units = []string{"k", "M", "G", "T", "P", "E"}
	}
	if float64(bytes) < base {
		return strconv.FormatUint(bytes, 10) + "B"
	}
	v := float64(bytes)
	for _, u := range units {
		v /= base
		switch {
		case v < 10:
			return strconv.FormatFloat(v, 'f', 1, 64) + u
		case v < base:
			return strconv.FormatInt(int64(v), 10) + u
		}
	}
	return strconv.FormatInt(int64(v), 10) + units[len(units)-1]
}

// row writes one line of the report: a label, and each value after a
// space, in a column of 12 for the first and of 11 for the others.
func row(out *bufio.Writer, label string, vals ...string) {
	fmt.Fprintf(out, "%-7s", label)
	for i, v := range vals {
		if i == 0 {
			fmt.Fprintf(out, " %12s", v)
		} else {
			fmt.Fprintf(out, " %11s", v)
		}
	}
	out.WriteString("\n")
}
