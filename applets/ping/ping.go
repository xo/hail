// Package ping is the applet ping, and the applet ping6, which is ping for
// IPv6 only. Both follow ping of iputils (D51, W256). They send echo
// requests of ICMP through the part Pinger of the host, and write each
// answer and the statistics as iputils does. They need no root on Linux,
// macOS and Windows.
package ping

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// Ping is the applet ping.
var Ping = &applet.Command{Name: "ping", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, false)
}}

// Ping6 is the applet ping6, which is ping -6.
var Ping6 = &applet.Command{Name: "ping6", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, true)
}}

const (
	// stampSize is the size of the time at the start of the data of a
	// request. A request with less data has no time.
	stampSize = 16
	// headerSize is the size of the header of a request.
	headerSize = 8
	// floodWait is the longest wait between two requests of a flood that
	// gets no answer.
	floodWait = 10 * time.Millisecond
)

// pinger is one run of ping.
type pinger struct {
	inv  *applet.Invocation
	o    options
	sock *applet.PingSocket
	// host is the name of the destination, as the output names it.
	host string
	dst  netip.Addr
	// root says that the limits of a normal user do not hold.
	root bool
	data []byte

	signals signals
	// names holds the text of each address that sent an answer.
	names map[netip.Addr]string
	err   error

	stats
	// interval is the time between two requests. -A changes it.
	interval time.Duration
	// start is the time of the first request, and last that of the last
	// one. tokens is the time that the requests did not use yet, up to the
	// time of -l requests.
	start, last time.Time
	tokens      time.Duration
	// end is the time when ping stops to wait for answers after its last
	// request, or the zero Time. forever says that it never stops.
	end     time.Time
	forever bool
}

// run runs ping.
func run(ctx context.Context, inv *applet.Invocation, six bool) applet.Result {
	p := &pinger{inv: inv, names: make(map[netip.Addr]string)}
	res, ok := p.parse(six)
	if !ok {
		return res
	}
	p.signals.watch(ctx, inv)
	defer p.signals.close()
	if res, ok := p.open(ctx); !ok {
		return p.result(ctx, res)
	}
	defer p.sock.Close()
	if res, ok := p.begin(); !ok {
		return p.result(ctx, res)
	}
	p.loop(ctx)
	if ctx.Err() == nil {
		p.finish()
	}
	st := 0
	if p.received == 0 || p.o.deadline > 0 && p.received < p.o.count {
		st = 1
	}
	return p.result(ctx, applet.Exit(st))
}

// result returns res, or the end of the applet by a signal or by an error
// of a write.
func (p *pinger) result(ctx context.Context, res applet.Result) applet.Result {
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case p.err != nil:
		return p.inv.WriteError(p.err)
	}
	return res
}

// printf writes to the standard output. It keeps the first error, which
// ends ping.
func (p *pinger) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.inv.Stdout, format, args...)
	}
}

// errorf writes a message to the standard error, after the name that ran
// ping.
func (p *pinger) errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(p.inv.Stderr, "%s: %s\n", p.inv.Name(), fmt.Sprintf(format, args...))
}

// fail writes a message and returns the status 2.
func (p *pinger) fail(format string, args ...any) (applet.Result, bool) {
	p.errorf(format, args...)
	return applet.Exit(2), false
}

// open finds the destination and opens the socket.
func (p *pinger) open(ctx context.Context) (applet.Result, bool) {
	if ids, err := p.usersIDs(); err == nil {
		p.root = ids.UID == 0
	}
	if p.o.preload > 3 && !p.root {
		return p.fail("cannot set preload to value greater than 3: %d", p.o.preload)
	}
	wctx := p.signals.wait(ctx)
	if text := p.lookup(wctx); text != "" {
		if wctx.Err() != nil && ctx.Err() == nil {
			return applet.Killed(applet.SIGINT), false
		}
		return p.fail("%s: %s", p.o.host, text)
	}
	if limit := maxData(p.dst); p.o.size > limit {
		p.errorf("invalid -s value: '%d': out of range: 0 <= value <= %d", p.o.size, limit)
		return applet.Exit(1), false
	}
	if p.o.ttl == 0 && p.o.ttlSet {
		return p.fail("cannot set unicast time-to-live: Invalid argument")
	}
	if len(p.o.pattern) > 0 && !p.o.quiet {
		p.printf("PATTERN: 0x%x\n", p.o.pattern)
	}
	o := applet.PingOptions{
		Dst: p.dst, Interface: p.o.device, TOS: p.o.tos, PathMTU: p.o.pathMTU, ID: p.o.id,
		NoLoop: p.o.noLoop, Size: p.o.size, Wait: p.o.linger,
	}
	if s := p.o.source; s.IsValid() && s.Is4() == p.dst.Is4() {
		o.Source = s
	}
	sock, err := p.inv.PingerOf().OpenPing(ctx, o)
	if call, no := callOf(err); call == "connect" && no == syscall.EACCES {
		// The kernel refuses a broadcast address until the socket asks
		// for it.
		if !p.o.broadcast {
			return p.fail("Do you want to ping broadcast? Then -b. If not, check your local firewall rules")
		}
		p.errorf0("WARNING: pinging broadcast address")
		p.limited = true
		o.Broadcast = true
		sock, err = p.inv.PingerOf().OpenPing(ctx, o)
	}
	if err != nil {
		return p.openError(err)
	}
	p.sock = sock
	p.limited = p.limited || p.dst.IsMulticast()
	return applet.Result{}, true
}

