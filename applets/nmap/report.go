package nmap

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// This file writes the forms of the output. Scripts read them, so they have
// the lines and the fields that nmap writes. The first line of each form names
// hail, and no line says that the program is Nmap (D93).

// The forms of the dates in the reports. ctime is that of ctime(3) of C.
const (
	ctime  = "Mon Jan _2 15:04:05 2006"
	minute = "2006-01-02 15:04 -0700"
	second = "2006-01-02 15:04:05 MST"
	clock  = "15:04"
)

// outFile is one file of the output, or the standard output.
type outFile struct {
	w     *bufio.Writer
	close func() error
	// path is the name of the file, or "" for the standard output.
	path string
}

// printf writes to o. A nil o takes nothing. The writer keeps an error until
// flush.
func (o *outFile) printf(format string, args ...any) {
	if o != nil {
		_, _ = fmt.Fprintf(o.w, format, args...)
	}
}

// reports writes the output of a run.
type reports struct {
	inv   *applet.Invocation
	o     *options
	names *names
	zone  *time.Location

	// screen is the output for a person, or nil when a form goes to the
	// standard output. normal, grep and xml are the files of the forms, or
	// nil.
	screen, normal, grep, xml *outFile
	all                       []*outFile

	start time.Time
	// line is the command line, for the first line of a form.
	line string
	// total and up count the hosts.
	total, up uint64
}

// open opens the files of the forms. It returns the name of the file that did
// not open.
func (r *reports) open() (string, error) {
	r.zone = r.inv.Zone()
	r.start = r.inv.Now()
	words := make([]string, len(r.inv.Args))
	for i, a := range r.inv.Args {
		words[i] = applet.SafeText(a)
	}
	if len(words) > 0 {
		words[0] = r.inv.ShortName()
	}
	r.line = strings.Join(words, " ")
	toStdout := false
	for _, f := range []struct {
		letter byte
		to     **outFile
	}{{'N', &r.normal}, {'G', &r.grep}, {'X', &r.xml}} {
		name, ok := r.o.files[f.letter]
		switch {
		case !ok:
			continue
		case name == "-":
			toStdout = true
			*f.to = &outFile{w: bufio.NewWriter(r.inv.Stdout)}
		default:
			name = fileName(name, r.start.In(r.zone))
			file, err := r.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
			if err != nil {
				return name, err
			}
			w, ok := file.(io.Writer)
			if !ok {
				_ = file.Close()
				return name, fmt.Errorf("writing: %w", errNotWritable)
			}
			*f.to = &outFile{w: bufio.NewWriter(w), close: file.Close, path: name}
		}
		r.all = append(r.all, *f.to)
	}
	if !toStdout {
		r.screen = &outFile{w: bufio.NewWriter(r.inv.Stdout)}
		r.all = append(r.all, r.screen)
	}
	return "", nil
}

// flush writes what the outputs hold. It returns the output that failed.
func (r *reports) flush() (*outFile, error) {
	for _, o := range r.all {
		if err := o.w.Flush(); err != nil {
			return o, err
		}
	}
	return nil, nil
}

// close closes the files.
func (r *reports) close() (*outFile, error) {
	failed, err := r.flush()
	for _, o := range r.all {
		if o.close == nil {
			continue
		}
		if cerr := o.close(); cerr != nil && err == nil {
			failed, err = o, cerr
		}
	}
	return failed, err
}

// fileName returns name with the parts of the time t in place of %H, %M, %S,
// %m, %d, %y, %Y, %T, %R and %D.
func fileName(name string, t time.Time) string {
	forms := map[byte]string{
		'H': "15", 'M': "04", 'S': "05", 'm': "01", 'd': "02", 'y': "06", 'Y': "2006",
		'T': "150405", 'R': "1504", 'D': "010206",
	}
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		if name[i] != '%' || i+1 == len(name) {
			b.WriteByte(name[i])
			continue
		}
		i++
		if f, ok := forms[name[i]]; ok {
			b.WriteString(t.Format(f))
		} else {
			b.WriteByte(name[i])
		}
	}
	return b.String()
}

