package nmap

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"time"

	"github.com/xo/hail/applet"
)

// This file holds the engine of the scan. It runs on one goroutine. It sends
// probes through a network, and the network gives back the answers one at a
// time, so that a test can give the engine a network and a clock in memory.

// probe is a question to a host: a connection to a port, or an echo request
// of ICMP.
type probe struct {
	port uint16
	echo bool
}

// outcome is what came of a probe.
type outcome uint8

const (
	// silent says that no answer came in time.
	silent outcome = iota
	// opened says that the port took the connection.
	opened
	// refused says that the host refused the connection.
	refused
	// reset says that the host took the connection back.
	reset
	// replied says that the host sent an echo reply.
	replied
	// noHost, noNet and prohibited say that the system or a router cannot or
	// does not send to the host.
	noHost
	noNet
	prohibited
	// noProto says that the host has no TCP.
	noProto
	// failed is any other error of the system.
	failed
	// busy says that the system has no socket or no port left now.
	busy
	// noEcho says that this user or this system cannot send ICMP.
	noEcho
	// canceled says that the engine no longer needs the answer.
	canceled
)

// reasons holds the words of --reason and of the reports.
var reasons = [...]string{
	silent: "no-response", opened: "syn-ack", refused: "conn-refused", reset: "reset", replied: "echo-reply",
	noHost: "host-unreach", noNet: "net-unreach", prohibited: "admin-prohibited", noProto: "proto-unreach",
	failed: "connect-error", busy: "no-response", noEcho: "no-response", canceled: "no-response",
}

// alive reports whether the outcome shows that the host is up.
func (o outcome) alive() bool { return o >= opened && o <= replied }

// state is the state of a port.
type state uint8

const (
	filtered state = iota
	closed
	open
)

// states holds the words for the states.
var states = [...]string{filtered: "filtered", closed: "closed", open: "open"}

// state returns the state of a port whose probe had the outcome o.
func (o outcome) state() state {
	switch o {
	case opened:
		return open
	case refused, reset:
		return closed
	}
	return filtered
}

// answer is the end of a probe.
type answer struct {
	h *hostScan
	// index is the place of the probe in the probes of h, and round is the
	// round that sent it.
	index int32
	round int

	out outcome
	// rtt is the time from the probe to its answer. It is negative when the
	// network does not know it.
	rtt time.Duration
	// err is the error of the system for failed and busy.
	err error
}

// network sends the probes of a scan.
type network interface {
	// start sends the probe p to the host addr. next gives its answer, with
	// the fields of a that the caller set. The probe ends after wait, or when
	// ctx ends, and a then has the outcome silent or canceled.
	start(ctx context.Context, a answer, addr netip.Addr, p probe, wait time.Duration)
	// next returns the next answer. It waits at most for d, or without a
	// limit when d is negative. ok is false when d passed or ctx ended first.
	next(ctx context.Context, d time.Duration) (a answer, ok bool)
}

// pace says how fast a scan goes.
type pace struct {
	// first is the wait for an answer before the engine knows the host. Later
	// the wait is between least and most.
	first, least, most time.Duration
	// retries is the most times that the engine sends a probe again.
	retries int
	// begin and peak are the numbers of probes that wait at the same time, at
	// the start and at most.
	begin, peak int
	// delay is the time between two probes to a host.
	delay time.Duration
	// minRate and maxRate are numbers of probes in a second, or 0.
	minRate, maxRate float64
	// hostTime is the longest time for the ports of a host, or 0.
	hostTime time.Duration
	// refusal is how long the system itself tries again when a host refuses a
	// connection. Windows does this. A shorter wait would take a closed port
	// for a filtered one.
	refusal time.Duration
	// sockets is the most sockets that can be open at the same time.
	sockets int
}

// estimate is the time that a host takes for an answer, as RFC 6298 smooths
// it.
type estimate struct {
	mean, spread time.Duration
	// least is the shortest time. The reports show it, because a scan of many
	// ports at once makes each answer slower than the network is.
	least time.Duration
	known bool
}

