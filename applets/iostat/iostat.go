// Package iostat is the applet iostat, which follows iostat of sysstat (D47,
// D51). It shows what the disks and the processors do. The counters of the
// disks come from /proc/diskstats on Linux, and from the part DiskIO of the
// host on another system. It reads its arguments by hand, as the reference
// does.
package iostat

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysstat"
	"github.com/xo/hail/internal/numeric"
)

// Iostat is the applet iostat.
var Iostat = &applet.Command{Name: "iostat", Run: run}

// usageText is the help of iostat, in the words of hail.
const usageText = `Usage: iostat [OPTION]... [DEVICE]... [INTERVAL [COUNT]]
Show what the processors and the disks do.

With INTERVAL, iostat writes a report every INTERVAL seconds, COUNT times or
until Ctrl-C. The first report covers the time since the start of the system.
DEVICE is a disk or a partition. ALL adds the disks that did no work.

  -c                show the processors only
  -d                show the disks only
  -f DIR, +f DIR    read the counters of disks from DIR only, or from DIR too
  -G, -k, -m        show gigabytes, kilobytes or megabytes
  -g NAME           show the sums of the devices that follow as the group NAME
  -H                show only the sums of the groups
  -h                same as --human --pretty
  -j TYPE           use the names of /dev/disk/by-TYPE, such as ID or UUID
  -N                show the names of the device mapper
  -o JSON           write JSON
  -p [DEV,...|ALL]  show the partitions of all disks, or of each DEV
  -s                show one column for reads and writes together
  -t                show the time of each report
  -U                show a time as the seconds since 1970
  -x                show the times and the sizes of the requests
  -y                leave out the report since the start of the system
  -z                leave out the devices without work in a report
  --compact         keep the lines of --pretty -x in one table
  --dec=0|1|2       set the number of decimal places
  --human           show the unit of each number
  --pretty          show the name of a device at the end of its line
  --help            show this help and exit
  -V, --version     show the version and exit
`

// options holds what the flags ask for.
type options struct {
	sysstat.Options
	cpu, disk           bool
	extended, short     bool
	human, pretty       bool
	compact             bool
	stamp, skip, active bool
	mapper              bool
	persistent          string
	unit                *unit
	alternative         string
	onlyAlternative     bool
	groups              []string
	onlyGroups          bool
	all, partitions     bool
	devices             []device
}

// device is an operand of iostat.
type device struct {
	// given is the name of the operand, and name that of the kernel.
	given, name string
	// partitions asks for the partitions too, as -p does.
	partitions bool
	group      int
	// sorted puts the device in the order of the names.
	sorted bool
}

// unit is a unit of the sizes.
type unit struct {
	name string
	// sectors is the number of sectors of 512 bytes in the unit.
	sectors uint64
}

// The units of the sizes.
var (
	blocks    = &unit{"Blk", 1}
	kilobytes = &unit{"kB", 2}
	megabytes = &unit{"MB", 2 << 10}
	gigabytes = &unit{"GB", 2 << 20}
)

// errUsage is the error of arguments that iostat does not take.
var errUsage = errors.New("usage")

// run runs iostat.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	switch {
	case slices.Contains(args, "--help"):
		if _, err := io.WriteString(inv.Stdout, usageText); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	case slices.ContainsFunc(args, isVersion):
		inv.WriteVersion()
		return applet.Exit(0)
	}
	o, err := parse(args)
	if err != nil {
		return inv.Usage(1, "")
	}
	if o.unit == nil {
		o.unit = kilobytes
		if _, ok := inv.Env.Lookup("POSIXLY_CORRECT"); ok {
			o.unit = blocks
		}
	}
	if o.alternative != "" {
		if fi, err := inv.Stat(o.alternative); err != nil || !fi.IsDir() {
			return inv.Usage(1, "")
		}
	}
	r := &report{ctx: ctx, inv: inv, o: o, out: bufio.NewWriter(inv.Stdout), colors: sysstat.NewPalette(inv), numbers: inv.Numbers()}
	if o.persistent != "" && !r.readPersistent() {
		fmt.Fprintln(inv.Stderr, "Invalid type of persistent device name")
		return applet.Exit(1)
	}
	if r.host, err = sysstat.ReadHost(inv); err != nil {
		inv.Error(err)
		return applet.Exit(1)
	}
	return r.run()
}

// isVersion reports whether the argument a holds the flag -V.
func isVersion(a string) bool {
	return a == "--version" || len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Contains(a, "V") && strings.Trim(a, "-cdGHhkmNpstUVxyz") == ""
}