// program is how the output names the program.
func program() string { return "nmap of hail " + applet.Version() }

// begin writes the first lines. ports holds the ports of the scan.
func (r *reports) begin(ports []uint16) {
	at := r.start.In(r.zone)
	first := fmt.Sprintf("%s scan initiated %s as: %s", program(), at.Format(ctime), r.line)
	// The output names the scan, because nmap uses another one as root (D93).
	kind := ""
	if r.o.job == scanPorts {
		kind = "connect scan, "
	}
	r.screen.printf("Starting %s ( %shttps://github.com/xo/hail ) at %s\n", program(), kind, at.Format(minute))
	r.normal.printf("# %s\n", first)
	r.grep.printf("# %s\n", first)
	if r.o.verbosity > 0 {
		r.grep.printf("# Ports scanned: TCP(%d;%s) UDP(0;) SCTP(0;) PROTOCOLS(0;)\n", len(ports), ranges(ports))
	}
	if r.xml == nil {
		return
	}
	r.xml.printf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE nmaprun>\n<!-- %s -->\n", escape(first))
	// scanner is the name of the form of the file, which parsers ask for.
	// version names the program that wrote it.
	r.xml.printf("<nmaprun scanner=\"nmap\" args=\"%s\" start=\"%d\" startstr=\"%s\" version=\"hail %s\" xmloutputversion=\"1.05\">\n",
		escape(r.line), at.Unix(), at.Format(ctime), escape(applet.Version()))
	if r.o.job == scanPorts {
		r.xml.printf("<scaninfo type=\"connect\" protocol=\"tcp\" numservices=\"%d\" services=\"%s\"/>\n", len(ports), ranges(ports))
	}
	r.xml.printf("<verbose level=\"%d\"/>\n<debugging level=\"0\"/>\n", r.o.verbosity)
}

// escape returns s as the value of an attribute or a comment of XML.
func escape(s string) string {
	s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
	// A comment holds no two dashes in a row.
	for strings.Contains(s, "--") {
		s = strings.Replace(s, "--", "-&#45;", 1)
	}
	return s
}

// plural returns word for one thing, and many for another number.
func plural[T int | uint64](n T, word, many string) string {
	if n == 1 {
		return word
	}
	return many
}

// end writes the last lines.
func (r *reports) end() {
	now := r.inv.Now()
	at := now.In(r.zone).Format(ctime)
	took := fmt.Sprintf("%.2f", now.Sub(r.start).Seconds())
	sum := fmt.Sprintf("%d IP %s (%d %s up) scanned in %s seconds", r.total, plural(r.total, "address", "addresses"),
		r.up, plural(r.up, "host", "hosts"), took)
	r.screen.printf("Nmap done: %s\n", sum)
	r.normal.printf("# Nmap done at %s -- %s\n", at, sum)
	r.grep.printf("# Nmap done at %s -- %s\n", at, sum)
	r.xml.printf("<runstats><finished time=\"%d\" timestr=\"%s\" summary=\"Nmap done at %s; %s\" elapsed=\"%s\" exit=\"success\"/>"+
		"<hosts up=\"%d\" down=\"%d\" total=\"%d\"/>\n</runstats>\n</nmaprun>\n",
		now.Unix(), at, at, sum, took, r.up, r.total-r.up, r.total)
}

// beginTask tells a person that a part of the run starts.
func (r *reports) beginTask(task string) {
	if r.o.verbosity == 0 {
		return
	}
	now := r.inv.Now()
	r.screen.printf("Initiating %s at %s\n", task, now.In(r.zone).Format(clock))
	r.xml.printf("<taskbegin task=\"%s\" time=\"%d\"/>\n", task, now.Unix())
}

