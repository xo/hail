// Package mtr is the applet mtr. It sends echo requests of ICMP that end at
// each router on the way to a host, and shows the loss and the times of each
// one, after mtr 0.96 (W257, D88). It reaches the network only through the
// part Pinger of the host, so a test runs it on a network in memory.
package mtr

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// Mtr is the applet mtr.
var Mtr = &applet.Command{Name: "mtr", Run: run}

const (
	// firstHops is the number of routers that mtr expects before it knows
	// the way. It sets the time between two requests of the first cycle.
	firstHops = 10
	// firstSeq is the number of the first request, as in mtr.
	firstSeq = 33000
	// headerSize is the size of the header of an echo request.
	headerSize = 8
	// maxHops is the most routers that mtr takes.
	maxHops = 255
	// tooBig is the type of the message of ICMPv6 about a packet that is too
	// large for a link, which says nothing about the way.
	tooBig = 2
	// minSize and maxSize limit the size of a packet.
	minSize, maxSize = 28, 4470
)

// probe is a request that has no answer yet.
type probe struct {
	// hop is the number of the router, from 0, and index the number of
	// the request for it.
	hop, index int
	at         time.Time
}

// tracer is one run of mtr for one host.
type tracer struct {
	inv *applet.Invocation
	o   options
	// host is the host as the user gave it, and local the name of this
	// host.
	host, local string
	dst         netip.Addr
	sock        *applet.PingSocket
	names, info *names
	wake        *waker
	out         *bufio.Writer

	hops []hop
	// probes holds the requests on their way, by their number.
	probes map[uint16]probe
	seq    uint16
	// at is the number of the next router to ask, and cycles counts the
	// cycles that ended.
	at, cycles int
	// step is the time between two requests, and next the time of the next
	// one. end is the time when mtr stops to wait for answers after its
	// last cycle, or the zero Time.
	step      time.Duration
	next, end time.Time
	paused    bool
	started   time.Time
}

// view shows the state of a run while it goes on.
type view interface {
	// sent tells the view that the request seq went to the router hop.
	sent(hop int, seq uint16)
	// answered tells the view that the request seq to the router hop has
	// its answer. first is true for a new address of the router.
	answered(hop int, seq uint16, first bool)
	// update tells the view that a wait ended.
	update()
	// finish writes the end of the run.
	finish()
}

// run runs mtr.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o, res, ok := parse(inv)
	if !ok {
		return res
	}
	if o.interval < time.Second && !isRoot(inv) {
		inv.Errorf("non-root users cannot request an interval < 1.0 seconds")
		return applet.Exit(1)
	}
	local := "localhost"
	if sys := inv.Host.System; sys != nil {
		if u, err := sys.Uname(); err == nil && u.Nodename != "" {
			local = applet.SafeName(u.Nodename)
		}
	}
	status := 0
	for _, host := range o.hosts {
		t := &tracer{inv: inv, o: o, host: host, local: local, out: bufio.NewWriter(inv.Stdout), wake: &waker{}}
		st, goOn := t.trace(ctx)
		if err := t.out.Flush(); err != nil && ctx.Err() == nil {
			return inv.WriteError(err)
		}
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		status = max(status, st)
		if !goOn {
			break
		}
	}
	return applet.Exit(status)
}

// isRoot reports whether root runs mtr.
func isRoot(inv *applet.Invocation) bool {
	if inv.Host.Users == nil {
		return false
	}
	ids, err := inv.Host.Users.IDs()
	return err == nil && ids.UID == 0
}

// trace runs mtr for the host of t. goOn says that the next host has its
// turn.
func (t *tracer) trace(ctx context.Context) (status int, goOn bool) {
	a, _, err := t.inv.FindHost(ctx, t.host, t.o.family)
	if err != nil {
		if ctx.Err() == nil {
			t.inv.Errorf("Failed to resolve host: %s: %s", applet.SafeName(t.host), err)
		}
		return 1, true
	}
	t.dst = a
	if s := t.o.source; s.IsValid() && s.Is4() != a.Is4() {
		t.inv.Errorf("invalid local address")
		return 1, false
	}
	if err := t.open(ctx); err != nil {
		if ctx.Err() == nil {
			t.openError(err)
		}
		return 1, false
	}
	defer func() { _ = t.sock.Close() }()
	t.names = &names{wake: t.wake, found: make(map[netip.Addr]string), limit: nameWait, look: func(ctx context.Context, a netip.Addr) (string, error) {
		return t.inv.LookupAddr(ctx, a.String())
	}}
	t.info = t.newInfo()
	defer t.names.settle()
	defer t.info.settle()
	// The end of ctx ends the lookups.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	t.hops = make([]hop, maxHops)
	t.seq = firstSeq
	t.started = t.inv.Now()
	t.reset()

	var v view
	switch t.o.output {
	case outScreen:
		s, err := newScreen(ctx, t)
		if err != nil {
			t.inv.Errorf("cannot use the terminal: %s: give -r for a report", applet.ErrorText(err))
			return 1, false
		}
		defer s.close()
		return t.loop(ctx, s, s), !s.quit
	case outRaw:
		v = &rawView{t: t, named: make(map[int]bool)}
	case outSplit:
		v = &splitView{t: t}
	default:
		if t.o.output == outReport {
			t.printf("Start: %s\n", t.clockText(t.started))
			_ = t.out.Flush()
		}
		v = &reportView{t: t}
	}
	return t.loop(ctx, v, nil), true
}