// parse reads the arguments.
func parse(args []string) (options, error) {
	o := options{Options: sysstat.New()}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-p":
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "-") || strings.Trim(args[i+1], "0123456789") == "" {
				o.partitions = true
				continue
			}
			i++
			o.partition(args[i])
			continue
		case "-f", "+f", "-g", "-j", "-o":
			i++
			if i == len(args) || !o.value(a, args[i]) {
				return o, errUsage
			}
			continue
		case "--human":
			o.human = true
			continue
		case "--pretty":
			o.pretty = true
			continue
		case "--compact":
			o.compact = true
			continue
		}
		if strings.HasPrefix(a, "--") {
			if !o.Decimal(a) {
				return o, errUsage
			}
			continue
		}
		if !strings.HasPrefix(a, "-") {
			isNumber, ok := o.Number(a)
			switch {
			case !ok:
				return o, errUsage
			case isNumber:
			case a == "ALL":
				o.all = true
			default:
				o.add(a, false)
			}
			continue
		}
		for _, c := range a[1:] {
			if !o.flag(c) {
				return o, errUsage
			}
		}
	}
	if o.extended || o.all || o.partitions || len(o.devices) > 0 {
		o.disk = o.disk || o.cpu
	}
	if !o.cpu && !o.disk {
		o.cpu, o.disk = true, true
	}
	if o.Epoch {
		o.stamp = true
	}
	if o.JSON {
		// The JSON has these forms only.
		o.Decimals, o.human = 2, false
		o.short = o.short && o.extended
	}
	if o.onlyGroups && len(o.groups) == 0 {
		return o, errUsage
	}
	return o, nil
}

// flag reads the flag c without a value.
func (o *options) flag(c rune) bool {
	switch c {
	case 'c':
		o.cpu = true
	case 'd':
		o.disk = true
	case 'G':
		return o.setUnit(gigabytes)
	case 'H':
		o.onlyGroups = true
	case 'h':
		o.human, o.pretty = true, true
	case 'k':
		return o.setUnit(kilobytes)
	case 'm':
		return o.setUnit(megabytes)
	case 'N':
		o.mapper = true
	case 'p':
		o.partitions = true
	case 's':
		o.short = true
	case 't':
		o.stamp = true
	case 'U':
		o.Epoch = true
	case 'x':
		o.extended = true
	case 'y':
		o.skip = true
	case 'z':
		o.active = true
	default:
		return false
	}
	return true
}

// setUnit sets the unit of the sizes, and returns false for a second one.
func (o *options) setUnit(u *unit) bool {
	if o.unit != nil && o.unit != u {
		return false
	}
	o.unit = u
	return true
}

// value reads the flag name with the value v.
func (o *options) value(name, v string) bool {
	switch name {
	case "-f", "+f":
		o.alternative, o.onlyAlternative = v, name == "-f"
	case "-g":
		o.groups = append(o.groups, v)
	case "-j":
		o.persistent, o.pretty = v, true
	case "-o":
		o.JSON = v == "JSON"
		return o.JSON
	}
	return true
}

// partition reads the value v of -p.
func (o *options) partition(v string) {
	for name := range strings.SplitSeq(v, ",") {
		switch name {
		case "":
		case "ALL":
			o.all, o.partitions = true, true
		default:
			o.add(name, true)
		}
	}
}

// add adds the device name to the last group. The devices are in the order
// of their names, up to a group or a flag -p for all partitions.
func (o *options) add(name string, partitions bool) {
	o.devices = append(o.devices, device{
		given: name, name: name, partitions: partitions,
		group: len(o.groups) - 1, sorted: len(o.groups) == 0 && !o.partitions,
	})
}

// report holds a run of iostat.
type report struct {
	ctx    context.Context
	inv    *applet.Invocation
	o      options
	host   sysstat.Host
	out    *bufio.Writer
	colors sysstat.Palette
	// numbers gives the decimal sign of the text. JSON has a point.
	numbers numeric.Locale
	names   names
	// last holds the last counters of each device, which can go away and
	// come back.
	last    map[string]counters
	written bool
}

// run writes the reports.
func (r *report) run() applet.Result {
	if r.o.disk {
		// A system without counters fails before the first line.
		if _, err := r.readDisks(); err != nil {
			r.inv.Errorf("cannot read the counters of the disks: %v (-c shows the processors)", err)
			return applet.Exit(1)
		}
	}
	r.last = make(map[string]counters)
	r.resolve()
	r.o.Begin(r.out, r.inv, r.host)
	if !r.o.JSON {
		r.out.WriteString("\n")
	}
	pause := sysstat.NewPause(r.ctx, r.inv)
	defer pause.Close()
	var prev sample
	skip := r.o.skip && r.o.Interval > 0
	for n := 0; ; {
		cur, err := r.read()
		if err != nil {
			if werr := r.out.Flush(); werr != nil {
				return r.inv.WriteError(werr)
			}
			fmt.Fprintf(r.inv.Stderr, "%v\n", err)
			return applet.Exit(2)
		}
		lines := r.lines(cur.disks)
		if skip {
			skip = false
			if r.o.JSON {
				r.out.WriteString("\n")
			}
		} else {
			r.write(prev, cur, lines)
			n++
		}
		for _, d := range cur.disks.disks {
			r.last[d.name] = d.counters
		}
		prev = cur
		if r.o.Interval == 0 || r.o.Count > 0 && n == r.o.Count {
			break
		}
		if err := r.out.Flush(); err != nil {
			return r.inv.WriteError(err)
		}
		goOn, err := pause.Wait(r.o.Interval)
		if err != nil {
			return applet.Canceled(r.ctx)
		}
		if !goOn {
			break
		}
	}
	r.o.End(r.out)
	if err := r.out.Flush(); err != nil {
		return r.inv.WriteError(err)
	}
	return applet.Exit(0)
}