// endTask tells a person that a part of the run ended, which started at from.
func (r *reports) endTask(task string, from time.Time, what string) {
	if r.o.verbosity == 0 {
		return
	}
	now := r.inv.Now()
	r.screen.printf("Completed %s at %s, %.2fs elapsed (%s)\n", task, now.In(r.zone).Format(clock), now.Sub(from).Seconds(), what)
	r.xml.printf("<taskend task=\"%s\" time=\"%d\" extrainfo=\"%s\"/>\n", task, now.Unix(), what)
}

// label names a host for a person: its name and its address.
func (t *target) label() string {
	switch {
	case t.name != "":
		return t.name + " (" + t.addr.String() + ")"
	case t.ptr != "":
		return t.ptr + " (" + t.addr.String() + ")"
	}
	return t.addr.String()
}

// known returns the name of a host for -oG: the one of DNS, or else the one
// that the user gave.
func (t *target) known() string { return cmp.Or(t.ptr, t.name) }

// both writes to the screen and to the file of the normal form.
func (r *reports) both(format string, args ...any) {
	r.screen.printf(format, args...)
	r.normal.printf(format, args...)
}

// xmlHost writes the address and the names of a host.
func (r *reports) xmlHost(t *target, status, reason string, names bool) {
	kind := "ipv4"
	if t.addr.Is6() {
		kind = "ipv6"
	}
	r.xml.printf("<status state=\"%s\" reason=\"%s\" reason_ttl=\"0\"/>\n<address addr=\"%s\" addrtype=\"%s\"/>\n",
		status, reason, escape(applet.SafeName(t.addr.String())), kind)
	if !names && t.name == "" && t.ptr == "" {
		return
	}
	r.xml.printf("<hostnames>\n")
	if t.name != "" {
		r.xml.printf("<hostname name=\"%s\" type=\"user\"/>\n", escape(t.name))
	}
	if t.ptr != "" {
		r.xml.printf("<hostname name=\"%s\" type=\"PTR\"/>\n", escape(t.ptr))
	}
	r.xml.printf("</hostnames>\n")
}

// notes writes the other addresses and the name in DNS of a host.
func (r *reports) notes(t *target) {
	if len(t.others) > 0 {
		list := make([]string, len(t.others))
		for i, a := range t.others {
			list[i] = a.String()
		}
		r.both("Other addresses for %s (not scanned): %s\n", t.name, strings.Join(list, " "))
	}
	if t.name != "" && t.ptr != "" && t.name != t.ptr {
		r.both("rDNS record for %s: %s\n", t.addr, t.ptr)
	}
}

// listed writes a target of -sL.
func (r *reports) listed(t *target) {
	r.both("Nmap scan report for %s\n", t.label())
	r.notes(t)
	r.grep.printf("Host: %s (%s)\tStatus: Unknown\n", t.addr, t.known())
	r.xml.printf("<host>")
	r.xmlHost(t, "unknown", "user-set", false)
	r.xml.printf("</host>\n")
}

// down writes a host that did not answer. Only -v shows it.
func (r *reports) down(h *hostScan) {
	if r.o.verbosity == 0 || r.o.onlyOpen {
		return
	}
	r.both("Nmap scan report for %s [host down]\n", h.label())
	r.grep.printf("Host: %s (%s)\tStatus: Down\n", h.addr, h.known())
	r.xml.printf("<host>")
	r.xmlHost(h.target, "down", h.why(), false)
	r.xml.printf("</host>\n")
}

// why returns the reason of the state of a host.
func (h *hostScan) why() string {
	if h.up != silent {
		return reasons[h.up]
	}
	for _, o := range h.found {
		if o != silent {
			return reasons[o]
		}
	}
	return reasons[silent]
}

// latency returns the time d with two digits that count.
func latency(d time.Duration) string {
	s := d.Seconds()
	if s <= 0 {
		return "0.00"
	}
	// The first form rounds, and so gives the place of the first digit.
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(s, 'e', 1, 64), 64)
	if err != nil {
		return "0.00"
	}
	return strconv.FormatFloat(rounded, 'f', max(1-int(math.Floor(math.Log10(rounded)+1e-9)), 0), 64)
}

