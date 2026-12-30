// Package mpstat is the applet mpstat, which follows mpstat of sysstat (D47,
// D51). It shows what each processor does, from /proc/stat, /proc/interrupts
// and /proc/softirqs. It reads its arguments by hand, as the reference does.
package mpstat

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysstat"
	"github.com/xo/hail/internal/numeric"
)

// Mpstat is the applet mpstat.
var Mpstat = &applet.Command{Name: "mpstat", Run: run}

// usageText is the help of mpstat, in the words of hail.
const usageText = `Usage: mpstat [OPTION]... [INTERVAL [COUNT]]
Show what each processor does.

With INTERVAL, mpstat writes a report every INTERVAL seconds, COUNT times or
until Ctrl-C, and then the averages. Without it, the report covers the time
since the start of the system.

  -A              show all: -u -n -I ALL, for all processors and nodes
  -H              accept processors that the system adds
  -I LIST         show interrupts: SUM, CPU, SCPU or ALL
  -N LIST         show the NUMA nodes of LIST, such as 0,2-3 or ALL
  -n              show the NUMA nodes
  -o JSON         write JSON
  -P LIST         show the processors of LIST, such as 0,2-3, all or ALL
  -T              show the core, the socket and the node of each processor
  -U              show a time as the seconds since 1970
  -u              show the use of the processors
  --dec=0|1|2     set the number of decimal places
  --help          show this help and exit
  -V, --version   show the version and exit
`

// table is a set of the tables of a report.
type table int

// The tables, in the order of a report.
const (
	tableCPU table = 1 << iota
	tableNode
	tableSum
	tableIRQ
	tableSoftIRQ
)

// list is the value of -P or -N.
type list struct {
	given bool
	// sum asks for the line of all processors.
	sum bool
	ids map[int]bool
}

// options holds what the flags ask for.
type options struct {
	sysstat.Options
	tables      table
	cpus, nodes list
	topology    bool
}

// errUsage is the error of arguments that mpstat does not take.
var errUsage = errors.New("usage")

// run runs mpstat.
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
	host, err := sysstat.ReadHost(inv)
	if err != nil {
		inv.Error(err)
		return applet.Exit(1)
	}
	m := &report{ctx: ctx, inv: inv, host: host, out: bufio.NewWriter(inv.Stdout), colors: sysstat.NewPalette(inv), numbers: inv.Numbers()}
	m.readTopology()
	if m.o, err = parse(args, host.CPUs, len(m.nodes)); err != nil {
		return inv.Usage(1, "")
	}
	return m.run()
}

// isVersion reports whether the argument a holds the flag -V.
func isVersion(a string) bool {
	return a == "--version" || len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Contains(a, "V") && strings.Trim(a, "-AHnTUuV") == ""
}

// parse reads the arguments for a system with the given numbers of
// processors and nodes.
func parse(args []string, cpus, nodes int) (options, error) {
	o := options{Options: sysstat.New()}
	all := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-I", "-N", "-P", "-o":
			i++
			if i == len(args) {
				return o, errUsage
			}
			var ok bool
			switch v := args[i]; a {
			case "-I":
				ok = o.interrupts(v)
			case "-N":
				ok = o.nodes.parse(v, cmp.Or(nodes, cpus))
				o.tables |= tableNode
			case "-P":
				ok = o.cpus.parse(v, cpus)
			case "-o":
				ok = v == "JSON"
				o.JSON = true
			}
			if !ok {
				return o, errUsage
			}
			continue
		}
		if strings.HasPrefix(a, "--") {
			if !o.Decimal(a) {
				return o, errUsage
			}
			continue
		}
		if !strings.HasPrefix(a, "-") {
			if isNumber, ok := o.Number(a); !isNumber || !ok {
				return o, errUsage
			}
			continue
		}
		for _, c := range a[1:] {
			switch c {
			case 'A':
				all = true
			case 'H':
				// Every report of hail reads the processors again.
			case 'n':
				o.tables |= tableNode
			case 'T':
				o.topology = true
			case 'U':
				o.Epoch = true
			case 'u':
				o.tables |= tableCPU
			default:
				return o, errUsage
			}
		}
	}
	if o.JSON {
		// The JSON has one form only.
		o.Decimals = 2
	}
	if all {
		o.tables = tableCPU | tableNode | tableSum | tableIRQ | tableSoftIRQ
		for _, l := range []*list{&o.cpus, &o.nodes} {
			if !l.given {
				l.parse("ALL", 1<<16)
			}
		}
	}
	if nodes == 0 {
		o.tables &^= tableNode
	}
	if o.cpus.given && o.tables&^tableNode == 0 || o.tables == 0 {
		o.tables |= tableCPU
	}
	return o, nil
}

