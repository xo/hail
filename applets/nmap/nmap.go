// Package nmap is the applet nmap, the small scanner of hail (D93, W265). It
// finds the hosts of a network that are up, and connects to their ports to
// find the open ones.
//
// The applet is not Nmap. It takes the names of some options of Nmap 7.993
// and writes the same forms of output, because scripts read them. It holds no
// code, no data and no text of Nmap, and never reads a data file of Nmap,
// whose license hail cannot take. Its lists come from the registry of IANA
// and from general knowledge (common.go), and its engine is its own (scan.go).
package nmap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Nmap is the applet nmap.
var Nmap = &applet.Command{Name: "nmap", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, nil)
}}

const (
	// usageStatus is the status of an error in the command line, and
	// failStatus is that of every other error.
	usageStatus = 255
	failStatus  = 1
	// groupSize is how many hosts a run holds at the same time, so that a
	// large network takes little memory.
	groupSize = 256
	// maxPairs is the most ports of all the hosts that the engine scans at
	// the same time.
	maxPairs = 1 << 20
	// refusalTime is the shortest wait for a port on a system that tries a
	// refused connection again by itself, for about two seconds.
	refusalTime = 3 * time.Second
)

// errNotWritable is the error of a file that takes no output.
var errNotWritable = errors.New("the file takes no output")

// scan is one run of nmap.
type scan struct {
	*options
	inv     *applet.Invocation
	names   *names
	reports *reports
	source  *source
	engine  *scanner
	// ports holds the probes of the scan, and order the order of them.
	ports []probe
	order []int32
	// silentDNS counts the lookups of names that got no answer in time, and
	// spokenDNS the ones that did.
	silentDNS, spokenDNS atomic.Int32
	noDNS                bool
	warned               map[string]bool
}

// run runs nmap on the network wire, or on that of the system when wire is nil.
func run(ctx context.Context, inv *applet.Invocation, wire network) applet.Result {
	var args []string
	if len(inv.Args) > 0 {
		args = inv.Args[1:]
	}
	if len(args) == 0 {
		writeUsage(inv.Stderr)
		return applet.Exit(usageStatus)
	}
	o, err := parse(args)
	var ue usageError
	switch {
	case errors.Is(err, errHelp):
		return written(inv, writeHelp(inv.Stdout))
	case errors.Is(err, errVersion):
		return written(inv, writeVersion(inv.Stdout))
	case errors.As(err, &ue):
		inv.Errorf("%s", applet.SafeText(err.Error()))
		writeUsage(inv.Stderr)
		return applet.Exit(usageStatus)
	case err != nil:
		inv.Errorf("%s", applet.SafeText(err.Error()))
		return applet.Exit(failStatus)
	}
	o.pace.sockets = inv.MaxSockets()
	s := &scan{options: o, inv: inv, names: &names{inv: inv}, warned: make(map[string]bool)}
	sys := newSystem(inv, o.pace.sockets)
	if wire == nil {
		wire = sys
		if systemRetry {
			o.pace.refusal = refusalTime
		}
	}
	s.engine = newScanner(o.pace, wire, inv.Now)
	s.engine.warn = s.warnProbe
	s.engine.opened = s.discovered
	if inv.Gate != nil {
		s.engine.gate = inv.Gate.Wait
	}
	err = s.run(ctx)
	sys.tasks.Wait()
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err == nil:
		return applet.Exit(0)
	}
	var we *writeError
	if errors.As(err, &we) {
		if we.path == "" {
			return inv.WriteError(we.err)
		}
		inv.Errorf("writing %s: %s", inv.QuoteFile(we.path), applet.ErrorText(we.err))
		return applet.Exit(failStatus)
	}
	inv.Errorf("%s", applet.SafeText(err.Error()))
	return applet.Exit(failStatus)
}