// add adds the time d of an answer.
func (e *estimate) add(d time.Duration) {
	if !e.known {
		e.mean, e.spread, e.least, e.known = d, d/2, d, true
		return
	}
	e.least = min(e.least, d)
	e.spread += ((e.mean - d).Abs() - e.spread) / 4
	e.mean += (d - e.mean) / 8
}

// wait returns how long the engine waits for an answer in the round round.
func (e *estimate) wait(p *pace, round int) time.Duration {
	d := p.first
	if e.known {
		d = e.mean + 4*e.spread
	}
	d = min(max(d, p.least), p.most)
	// Each round waits longer, because a slow answer looks like a lost one.
	for range round {
		d = min(2*d, p.most)
	}
	return d
}

// hostScan is the scan of one host.
type hostScan struct {
	*target
	// probes holds the probes. Hosts share it, and order, which holds the
	// places of the probes in the order in which the engine sends them.
	probes []probe
	order  []int32
	// once ends the scan at the first answer that shows that the host is up.
	once bool

	// found holds the outcome of each probe.
	found []outcome
	// up is the first outcome that shows that the host is up, or silent.
	up       outcome
	rtt      estimate
	timedOut bool
	// started and ended are the times of the first probe and of the end.
	started, ended time.Time

	// todo holds the probes of this round, and sent is how many of them went
	// out. again holds the probes that found no socket, and quiet the ones
	// with no answer in this round.
	todo         []int32
	sent         int
	again, quiet []int32
	round        int
	// late is the last round that brought an answer to a probe that had none
	// before. It shows that the network loses packets.
	late     int
	inFlight int
	// short counts the pauses in a row after the system had no address or no
	// port for a probe, and paused is the end of the last one.
	short  int
	paused time.Time
	// ready is the time when the next probe can go out.
	ready  time.Time
	done   bool
	ctx    context.Context
	cancel context.CancelFunc
}

// waiting reports whether h has a probe to send in this round.
func (h *hostScan) waiting() bool { return !h.done && (h.sent < len(h.todo) || len(h.again) > 0) }

// scanner is the engine.
type scanner struct {
	pace
	net network
	now func() time.Time
	// gate waits while the job of the applet is stopped, or is nil.
	gate func(context.Context) error
	// opened gets each open port when the engine finds it, or is nil.
	opened func(h *hostScan, port uint16)
	// warn writes a message about an error of the system.
	warn func(h *hostScan, p probe, err error)

	live     []*hostScan
	inFlight int
	// window is how many probes can wait at the same time now. It grows with
	// the answers, and gets smaller when the network loses packets.
	window float64
	// cut is the time when the window can get smaller again.
	cut time.Time
	// start and sent give the rate of the probes, for minRate.
	start time.Time
	sent  int
	// slot is the time when maxRate or a lack of sockets lets the next probe
	// go out.
	slot time.Time
	// turn is the place of the host that is next.
	turn int
	// short counts the pauses in a row after a probe found no socket, and
	// paused is the end of the last one.
	short  int
	paused time.Time
	// noICMP says that the network cannot send echo requests.
	noICMP bool
}

const (
	// leastWindow is the smallest window after a loss.
	leastWindow = 4
	// catchUp is how much of a late start maxRate makes up for.
	catchUp = 100 * time.Millisecond
	// maxShort is how many pauses in a row can bring no socket, and fewShort
	// is how many can bring no address to send from.
	maxShort = 24
	fewShort = 4
	// shortPause is the first pause, and each next one is longer by as much,
	// up to longPause.
	shortPause = 20 * time.Millisecond
	longPause  = 500 * time.Millisecond
)

// newScanner returns an engine with the pace p.
func newScanner(p pace, net network, now func() time.Time) *scanner {
	return &scanner{pace: p, net: net, now: now, window: float64(p.begin)}
}