// interrupts reads the value of -I.
func (o *options) interrupts(s string) bool {
	if s == "ALL" {
		o.tables |= tableSum | tableIRQ | tableSoftIRQ
		return true
	}
	for name := range strings.SplitSeq(s, ",") {
		switch name {
		case "":
		case "SUM":
			o.tables |= tableSum
		case "CPU":
			o.tables |= tableIRQ
		case "SCPU":
			o.tables |= tableSoftIRQ
		default:
			return false
		}
	}
	return true
}

// parse reads a list of numbers below limit, such as 0,2-3. "all" stands for
// the sum, and ALL for the sum and each number.
func (l *list) parse(s string, limit int) bool {
	l.given = true
	if l.ids == nil {
		l.ids = make(map[int]bool)
	}
	if s == "ALL" {
		l.sum = true
		for n := range limit {
			l.ids[n] = true
		}
		return true
	}
	for f := range strings.SplitSeq(s, ",") {
		switch f {
		case "":
			continue
		case "all":
			l.sum = true
			continue
		}
		first, last, isRange := strings.Cut(f, "-")
		lo, err := strconv.ParseUint(first, 10, 16)
		hi := lo
		if isRange && last == "" {
			hi = uint64(max(limit, 1) - 1)
		} else if isRange && err == nil {
			hi, err = strconv.ParseUint(last, 10, 16)
		}
		if err != nil || hi < lo || hi >= uint64(limit) {
			return false
		}
		for n := lo; n <= hi; n++ {
			l.ids[int(n)] = true
		}
	}
	return true
}

// report holds a run of mpstat.
type report struct {
	ctx    context.Context
	inv    *applet.Invocation
	o      options
	host   sysstat.Host
	out    *bufio.Writer
	colors sysstat.Palette
	// numbers gives the decimal sign of the text. JSON has a point.
	numbers numeric.Locale
	places  map[int]place
	// nodes holds the processors of each NUMA node.
	nodes map[int][]int
	// rows is the number of the rows since the last header, and page the
	// number that fits a screen, or 0 for no limit.
	rows, page int
	written    bool
}

// place is where a processor is.
type place struct {
	core, socket, node int
}

// sample holds the counters at a time.
type sample struct {
	at       time.Time
	uptime   uint64
	stat     sysstat.Stat
	irqs     counts
	softIRQs counts
}

// run writes the reports.
func (m *report) run() applet.Result {
	if m.o.topology && len(m.places) == 0 {
		m.inv.Errorf("-T: the system does not say where a processor is: %v", errors.ErrUnsupported)
		return applet.Exit(1)
	}
	if ws, err := m.inv.TerminalSize(1); err == nil && m.inv.IsTerminal(1) {
		m.page = max(int(ws.Rows)-2, 1)
	}
	m.o.Begin(m.out, m.inv, m.host)
	pause := sysstat.NewPause(m.ctx, m.inv)
	defer pause.Close()
	cur, err := m.read()
	if err != nil {
		return m.fail(err)
	}
	if m.o.Interval == 0 {
		if err := m.write(sample{at: cur.at}, cur, false); err != nil {
			return m.fail(err)
		}
		m.o.End(m.out)
		return m.flush()
	}
	first := cur
	interrupted := false
	for n := 0; m.o.Count == 0 || n < m.o.Count; n++ {
		if err := m.out.Flush(); err != nil {
			return m.inv.WriteError(err)
		}
		goOn, err := pause.Wait(m.o.Interval)
		if err != nil {
			return applet.Canceled(m.ctx)
		}
		if !goOn {
			interrupted = true
			break
		}
		prev := cur
		if cur, err = m.read(); err != nil {
			return m.fail(err)
		}
		if err := m.write(prev, cur, false); err != nil {
			return m.fail(err)
		}
	}
	if interrupted {
		// The line that holds the ^C of the terminal.
		m.out.WriteString("\n")
	}
	if m.o.JSON {
		m.o.End(m.out)
		return m.flush()
	}
	if err := m.write(first, cur, true); err != nil {
		return m.fail(err)
	}
	return m.flush()
}