// errorf0 writes a line to the standard error without the name of ping.
func (p *pinger) errorf0(text string) {
	_, _ = fmt.Fprintln(p.inv.Stderr, text)
}

// usersIDs returns the IDs of the process.
func (p *pinger) usersIDs() (applet.IDs, error) {
	if p.inv.Host.Users == nil {
		return applet.IDs{}, errors.ErrUnsupported
	}
	return p.inv.Host.Users.IDs()
}

// callOf returns the system call and the number of the error err, or "".
func callOf(err error) (string, syscall.Errno) {
	var se *os.SyscallError
	if !errors.As(err, &se) {
		return "", 0
	}
	no, _ := se.Err.(syscall.Errno)
	return se.Syscall, no
}

// openError writes the error err of the socket.
func (p *pinger) openError(err error) (applet.Result, bool) {
	if errors.Is(err, errors.ErrUnsupported) {
		return p.fail("%v on this system", err)
	}
	call, no := callOf(err)
	if call == "" {
		return p.fail("%s", applet.ErrorText(err))
	}
	if z := p.dst.Zone(); z != "" && call == "interface "+z {
		return p.fail("%s: Name or service not known", p.o.host)
	}
	p.errorf("%s: %s", call, applet.ErrorText(no))
	if call == "socket" && (no == syscall.EPERM || no == syscall.EACCES) {
		p.errorf("=> this system lets only root send ICMP, and hail is never setuid root")
	}
	return applet.Exit(2), false
}

// maxData returns the most data that a request to a can hold.
func maxData(a netip.Addr) int {
	if a.Is4() {
		return 65535 - 20 - headerSize
	}
	return 65535 - headerSize
}

// begin checks the interval, and writes the first line.
func (p *pinger) begin() (applet.Result, bool) {
	p.interval = p.o.interval
	if p.o.adaptive && !p.o.intervalSet && !p.root {
		p.interval = minInterval
	}
	if p.limited && !p.root && p.interval < time.Second {
		return p.fail("minimal interval for broadcast ping for user must be >= 1000 ms, use -i 1 (or higher)")
	}
	p.data = make([]byte, p.o.size)
	for i := range p.data {
		if n := len(p.o.pattern); n > 0 {
			p.data[i] = p.o.pattern[i%n]
		} else {
			p.data[i] = byte(i)
		}
	}
	p.timing = p.o.size >= stampSize
	from := ""
	if p.o.device != "" || p.o.source.IsValid() || p.o.sticky {
		from = fmt.Sprintf(" from %s %s:", p.sock.Local, p.o.device)
	}
	if p.dst.Is4() {
		p.printf("PING %s (%s)%s %d(%d) bytes of data.\n", p.host, p.dst, from, p.o.size, p.o.size+headerSize+20)
	} else {
		p.printf("PING %s (%s)%s %d data bytes\n", p.host, p.dst, from, p.o.size)
	}
	if p.interval < minInterval && !p.root {
		return p.fail("cannot flood, minimal interval for user must be >= 2 ms, use -i 0.002 (or higher)")
	}
	return applet.Result{}, true
}

// loop sends the requests and reads the answers, until ping has all that it
// asked for, its time ends, or SIGINT ends it.
func (p *pinger) loop(ctx context.Context) {
	p.start = p.inv.Now()
	for p.err == nil {
		wctx := p.signals.wait(ctx)
		stop, status := p.signals.take()
		if status {
			p.status()
		}
		now := p.inv.Now()
		switch {
		case stop, ctx.Err() != nil,
			p.o.count > 0 && p.received+p.errors >= p.o.count,
			p.o.deadline > 0 && (p.errors > 0 || now.Sub(p.start) >= p.o.deadline),
			!p.end.IsZero() && !now.Before(p.end):
			return
		}
		if g := p.inv.Gate; g != nil && g.Wait(ctx) != nil {
			return
		}
		wait := p.next(now)
		if wait == 0 {
			continue
		}
		if p.o.deadline > 0 {
			wait = shorter(wait, p.start.Add(p.o.deadline).Sub(now))
		}
		a, ok, err := p.sock.Receive(wctx, wait)
		switch {
		case ok:
			p.answer(wctx, a)
		case err != nil && wctx.Err() == nil:
			p.errorf("recvmsg: %s", callText(err))
			p.err = nil
			return
		}
	}
}