// verdict writes the lines about a host that is up. reason is why.
func (r *reports) verdict(h *hostScan, reason string) {
	r.both("Nmap scan report for %s\nHost is up", h.label())
	if r.o.reason || r.o.verbosity > 1 {
		r.both(", received %s", reason)
	}
	if h.rtt.known {
		r.both(" (%ss latency)", latency(h.rtt.least))
	}
	r.both(".\n")
	r.notes(h.target)
	r.grep.printf("Host: %s (%s)\tStatus: Up\n", h.addr, h.known())
}

// times writes the times of the answers of a host.
func (r *reports) times(h *hostScan) {
	if h.rtt.known {
		r.xml.printf("<times srtt=\"%d\" rttvar=\"%d\" to=\"%d\"/>\n", h.rtt.mean.Microseconds(), h.rtt.spread.Microseconds(),
			h.rtt.wait(&r.o.pace, 0).Microseconds())
	}
}

// found writes a host of -sn that is up.
func (r *reports) found(h *hostScan, reason string) {
	r.verdict(h, reason)
	r.xml.printf("<host>")
	r.xmlHost(h.target, "up", reason, true)
	r.times(h)
	r.xml.printf("</host>\n")
}

// group is a number of ports with the same state and the same reason.
type group struct {
	state  state
	reason string
	ports  []uint16
}

// result is one port of the report.
type result struct {
	port uint16
	out  outcome
}

// sorted returns the ports of h with their outcomes, in the order of the ports.
func (h *hostScan) sorted() []result {
	list := make([]result, len(h.probes))
	for i, p := range h.probes {
		list[i] = result{p.port, h.found[i]}
	}
	slices.SortFunc(list, func(a, b result) int { return cmp.Compare(a.port, b.port) })
	return list
}

// hide returns the ports to show, and the ports that the report only counts.
// It counts the closed and the filtered ports when there are more of them
// than a person wants to read, or when --open asks for the open ones only.
func (r *reports) hide(list []result) (shown []result, hidden []group) {
	most := 25
	if r.o.verbosity > 1 {
		most = 75
	}
	var counts [len(states)]int
	for _, p := range list {
		counts[p.out.state()]++
	}
	hides := func(s state) bool { return s != open && counts[s] > 0 && (r.o.onlyOpen || counts[s] > most) }
	for _, p := range list {
		s := p.out.state()
		if !hides(s) {
			shown = append(shown, p)
			continue
		}
		i := slices.IndexFunc(hidden, func(g group) bool { return g.state == s && g.reason == reasons[p.out] })
		if i < 0 {
			i = len(hidden)
			hidden = append(hidden, group{state: s, reason: reasons[p.out]})
		}
		hidden[i].ports = append(hidden[i].ports, p.port)
	}
	slices.SortStableFunc(hidden, func(a, b group) int {
		return cmp.Or(cmp.Compare(counts[b.state], counts[a.state]), cmp.Compare(b.state, a.state), cmp.Compare(len(b.ports), len(a.ports)))
	})
	return shown, hidden
}

// scanned writes a host with its ports.
func (r *reports) scanned(h *hostScan, reason string) {
	list := h.sorted()
	if r.o.onlyOpen && !h.timedOut && !slices.ContainsFunc(list, func(p result) bool { return p.out == opened }) {
		return
	}
	r.verdict(h, reason)
	if r.o.verbosity > 1 {
		r.both("Scanned at %s for %.0fs\n", h.started.In(r.zone).Format(second), h.ended.Sub(h.started).Seconds())
	}
	r.xml.printf("<host starttime=\"%d\" endtime=\"%d\"", h.started.Unix(), h.ended.Unix())
	if h.timedOut {
		r.xml.printf(" timedout=\"true\"")
	}
	r.xml.printf(">")
	r.xmlHost(h.target, "up", reason, true)
	if h.timedOut {
		r.both("Skipping host %s due to host timeout\n", h.label())
		r.grep.printf("Host: %s (%s)\tStatus: Timeout\n", h.addr, h.known())
	} else {
		shown, hidden := r.hide(list)
		r.table(h, len(list), shown, hidden)
		r.grepLine(h, shown, hidden)
		r.xmlPorts(shown, hidden)
	}
	r.times(h)
	r.xml.printf("</host>\n")
}