// written returns the result of a run that only wrote a text.
func written(inv *applet.Invocation, err error) applet.Result {
	if err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// writeError is the error of a write to the output path, or to the standard
// output when path is "".
type writeError struct {
	path string
	err  error
}

func (e *writeError) Error() string { return "writing " + e.path + ": " + e.err.Error() }
func (e *writeError) Unwrap() error { return e.err }

// run does the work.
func (s *scan) run(ctx context.Context) (err error) {
	list, err := s.choosePorts()
	if err != nil {
		return err
	}
	done, err := s.openTargets(ctx)
	if err != nil {
		return err
	}
	defer done()
	s.reports = &reports{inv: s.inv, o: s.options, names: s.names}
	defer func() {
		out, cerr := s.reports.close()
		if cerr != nil && err == nil {
			err = &writeError{out.path, cerr}
		}
	}()
	if name, err := s.reports.open(); err != nil {
		return fmt.Errorf("opening %s: %s", s.inv.QuoteFile(name), applet.ErrorText(err))
	}
	s.reports.begin(list)
	for {
		if err := s.flush(); err != nil {
			return err
		}
		group, err := s.group(ctx)
		if err != nil {
			return err
		}
		if len(group) == 0 {
			break
		}
		s.reports.total += uint64(len(group))
		if err := s.scan(ctx, group); err != nil {
			return err
		}
	}
	if s.reports.total == 0 {
		s.inv.Errorf("there is no target to scan")
	} else if s.job == scanPorts && s.reports.up == 0 {
		s.reports.screen.printf("Note: No host answered. A firewall can hide a host. The option -Pn scans it all the same.\n")
	}
	s.reports.end()
	return s.flush()
}

// flush writes what the outputs hold.
func (s *scan) flush() error {
	if out, err := s.reports.flush(); err != nil {
		return &writeError{out.path, err}
	}
	return nil
}

// choosePorts sets the ports of the scan, and returns them in their order.
func (s *scan) choosePorts() ([]uint16, error) {
	if s.job != scanPorts {
		return nil, nil
	}
	var set *portSet
	switch {
	case s.portsGiven:
		var other bool
		var err error
		if set, other, err = s.names.parsePorts(s.portList); err != nil {
			return nil, err
		}
		if other {
			s.inv.Errorf("hail scans TCP only, so it leaves out the ports of other protocols")
		}
	case s.fast || s.top > 0:
		set = new(portSet)
		for p := range 65536 {
			set.add(p)
		}
	default:
		set = s.names.usual()
	}
	if s.noPorts != "" {
		out, _, err := s.names.parsePorts(s.noPorts)
		if err != nil {
			return nil, fmt.Errorf("--exclude-ports: %w", err)
		}
		for i := range set {
			set[i] &^= out[i]
		}
	}
	if s.fast && s.top == 0 {
		s.top = fastPorts
	}
	if s.top > 0 {
		set = s.names.top(s.top, set)
	}
	list := set.list()
	if len(list) == 0 {
		return nil, errNoPorts
	}
	s.ports, s.order = make([]probe, len(list)), make([]int32, len(list))
	for i, p := range list {
		s.ports[i], s.order[i] = probe{port: p}, int32(i)
	}
	if !s.inOrder {
		rand.Shuffle(len(s.order), func(i, j int) { s.order[i], s.order[j] = s.order[j], s.order[i] })
	}
	return list, nil
}

// openTargets makes the source of the targets. done closes its file.
func (s *scan) openTargets(ctx context.Context) (done func(), err error) {
	done = func() {}
	find := finder{s.inv, s.six}
	s.source = &source{
		finder: find,
		words:  listOf(s.targets),
		warn: func(text string, err error) {
			s.inv.Errorf("the target %s is left out: %v", s.inv.Quote(applet.SafeText(text)), err)
		},
		several: func(sp *spec) {
			s.inv.Errorf("%s has %d addresses. The scan takes %s", applet.SafeName(sp.name), len(sp.others)+1, sp.addr)
		},
	}
	for _, text := range strings.FieldsFunc(s.excluded, func(r rune) bool { return r == ',' }) {
		if err := s.exclude(ctx, text); err != nil {
			return done, err
		}
	}
	if s.excludeFile != "" {
		f, err := s.inv.Open(s.excludeFile)
		if err != nil {
			return done, fmt.Errorf("opening %s: %s", s.inv.QuoteFile(s.excludeFile), applet.ErrorText(err))
		}
		defer f.Close()
		for next := wordsOf(f); ; {
			text, err := next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return done, fmt.Errorf("reading %s: %s", s.inv.QuoteFile(s.excludeFile), applet.ErrorText(err))
			}
			if err := s.exclude(ctx, text); err != nil {
				return done, err
			}
		}
	}
	switch s.listFile {
	case "":
	case "-":
		s.source.words = joined(s.source.words, wordsOf(&input{s.inv, ctx.Done()}))
	default:
		f, err := s.inv.Open(s.listFile)
		if err != nil {
			return done, fmt.Errorf("opening %s: %s", s.inv.QuoteFile(s.listFile), applet.ErrorText(err))
		}
		done = func() { closeFile(f) }
		s.source.words = joined(s.source.words, wordsOf(f))
	}
	return done, nil
}