// shorter returns the shorter one of the waits a and b. A negative a waits
// without a limit.
func shorter(a, b time.Duration) time.Duration {
	if a < 0 || b < a {
		return b
	}
	return a
}

// callText returns the text of the error of a system call, without the name
// of the call.
func callText(err error) string {
	if _, no := callOf(err); no != 0 {
		return applet.ErrorText(no)
	}
	return applet.ErrorText(err)
}

// next sends the next request when it is time for it. It returns how long
// ping can wait for an answer before the next request or the end, and 0
// after a request. The wait is negative when it has no limit.
func (p *pinger) next(now time.Time) time.Duration {
	if p.o.count > 0 && p.sent >= p.o.count && p.o.deadline == 0 {
		return p.lastWait(now)
	}
	if p.sent == 0 {
		// The first -l requests go out at once.
		p.tokens = p.interval * time.Duration(p.o.preload-1)
	} else {
		passed := now.Sub(p.last)
		if p.interval == 0 && passed < floodWait && p.inFlight() >= p.o.preload {
			return floodWait - passed
		}
		passed = min(passed+p.tokens, p.interval*time.Duration(p.o.preload))
		if passed < p.interval {
			return p.interval - passed
		}
		p.tokens = passed - p.interval
	}
	p.last = now
	p.send(now)
	return 0
}

// lastWait returns how long ping waits for the answers after its last
// request: two times the longest time of an answer, and at least the
// interval. Without an answer, -W gives the time.
func (p *pinger) lastWait(now time.Time) time.Duration {
	if p.end.IsZero() && !p.forever {
		wait := p.o.linger
		if p.received > 0 {
			wait = max(2*p.longest, p.interval)
		}
		p.forever = wait == 0
		if !p.forever {
			p.end = now.Add(wait)
		}
	}
	if p.forever {
		return -1
	}
	return max(p.end.Sub(now), 0)
}

// send sends one request.
func (p *pinger) send(now time.Time) {
	if p.o.outstanding && p.sent > 0 && !p.got.has(uint16(p.sent)) && !p.o.quiet {
		p.stamp()
		p.printf("no answer yet for icmp_seq=%d\n", uint16(p.sent))
	}
	p.sent++
	seq := uint16(p.sent)
	p.got.clear(seq)
	if p.timing {
		stamp(p.data, now)
	}
	if err := p.sock.Send(seq, p.o.ttl, p.data); err != nil {
		p.errors++
		p.acknowledge(seq)
		p.tokens = 0
		switch {
		case p.o.quiet:
		case p.o.flood:
			p.printf("E")
		default:
			p.errorf("sendmsg: %s", callText(err))
		}
		return
	}
	if p.o.flood && !p.o.quiet {
		p.printf(".")
	}
}

// stamp writes the time now at the start of the data of a request, as
// programs that show packets read it.
func stamp(b []byte, now time.Time) {
	for i, v := range []int64{now.Unix(), int64(now.Nanosecond() / 1000)} {
		for j := range 8 {
			b[8*i+j] = byte(v >> (8 * j))
		}
	}
}

// signals holds the signals that ping catches: SIGINT ends it with its
// statistics, and SIGQUIT writes a short line. A signal ends the wait for an
// answer.
type signals struct {
	mu     sync.Mutex
	got    []os.Signal
	cancel context.CancelFunc

	done chan struct{}
	stop func()
	task *applet.Task
}

// watch starts to catch the signals.
func (s *signals) watch(ctx context.Context, inv *applet.Invocation) {
	ch, stop := inv.CatchSignals(applet.SIGINT, applet.SIGQUIT)
	s.stop, s.done = stop, make(chan struct{})
	s.task = applet.Go(func() {
		for {
			select {
			case sig := <-ch:
				s.mu.Lock()
				s.got = append(s.got, sig)
				if s.cancel != nil {
					s.cancel()
				}
				s.mu.Unlock()
			case <-s.done:
				return
			case <-ctx.Done():
				return
			}
		}
	})
}

// wait returns a context for the next wait, which a signal ends.
func (s *signals) wait(ctx context.Context) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	wctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	if len(s.got) > 0 {
		cancel()
	}
	return wctx
}

// take returns whether SIGINT came, and whether SIGQUIT came, since the last
// call.
func (s *signals) take() (interrupt, quit bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sig := range s.got {
		interrupt = interrupt || sig == applet.SIGINT
		quit = quit || sig == applet.SIGQUIT
	}
	s.got = nil
	return interrupt, quit
}

// close stops to catch the signals.
func (s *signals) close() {
	s.stop()
	close(s.done)
	_ = s.task.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}