// table writes the ports for a person.
func (r *reports) table(h *hostScan, count int, shown []result, hidden []group) {
	if len(shown) == 0 {
		r.both("All %d scanned ports on %s are in ignored states.\n", count, h.label())
	}
	for i, g := range hidden {
		lead := "Not shown: "
		if i > 0 {
			lead = ", "
		}
		r.both("%s%d %s tcp %s (%s)", lead, len(g.ports), states[g.state], plural(len(g.ports), "port", "ports"), g.reason)
	}
	r.both("\n")
	if len(shown) == 0 {
		r.both("\n")
		return
	}
	rows := make([][]string, 0, len(shown)+1)
	rows = append(rows, []string{"PORT", "STATE", "SERVICE"})
	for _, p := range shown {
		rows = append(rows, []string{strconv.Itoa(int(p.port)) + "/tcp", states[p.out.state()], cmp.Or(r.names.name(p.port), "unknown")})
	}
	if r.o.reason || r.o.verbosity > 1 {
		rows[0] = append(rows[0], "REASON")
		for i, p := range shown {
			rows[i+1] = append(rows[i+1], reasons[p.out])
		}
	}
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], len(cell))
		}
	}
	for _, row := range rows {
		var b strings.Builder
		for i, cell := range row {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(cell)
			if i < len(row)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-len(cell)))
			}
		}
		r.both("%s\n", b.String())
	}
	r.both("\n")
}

// grepLine writes the ports of a host on one line, for -oG.
func (r *reports) grepLine(h *hostScan, shown []result, hidden []group) {
	if r.grep == nil {
		return
	}
	r.grep.printf("Host: %s (%s)\tPorts: ", h.addr, h.known())
	for i, p := range shown {
		if i > 0 {
			r.grep.printf(", ")
		}
		// A slash ends a field.
		name := strings.ReplaceAll(r.names.name(p.port), "/", "|")
		r.grep.printf("%d/%s/tcp//%s///", p.port, states[p.out.state()], name)
	}
	ignored := 0
	for _, g := range hidden {
		if g.state != hidden[0].state {
			// The form has room for one state only.
			ignored = 0
			break
		}
		ignored += len(g.ports)
	}
	if ignored > 0 {
		r.grep.printf("\tIgnored State: %s (%d)", states[hidden[0].state], ignored)
	}
	r.grep.printf("\n")
}

// xmlPorts writes the ports of a host in XML.
func (r *reports) xmlPorts(shown []result, hidden []group) {
	if r.xml == nil {
		return
	}
	r.xml.printf("<ports>")
	for i, g := range hidden {
		if i == 0 || g.state != hidden[i-1].state {
			n := 0
			for _, x := range hidden {
				if x.state == g.state {
					n += len(x.ports)
				}
			}
			r.xml.printf("<extraports state=\"%s\" count=\"%d\">\n", states[g.state], n)
		}
		r.xml.printf("<extrareasons reason=\"%s\" count=\"%d\" proto=\"tcp\" ports=\"%s\"/>\n", g.reason, len(g.ports), ranges(g.ports))
		if i == len(hidden)-1 || hidden[i+1].state != g.state {
			r.xml.printf("</extraports>\n")
		}
	}
	for _, p := range shown {
		r.xml.printf("<port protocol=\"tcp\" portid=\"%d\"><state state=\"%s\" reason=\"%s\" reason_ttl=\"0\"/>",
			p.port, states[p.out.state()], reasons[p.out])
		if name := r.names.name(p.port); name != "" {
			r.xml.printf("<service name=\"%s\" method=\"table\" conf=\"3\"/>", escape(name))
		}
		r.xml.printf("</port>\n")
	}
	r.xml.printf("</ports>\n")
}