// printf writes to the output, which loop flushes.
func (t *tracer) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(t.out, format, args...)
}

// open opens the socket to the host with the options of t.
func (t *tracer) open(ctx context.Context) error {
	sock, err := t.inv.PingerOf().OpenPing(ctx, applet.PingOptions{
		Dst: t.dst, Source: t.o.source, Interface: t.o.device, TOS: t.o.tos,
		Size: maxSize, Wait: t.o.grace,
	})
	if err != nil {
		return err
	}
	t.sock = sock
	return nil
}

// openError writes the error err of the socket.
func (t *tracer) openError(err error) {
	var se *os.SyscallError
	if !errors.As(err, &se) {
		if errors.Is(err, errors.ErrUnsupported) {
			t.inv.Errorf("%v on this system", err)
			return
		}
		t.inv.Errorf("%s", applet.ErrorText(err))
		return
	}
	text := applet.ErrorText(se.Err)
	switch {
	case se.Syscall == "connect":
		t.inv.Errorf("udp socket connect failed: %s", text)
	case se.Syscall == "bind":
		t.inv.Errorf("Address not available")
	case t.o.device != "" && strings.HasSuffix(se.Syscall, " "+t.o.device):
		t.inv.Errorf("no such interface")
	case se.Syscall == "socket" && (errors.Is(se.Err, syscall.EPERM) || errors.Is(se.Err, syscall.EACCES)):
		t.inv.Errorf("socket: %s", text)
		t.inv.Errorf("this system lets only root send ICMP, and hail is never setuid root")
	default:
		t.inv.Errorf("%s: %s", se.Syscall, text)
	}
}

// reset forgets what t knows of the routers, and starts a new cycle.
func (t *tracer) reset() {
	clear(t.hops)
	t.probes = make(map[uint16]probe)
	t.at = t.o.first - 1
	t.step = t.o.interval / firstHops
	t.next = t.inv.Now()
}

// loop sends the requests and reads the answers until the last cycle ends,
// or until the user ends mtr on the screen s. It returns the status.
func (t *tracer) loop(ctx context.Context, v view, s *screen) int {
	for {
		wctx := t.wake.wait(ctx)
		if s != nil && !s.events(ctx) {
			break
		}
		if ctx.Err() != nil {
			return 1
		}
		if g := t.inv.Gate; g != nil && g.Wait(ctx) != nil {
			return 1
		}
		now := t.inv.Now()
		if !t.end.IsZero() && !now.Before(t.end) {
			break
		}
		if t.end.IsZero() && !t.paused && !now.Before(t.next) {
			if t.o.cycles >= 0 && t.cycles >= t.o.cycles {
				t.end = now.Add(t.o.grace)
			} else if err := t.send(v, now); err != nil {
				if s != nil {
					s.close()
				}
				t.inv.Errorf("%s", sendText(err))
				return 1
			}
		}
		v.update()
		if t.out.Flush() != nil {
			// run gives the error of the write.
			return 1
		}
		until := t.next
		switch {
		case !t.end.IsZero():
			until = t.end
		case t.paused:
			// The keys end the wait.
			until = now.Add(time.Hour)
		}
		if s != nil {
			until = s.until(now, until)
		}
		a, ok, err := t.sock.Receive(wctx, max(until.Sub(now), 0))
		switch {
		case ok:
			t.answer(ctx, v, a)
		case err != nil && wctx.Err() == nil:
			if s != nil {
				s.close()
			}
			t.inv.Errorf("%s", sendText(err))
			return 1
		}
	}
	if s == nil {
		t.names.settle()
		t.info.settle()
	}
	for i := range t.hops {
		// No answer comes any more.
		t.hops[i].waiting = false
	}
	v.finish()
	return 0
}