// run scans hosts, and returns when each one ended. It returns the error of
// ctx when ctx ends first.
func (s *scanner) run(ctx context.Context, hosts []*hostScan) error {
	s.live = slices.Clone(hosts)
	s.start, s.sent = s.now(), 0
	defer func() {
		for _, h := range hosts {
			h.cancel()
		}
		// No probe goes on after run.
		for s.inFlight > 0 {
			if _, ok := s.net.next(context.WithoutCancel(ctx), -1); !ok {
				return
			}
			s.inFlight--
		}
	}()
	for _, h := range hosts {
		h.ctx, h.cancel = context.WithCancel(ctx)
		h.todo, h.found = h.order, make([]outcome, len(h.probes))
	}
	for {
		if s.gate != nil {
			if err := s.gate(ctx); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		now := s.now()
		s.retire(now)
		if len(s.live) == 0 {
			return nil
		}
		wait := s.send(now)
		if s.inFlight == 0 && wait < 0 {
			if slices.ContainsFunc(s.live, (*hostScan).waiting) {
				return errors.New("the scan has nothing to wait for")
			}
			// The last probes were echo requests, which the system cannot
			// send. The hosts have nothing left to ask.
			continue
		}
		if a, ok := s.net.next(ctx, wait); ok {
			s.inFlight--
			if err := s.take(a); err != nil {
				return err
			}
		}
	}
}

// retire ends the hosts that have nothing left to ask, or no time, and starts
// the next round of the others.
func (s *scanner) retire(now time.Time) {
	s.live = slices.DeleteFunc(s.live, func(h *hostScan) bool {
		if s.hostTime > 0 && !h.done && !h.once && !h.started.IsZero() && now.Sub(h.started) >= s.hostTime {
			h.timedOut = true
			h.end(now)
		}
		for !h.done && h.inFlight == 0 && !h.waiting() {
			if len(h.quiet) == 0 || h.round >= min(s.retries, h.late+1) {
				h.end(now)
				break
			}
			h.todo, h.sent, h.quiet = h.quiet, 0, nil
			h.round++
		}
		return h.done
	})
}

// end ends the scan of h, and the probes that still wait.
func (h *hostScan) end(now time.Time) {
	h.done, h.ended = true, now
	h.cancel()
}

// send sends each probe that can go out now. It returns how long the engine
// can wait for an answer before it must do something, or a negative time when
// only an answer brings it on.
func (s *scanner) send(now time.Time) time.Duration {
	wait := time.Duration(-1)
	until := func(t time.Time) {
		if d := max(t.Sub(now), 0); wait < 0 || d < wait {
			wait = d
		}
	}
	for s.inFlight < s.sockets {
		if s.slot.After(now) {
			until(s.slot)
			break
		}
		if float64(s.inFlight) >= math.Floor(s.window) {
			if s.minRate <= 0 {
				break
			}
			// The rate that the user asks for goes before the window.
			due := s.start.Add(time.Duration(float64(s.sent) / s.minRate * float64(time.Second)))
			if due.After(now) {
				until(due)
				break
			}
		}
		h := s.pick(now)
		if h == nil {
			for _, h := range s.live {
				if h.waiting() {
					until(h.ready)
				}
			}
			break
		}
		s.probe(h, now)
	}
	if s.hostTime > 0 {
		for _, h := range s.live {
			if !h.started.IsZero() && !h.once {
				until(h.started.Add(s.hostTime))
			}
		}
	}
	return wait
}

// pick returns the next host that has a probe to send now, or nil. The hosts
// take turns.
func (s *scanner) pick(now time.Time) *hostScan {
	for range s.live {
		s.turn = (s.turn + 1) % len(s.live)
		if h := s.live[s.turn]; h.waiting() && !h.ready.After(now) {
			return h
		}
	}
	return nil
}

// probe sends the next probe of h.
func (s *scanner) probe(h *hostScan, now time.Time) {
	var i int32
	if n := len(h.again); n > 0 {
		i = h.again[n-1]
		h.again = h.again[:n-1]
	} else {
		i = h.todo[h.sent]
		h.sent++
	}
	p := h.probes[i]
	if p.echo && s.noICMP {
		return
	}
	if h.started.IsZero() {
		h.started = now
	}
	wait := h.rtt.wait(&s.pace, h.round)
	if !p.echo && s.refusal > 0 {
		wait = max(wait, s.refusal)
	}
	h.ready = now.Add(s.delay)
	if s.maxRate > 0 {
		if early := now.Add(-catchUp); s.slot.Before(early) {
			s.slot = early
		}
		if s.sent == 0 && s.slot.Before(now) {
			s.slot = now
		}
		s.slot = s.slot.Add(time.Duration(float64(time.Second) / s.maxRate))
	}
	h.inFlight++
	s.inFlight++
	s.sent++
	s.net.start(h.ctx, answer{h: h, index: i, round: h.round, rtt: -1}, h.addr, p, wait)
}

// take takes the answer a.
func (s *scanner) take(a answer) error {
	h, p := a.h, a.h.probes[a.index]
	h.inFlight--
	if h.done || a.out == canceled {
		return nil
	}
	switch {
	case a.out != busy:
		s.short, h.short = 0, 0
	case !noAddress(a.err):
		return s.wait(a)
	case h.short < fewShort:
		h.wait(a.index, s.now())
		return nil
	default:
		// The pauses did not help, so the system has no address for this
		// host, or refuses the port itself, as macOS refuses port 0.
		// h.short stays, so that the next probe needs no pause.
		a.out = failed
	}
	switch a.out {
	case noEcho:
		s.noICMP = true
		return nil
	case silent:
		h.quiet = append(h.quiet, a.index)
		// Silence alone is no sign of a full network: a firewall is silent
		// too. So the window grows, but slowly.
		s.grow(0.25)
		return nil
	case failed:
		s.warn(h, p, a.err)
	}
	h.found[a.index] = a.out
	if a.out.alive() {
		if a.rtt >= 0 && (a.out != refused || s.refusal == 0) {
			h.rtt.add(a.rtt)
		}
		if h.up == silent {
			h.up = a.out
		}
	}
	h.late = max(h.late, a.round)
	if now := s.now(); a.round == 0 {
		s.grow(1)
	} else if !s.cut.After(now) {
		// The first probe to this port got lost. The probes of one window
		// get lost together, so they count once.
		s.window = max(s.window/2, min(leastWindow, float64(s.begin)))
		s.cut = now.Add(h.rtt.wait(&s.pace, 0))
	}
	if a.out == opened && s.opened != nil && !h.once {
		s.opened(h, p.port)
	}
	if h.once && a.out.alive() {
		h.end(s.now())
	}
	return nil
}

// grow makes the window larger by d, up to its peak.
func (s *scanner) grow(d float64) { s.window = min(s.window+d, float64(s.peak)) }

// wait puts back the probe with the index i, for which the system had no
// address or no port. h gets a pause, and the other hosts go on.
func (h *hostScan) wait(i int32, now time.Time) {
	h.again = append(h.again, i)
	if h.paused.After(now) {
		// The probes that went out together fail together, and count once.
		return
	}
	h.short++
	h.paused = now.Add(time.Duration(h.short) * shortPause)
	if h.paused.After(h.ready) {
		h.ready = h.paused
	}
}

// wait takes the answer a of a probe that found no socket. The probe goes out
// again after a pause, and fewer probes wait at the same time.
func (s *scanner) wait(a answer) error {
	a.h.again = append(a.h.again, a.index)
	now := s.now()
	if s.paused.After(now) {
		return nil
	}
	s.short++
	if s.short > maxShort {
		return fmt.Errorf("the system gives no more sockets: %s", applet.ErrorText(a.err))
	}
	s.window = max(s.window/2, 1)
	s.paused = now.Add(min(time.Duration(s.short)*shortPause, longPause))
	if s.paused.After(s.slot) {
		s.slot = s.paused
	}
	return nil
}