// closeFile closes a file that the applet only read.
func closeFile(f vfs.File) { _ = f.Close() }

// exclude adds the target text to the ones that the scan leaves out. A name
// that has no address ends the run, because the scan would reach that host.
func (s *scan) exclude(ctx context.Context, text string) error {
	sp, err := s.source.find(ctx, text)
	if err == nil {
		err = s.source.skip.add(sp)
	}
	if err != nil {
		return fmt.Errorf("cannot exclude %s: %w", s.inv.Quote(applet.SafeText(text)), err)
	}
	return nil
}

// input is the standard input, whose reads end when stop closes.
type input struct {
	inv  *applet.Invocation
	stop <-chan struct{}
}

func (r *input) Read(p []byte) (int, error) {
	n, stopped, err := r.inv.ReadInput(p, r.stop)
	if stopped {
		return 0, io.EOF
	}
	return n, err
}

// group returns the next targets, at most groupSize.
func (s *scan) group(ctx context.Context) ([]*target, error) {
	var list []*target
	for len(list) < groupSize {
		t, err := s.source.next(ctx)
		if err != nil {
			return nil, err
		}
		if t == nil {
			break
		}
		list = append(list, t)
	}
	return list, nil
}

// scan works on the targets group.
func (s *scan) scan(ctx context.Context, group []*target) error {
	if s.job == listHosts {
		if err := s.lookup(ctx, group); err != nil {
			return err
		}
		for _, t := range group {
			s.reports.listed(t)
		}
		return nil
	}
	hosts := make([]*hostScan, len(group))
	for i, t := range group {
		hosts[i] = &hostScan{target: t}
	}
	if !s.allUp {
		if err := s.search(ctx, hosts); err != nil {
			return err
		}
	}
	isUp := func(h *hostScan) bool { return s.allUp || h.up != silent }
	named := make([]*target, 0, len(hosts))
	for _, h := range hosts {
		if isUp(h) {
			s.reports.up++
		}
		if isUp(h) || s.allNames {
			named = append(named, h.target)
		}
	}
	if err := s.lookup(ctx, named); err != nil {
		return err
	}
	reason := func(h *hostScan) string {
		if s.allUp {
			return "user-set"
		}
		return h.why()
	}
	var scans []*hostScan
	reasonOf := make(map[*hostScan]string)
	for _, h := range hosts {
		switch {
		case !isUp(h):
			s.reports.down(h)
		case s.job == findHosts:
			s.reports.found(h, reason(h))
		default:
			next := &hostScan{target: h.target, probes: s.ports, order: s.order, rtt: h.rtt}
			reasonOf[next] = reason(h)
			scans = append(scans, next)
		}
	}
	for part := range slices.Chunk(scans, max(1, min(groupSize, maxPairs/max(len(s.ports), 1)))) {
		if err := s.scanPorts(ctx, part); err != nil {
			return err
		}
		for _, h := range part {
			s.reports.scanned(h, reasonOf[h])
			if err := s.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// search finds the hosts that are up. It asks each one with an echo request
// of ICMP and with connections to the ports 443 and 80, and the first answer
// ends the search for that host.
func (s *scan) search(ctx context.Context, hosts []*hostScan) error {
	probes := []probe{{echo: true}, {port: 443}, {port: 80}}
	if s.noPorts != "" {
		// --exclude-ports holds for the search too.
		if out, _, err := s.names.parsePorts(s.noPorts); err == nil {
			probes = slices.DeleteFunc(probes, func(p probe) bool { return !p.echo && out.has(int(p.port)) })
		}
	}
	order := make([]int32, len(probes))
	for i := range order {
		order[i] = int32(i)
	}
	for _, h := range hosts {
		h.probes, h.order, h.once = probes, order, true
	}
	if s.pace.begin > 1 {
		// Each host gets only a few probes, so many hosts can wait at once.
		s.engine.window = min(max(s.engine.window, float64(len(hosts))), float64(s.pace.peak))
	}
	const task = "Ping Scan"
	from := s.inv.Now()
	s.reports.beginTask(task)
	s.scanning(hosts, len(probes))
	if err := s.flush(); err != nil {
		return err
	}
	if err := s.engine.run(ctx, hosts); err != nil {
		return err
	}
	s.reports.endTask(task, from, fmt.Sprintf("%d total hosts", len(hosts)))
	return s.flush()
}

// scanPorts scans the ports of hosts.
func (s *scan) scanPorts(ctx context.Context, hosts []*hostScan) error {
	const task = "Connect Scan"
	from := s.inv.Now()
	s.reports.beginTask(task)
	s.scanning(hosts, len(s.ports))
	if err := s.flush(); err != nil {
		return err
	}
	if err := s.engine.run(ctx, hosts); err != nil {
		return err
	}
	late := 0
	for _, h := range hosts {
		if h.timedOut {
			late++
		}
	}
	what := fmt.Sprintf("%d total ports", len(hosts)*len(s.ports))
	if late > 0 {
		what = fmt.Sprintf("%d %s timed out", late, plural(late, "host", "hosts"))
	}
	s.reports.endTask(task, from, what)
	return s.flush()
}

// scanning tells a person which hosts the engine asks now.
func (s *scan) scanning(hosts []*hostScan, ports int) {
	if s.verbosity == 0 {
		return
	}
	word := plural(ports, "port", "ports")
	if len(hosts) == 1 {
		s.reports.screen.printf("Scanning %s [%d %s]\n", hosts[0].label(), ports, word)
		return
	}
	s.reports.screen.printf("Scanning %d hosts [%d %s/host]\n", len(hosts), ports, word)
}

// discovered tells a person about an open port at once.
func (s *scan) discovered(h *hostScan, port uint16) {
	if s.verbosity == 0 {
		return
	}
	s.reports.screen.printf("Discovered open port %d/tcp on %s\n", port, h.addr)
	// The next flush reports an error of this write.
	if s.reports.screen != nil {
		_ = s.reports.screen.w.Flush()
	}
}

// warnProbe writes the error err of a probe that says nothing about the port,
// once for each error.
func (s *scan) warnProbe(h *hostScan, p probe, err error) {
	text := applet.ErrorText(err)
	var oe *net.OpError
	if errors.As(err, &oe) {
		text = applet.ErrorText(oe.Err)
	}
	if s.warned[text] {
		return
	}
	s.warned[text] = true
	s.inv.Errorf("the system cannot connect to port %d of %s: %s", p.port, h.addr, text)
}

const (
	// lookups is how many names the applet asks DNS for at the same time.
	lookups = 32
	// nameTime is the longest wait for a name.
	nameTime = 5 * time.Second
	// deafDNS is how many lookups without any answer end the lookups.
	deafDNS = lookups
)

// lookup finds the names of the addresses of list in DNS.
func (s *scan) lookup(ctx context.Context, list []*target) error {
	if s.noNames || s.noDNS || len(list) == 0 {
		return nil
	}
	const task = "DNS lookup of names"
	from := s.inv.Now()
	if s.verbosity > 0 {
		s.reports.beginTask(task)
	}
	var next atomic.Int64
	tasks := make([]*applet.Task, min(lookups, len(list)))
	for i := range tasks {
		tasks[i] = applet.Go(func() {
			for ctx.Err() == nil {
				n := int(next.Add(1)) - 1
				if n >= len(list) || s.spokenDNS.Load() == 0 && s.silentDNS.Load() >= deafDNS {
					return
				}
				list[n].ptr = s.nameOf(ctx, list[n])
			}
		})
	}
	for _, t := range tasks {
		if err := t.Wait(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.spokenDNS.Load() == 0 && s.silentDNS.Load() >= deafDNS {
		s.noDNS = true
		s.inv.Errorf("DNS does not answer, so the scan shows no more names. The option -n asks for none")
	}
	if s.verbosity > 0 {
		s.reports.endTask(task, from, fmt.Sprintf("%d total %s", len(list), plural(len(list), "host", "hosts")))
	}
	return nil
}

// nameOf returns the name of t in DNS, or "".
func (s *scan) nameOf(ctx context.Context, t *target) string {
	lctx, cancel := context.WithTimeout(ctx, nameTime)
	defer cancel()
	name, err := s.inv.LookupAddr(lctx, t.addr.String())
	var ne net.Error
	if err != nil && (lctx.Err() != nil || errors.As(err, &ne) && ne.Timeout()) {
		s.silentDNS.Add(1)
		return ""
	}
	s.spokenDNS.Add(1)
	if err != nil {
		return ""
	}
	return name
}