// sendText returns the text of the error err of a system call.
func sendText(err error) string {
	var se *os.SyscallError
	if errors.As(err, &se) {
		return se.Syscall + ": " + applet.ErrorText(se.Err)
	}
	return applet.ErrorText(err)
}

// send sends the next request, and ends the cycle when the request before
// it reached the host.
func (t *tracer) send(v view, now time.Time) error {
	i, seq := t.at, t.seq
	if t.seq++; t.seq < firstSeq {
		t.seq = firstSeq
	}
	h := &t.hops[i]
	t.probes[seq] = probe{hop: i, index: h.sent, at: now}
	h.send()
	v.sent(i, seq)
	if err := t.sock.Send(seq, i+1, t.data()); err != nil {
		// A route that is gone for a moment loses the request.
		if !softError(err) {
			return err
		}
	}
	t.at++
	if t.cycleEnds(i) {
		t.cycles++
		t.at = t.o.first - 1
		t.step = t.o.interval / time.Duration(max(min(i+1, t.count()), 1))
	}
	t.next = now.Add(t.step)
	return nil
}

// softError reports whether err is an error of the network, and not of the
// request.
func softError(err error) bool {
	for _, no := range []syscall.Errno{
		syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.ENETDOWN, syscall.ENOBUFS, syscall.EAGAIN, syscall.ECONNREFUSED,
	} {
		if errors.Is(err, no) {
			return true
		}
	}
	return false
}

// cycleEnds reports whether the request to the router i is the last one of
// its cycle: the host answered, i is the last router that the user wants, or
// too many routers in front of i give no answer.
func (t *tracer) cycleEnds(i int) bool {
	if i+1 >= t.o.last {
		return true
	}
	unknown := 0
	for j := t.o.first - 1; j <= i; j++ {
		switch a := t.hops[j].addr; {
		case a == t.dst:
			return true
		case !a.IsValid() && j < i:
			unknown++
		}
	}
	return unknown > t.o.unknown
}

// data returns the data of the next request. The size of a packet counts the
// headers of IP and ICMP.
func (t *tracer) data() []byte {
	size := t.o.size
	if size < 0 {
		size = minSize + rand.IntN(-size-minSize+1)
	}
	head := 20
	if t.dst.Is6() {
		head = 40
	}
	b := make([]byte, max(size-head-headerSize, 0))
	fill := byte(t.o.pattern)
	if t.o.pattern < 0 {
		fill = byte(rand.IntN(256))
	}
	for i := range b {
		b[i] = fill
	}
	return b
}

// answer takes the answer a.
func (t *tracer) answer(ctx context.Context, v view, a applet.PingAnswer) {
	p, ok := t.probes[a.Seq]
	if !ok || a.Kind == applet.PingOther || t.dst.Is6() && a.Type == tooBig {
		return
	}
	delete(t.probes, a.Seq)
	rtt := a.RTT
	if rtt < 0 {
		rtt = max(t.inv.Now().Sub(p.at), 0)
	}
	from := a.From.WithZone("").Unmap()
	h := &t.hops[p.hop]
	first := h.meet(from, t.o.paths)
	h.failure = ""
	if a.Kind == applet.PingUnreachable && !isPort(t.dst.Is6(), a) {
		h.failure = "no route to host"
	}
	h.answer(p.index, rtt)
	if !t.o.numeric {
		t.names.ask(ctx, from)
	}
	t.askInfo(ctx, from)
	v.answered(p.hop, a.Seq, first)
}

// isPort reports whether a says that only a port is unreachable, so that the
// host itself answered.
func isPort(v6 bool, a applet.PingAnswer) bool {
	if v6 {
		return a.Type == 1 && a.Code == 4
	}
	return a.Type == 3 && a.Code == 3
}

// count returns the number of routers to show: up to the host, or one more
// than the last router that answered.
func (t *tracer) count() int {
	n := 0
	for i := range t.o.last {
		switch h := &t.hops[i]; {
		case !h.addr.IsValid():
		case h.addr == t.dst, h.failure != "":
			return i + 1
		default:
			n = i + 2
		}
	}
	return min(n, t.o.last)
}

// name returns the name of the address a for the output.
func (t *tracer) name(a netip.Addr) string {
	if !a.IsValid() {
		return "???"
	}
	ip := a.String()
	if t.o.numeric {
		return ip
	}
	name := t.names.get(a)
	switch {
	case name == "":
		return ip
	case t.o.both:
		return name + " (" + ip + ")"
	}
	return name
}

// clockText returns the time at as mtr writes it.
func (t *tracer) clockText(at time.Time) string {
	return at.In(t.inv.Zone()).Format("2006-01-02T15:04:05-0700")
}