// flush writes what m holds, and returns the result of mpstat.
func (m *report) flush() applet.Result {
	if err := m.out.Flush(); err != nil {
		return m.inv.WriteError(err)
	}
	return applet.Exit(0)
}

// fail writes the error err after the reports, as the reference does.
func (m *report) fail(err error) applet.Result {
	if werr := m.out.Flush(); werr != nil {
		return m.inv.WriteError(werr)
	}
	if errors.Is(err, errors.ErrUnsupported) {
		m.inv.Errorf("%v", err)
	} else {
		fmt.Fprintf(m.inv.Stderr, "%v\n", err)
	}
	return applet.Exit(2)
}

// read takes a sample of the counters.
func (m *report) read() (s sample, err error) {
	s.at = m.inv.Now()
	if s.uptime, err = sysstat.Uptime(m.inv); err != nil {
		return s, err
	}
	if s.stat, err = sysstat.ReadStat(m.inv); err != nil {
		return s, err
	}
	// A sum over all processors comes from /proc/stat, and each of its
	// parts from the tables of the interrupts.
	if m.o.tables&tableIRQ != 0 || m.o.tables&tableSum != 0 && len(m.o.cpus.ids) > 0 {
		if s.irqs, err = readCounts(m.inv, "interrupts"); err != nil {
			return s, err
		}
	}
	if m.o.tables&tableSoftIRQ != 0 {
		if s.softIRQs, err = readCounts(m.inv, "softirqs"); err != nil {
			return s, err
		}
	}
	return s, nil
}

// readTopology reads where the processors are, from the files of Linux.
func (m *report) readTopology() {
	const dir = "/sys/devices/system/"
	m.places, m.nodes = make(map[int]place), make(map[int][]int)
	nodeOf := make(map[int]int)
	for _, name := range sysstat.Names(m.inv, dir+"node") {
		n, err := strconv.ParseUint(strings.TrimPrefix(name, "node"), 10, 16)
		if err != nil || !strings.HasPrefix(name, "node") {
			continue
		}
		l := list{}
		l.parse(m.text(dir+"node/"+name+"/cpulist"), 1<<16)
		m.nodes[int(n)] = nil
		for cpu := range l.ids {
			nodeOf[cpu] = int(n)
			m.nodes[int(n)] = append(m.nodes[int(n)], cpu)
		}
	}
	for cpu := range m.host.CPUs {
		topology := dir + "cpu/cpu" + strconv.Itoa(cpu) + "/topology/"
		socket, err := strconv.Atoi(m.text(topology + "physical_package_id"))
		if err != nil {
			continue
		}
		p := place{socket: socket, node: -1}
		// The number of a core is that of its first processor.
		siblings := m.text(topology + "thread_siblings_list")
		if end := strings.IndexAny(siblings, ",-"); end >= 0 {
			siblings = siblings[:end]
		}
		p.core, _ = strconv.Atoi(siblings)
		if n, ok := nodeOf[cpu]; ok {
			p.node = n
		}
		m.places[cpu] = p
	}
}

// text returns the text of the small file name, or "".
func (m *report) text(name string) string {
	f, err := m.inv.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<16))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
