// Package tracepath is the applet tracepath. It follows tracepath of iputils
// (D51, W333). It finds the routers on the way to a host and the largest
// packet that the way takes. On Linux it sends packets of UDP, as iputils
// does, and gets the messages of the routers from the queue of errors of the
// socket. The other systems give a socket of UDP no such messages, so there
// it sends echo requests of ICMP, as the applet ping does.
package tracepath

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/iputils"
)

// Tracepath is the applet tracepath.
var Tracepath = &applet.Command{Name: "tracepath", Run: run}

const (
	// defaultPort is the port of the first packet. Each packet goes to the
	// next port.
	defaultPort = 44444
	// defaultHops is the most routers that tracepath goes through.
	defaultHops = 30
	// usageStatus is the status of a command line that is not right.
	usageStatus = 255

	// startSize4 and startSize6 are the sizes of the first packet, which
	// are larger than any link takes.
	startSize4 = 65535
	startSize6 = 128000
	// headers4 and headers6 are the sizes of the headers of IP and of UDP
	// or ICMP.
	headers4 = 20 + 8
	headers6 = 40 + 8
	// minimum4 and minimum6 are the smallest MTU of a link.
	minimum4 = 68
	minimum6 = 1280
	// largest is the size of the largest packet that tracepath makes. No
	// system sends one of this size.
	largest = 1 << 20

	// tries is how often tracepath asks a router, and wait is how long it
	// waits for each answer.
	tries = 3
	wait  = time.Second
	// maxRounds is how often tracepath asks one router again because the
	// MTU changed. A router can name another MTU in each answer, without
	// end.
	maxRounds = 64
	// maxAnswers is the most answers that tracepath reads for one packet.
	maxAnswers = 1024
	// maxNames is the most names that tracepath keeps.
	maxNames = 1024
)

// options holds what the command line asks for.
type options struct {
	host          string
	family        int
	both, numeric bool
	size          int
	hops          int
	port          int
	// portSet says that the command line gives the port.
	portSet bool
}

// tracer is one run of tracepath.
type tracer struct {
	inv *applet.Invocation
	o   options
	dst netip.Addr
	// six is true for a destination of IPv6.
	six bool

	sock *applet.PingSocket
	// udp is true when the packets are of UDP, and false for ICMP.
	udp bool
	// mtu is the size of a packet with its headers.
	mtu  int
	data []byte
	// ttls holds the time to live of each packet by its number, and
	// answered says that the packet has an answer.
	ttls     []int
	answered []bool

	names map[netip.Addr]string
	// reached says that a packet came to the host. hops is its time to
	// live, and back the number of hops of its answer, or 0.
	reached    bool
	hops, back int
	// err is the first error of a write to the standard output.
	err error
}

// run runs tracepath.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	t := &tracer{inv: inv, names: make(map[netip.Addr]string)}
	res, ok := t.parse()
	if !ok {
		return res
	}
	if res, ok = t.find(ctx); ok {
		if res, ok = t.open(ctx); ok {
			defer t.sock.Close()
			res = t.trace(ctx)
		}
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case t.err != nil:
		return inv.WriteError(t.err)
	}
	return res
}

// parse reads the command line.
func (t *tracer) parse() (applet.Result, bool) {
	inv, o := t.inv, &t.o
	*o = options{hops: defaultHops, port: defaultPort}
	number := func(dst *int, hi int64) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			n, err := iputils.Number(inv, s, 0, hi)
			*dst = int(n)
			return err
		})
	}
	family := func(f int) func(*ox.Context) error {
		return func(*ox.Context) error {
			if o.family != 0 {
				inv.Errorf("Only one -4 or -6 option may be specified")
				return &applet.Stop{Status: 2}
			}
			o.family = f
			return nil
		}
	}
	short := func(s string, more ...ox.Option) []ox.Option {
		return append([]ox.Option{ox.Short(s), ox.ShortOnly()}, more...)
	}
	port := func(s string) error {
		n, err := iputils.Number(inv, s, 0, math.MaxUint16)
		// The port 0 stands for the default one.
		if o.port, o.portSet = int(n), true; n == 0 {
			o.port = defaultPort
		}
		return err
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "find the routers and the largest packet of the path to a host",
		Operands:     "DESTINATION[/PORT]",
		Status:       usageStatus,
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Hook("ipv4", "use IPv4 only", family(4), short("4")...).
			Hook("ipv6", "use IPv6 only", family(6), short("6")...).
			Bool("both", "show both the name and the address of a router", short("b", ox.Bind(&o.both))...).
			Var("length", "start with a packet of N bytes", short("l", ox.HookT, number(&o.size, math.MaxInt32), ox.Spec("N"))...).
			Var("hops", "go through N routers at most", short("m", ox.HookT, number(&o.hops, 255), ox.Spec("N"))...).
			Bool("numeric", "show addresses only, and no names", short("n", ox.Bind(&o.numeric))...).
			Var("port", "send the first packet to the port N", short("p", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				return port(s)
			}), ox.Spec("N"))...),
	})
	if !ok {
		return res, false
	}
	if len(operands) != 1 {
		if len(operands) == 0 {
			return inv.Usage(usageStatus, "missing destination"), false
		}
		return inv.Usage(usageStatus, "extra operand %s", inv.Quote(operands[1])), false
	}
	host, after, found := strings.Cut(operands[0], "/")
	if o.host = host; found {
		if err := port(after); err != nil {
			return applet.Exit(1), false
		}
	}
	return applet.Result{}, true
}

// fail writes a message and returns the status 1.
func (t *tracer) fail(format string, args ...any) (applet.Result, bool) {
	t.inv.Errorf(format, args...)
	return applet.Exit(1), false
}

// find finds the address of the host, and checks the size of the packet for
// it.
func (t *tracer) find(ctx context.Context) (applet.Result, bool) {
	a, _, err := t.inv.FindHost(ctx, t.o.host, t.o.family)
	if err != nil {
		return t.fail("%s: %v", applet.SafeText(t.o.host), err)
	}
	t.dst, t.six = a, a.Is6()
	if t.o.size != 0 {
		if t.o.size <= t.headers() {
			return t.fail("pktlen must be within: %d < value <= %d", t.headers(), math.MaxInt32)
		}
		t.mtu = t.o.size
		return applet.Result{}, true
	}
	if t.mtu = startSize4; t.six {
		t.mtu = startSize6
	}
	return applet.Result{}, true
}

// headers returns the size of the headers of a packet.
func (t *tracer) headers() int {
	if t.six {
		return headers6
	}
	return headers4
}

// open opens the socket.
func (t *tracer) open(ctx context.Context) (applet.Result, bool) {
	o := applet.PingOptions{Dst: t.dst, PathMTU: applet.PathMTUTrace, Size: min(t.mtu, startSize6), Wait: 3 * wait}
	pinger := t.inv.PingerOf()
	var err error
	if p, ok := pinger.(applet.PathPinger); ok {
		t.udp = true
		t.sock, err = p.OpenPath(ctx, o, t.o.port)
	} else {
		if t.o.portSet {
			return t.fail("this system finds a path with ICMP, which has no ports")
		}
		t.sock, err = pinger.OpenPing(ctx, o)
	}
	var se *os.SyscallError
	switch {
	case err == nil:
		return applet.Result{}, true
	case errors.Is(err, errors.ErrUnsupported):
		return t.fail("%v on this system", err)
	case !errors.As(err, &se):
		return t.fail("%s", applet.ErrorText(err))
	case se.Syscall == "connect":
		// No route goes to the host.
		t.printf("%2d:  send failed\n", 1)
		t.resume()
		return applet.Exit(0), false
	case se.Syscall == "socket" && errors.Is(se.Err, os.ErrPermission):
		return t.fail("socket: %s: only root can send ICMP on this system", applet.ErrorText(se.Err))
	}
	return t.fail("%s: %s", se.Syscall, applet.ErrorText(se.Err))
}

// printf writes to the standard output. It keeps the first error, which
// ends tracepath.
func (t *tracer) printf(format string, args ...any) {
	if t.err == nil {
		_, t.err = fmt.Fprintf(t.inv.Stdout, format, args...)
	}
}

// outcome says what a packet found.
type outcome int

const (
	// silent says that no answer came.
	silent outcome = iota
	// answered says that an answer of a router came.
	answered
	// final says that the path ends.
	final
	// failed says that the packet did not go out.
	failed
)

// trace asks each router on the path, and writes the end of the output.
func (t *tracer) trace(ctx context.Context) applet.Result {
	end := silent
	for ttl := 1; ttl <= t.o.hops && end < final && t.going(ctx); ttl++ {
		end = t.hop(ctx, ttl)
	}
	if !t.going(ctx) {
		return applet.Exit(0)
	}
	if end < final {
		t.printf("     Too many hops: pmtu %d\n", t.mtu)
	}
	t.resume()
	return applet.Exit(0)
}

// going reports whether nothing stops tracepath.
func (t *tracer) going(ctx context.Context) bool {
	return ctx.Err() == nil && t.err == nil
}

// resume writes the last line of the output.
func (t *tracer) resume() {
	t.printf("     Resume: pmtu %d ", t.mtu)
	if t.reached {
		t.printf("hops %d ", t.hops)
		if t.back > 0 {
			t.printf("back %d ", t.back)
		}
	}
	t.printf("\n")
}

// hop asks the router that is ttl hops away. It asks again when the MTU
// changed, because the answer was to a packet of another size.
func (t *tracer) hop(ctx context.Context, ttl int) outcome {
	got := silent
	for range maxRounds {
		mtu := t.mtu
		for range tries {
			got = t.probe(ctx, ttl)
			if got != silent || t.mtu != mtu || !t.going(ctx) {
				break
			}
		}
		switch {
		case got == failed:
			t.printf("%2d:  send failed\n", ttl)
			return got
		case !t.going(ctx), t.mtu == mtu:
			if got == silent && t.going(ctx) {
				t.printf("%2d:  no reply\n", ttl)
			}
			return got
		}
	}
	return got
}

// probe sends one packet and handles its answers.
func (t *tracer) probe(ctx context.Context, ttl int) outcome {
	if !t.send(ctx, ttl) {
		return failed
	}
	end := t.inv.Now().Add(wait)
	got := silent
	for range maxAnswers {
		// After the first answer, tracepath takes only what is there.
		d := time.Duration(0)
		if got == silent {
			d = max(end.Sub(t.inv.Now()), 0)
		}
		a, ok, err := t.sock.Receive(ctx, d)
		if err != nil || !ok {
			break
		}
		if next := t.answer(ctx, a, ttl); next != silent {
			got = next
		}
		if got == final || !t.going(ctx) {
			break
		}
	}
	return got
}

// send sends one packet of the size t.mtu. When the packet is larger than
// the link of this host takes, it writes the MTU of the link and sends a
// smaller one. It returns false when no packet goes out.
func (t *tracer) send(ctx context.Context, ttl int) bool {
	// The MTU of the link does not change, so the second try goes out. The
	// other tries are for a link that changes under tracepath.
	for range 10 {
		if link := t.sock.MTU; link > 0 && t.mtu > link {
			t.local(applet.PingAnswer{Info: uint32(link), RTT: -1}, ttl)
		}
		err := t.sendSize(ttl, t.mtu)
		if err == nil {
			return true
		}
		if !errors.Is(err, syscall.EMSGSIZE) {
			return false
		}
		a, ok, err := t.sock.Receive(ctx, 0)
		if err != nil || !ok {
			return false
		}
		if a.From.IsValid() {
			// The error was that of an earlier packet, so this one did not
			// go out.
			continue
		}
		if int64(a.Info) >= int64(t.mtu) {
			return false
		}
		t.local(a, ttl)
	}
	return false
}

// errTooSmall is the error of a packet that has no room for its headers.
var errTooSmall = errors.New("the packet is smaller than its headers")

// sendSize sends one packet of the size size.
func (t *tracer) sendSize(ttl, size int) error {
	n := size - t.headers()
	if n < 0 || size > largest || len(t.ttls) >= math.MaxUint16 {
		return errTooSmall
	}
	if len(t.data) < n {
		t.data = make([]byte, n)
	}
	if err := t.sock.Send(uint16(len(t.ttls)), ttl, t.data[:n]); err != nil {
		return err
	}
	t.ttls, t.answered = append(t.ttls, ttl), append(t.answered, false)
	return nil
}

// local writes what this host says about a packet that is too large.
func (t *tracer) local(a applet.PingAnswer, ttl int) {
	t.mtu = int(a.Info)
	t.printf("%2d?: %-32s%spmtu %d\n", ttl, "[LOCALHOST]", timeOf(a.RTT), t.mtu)
}

// timeOf returns the time d for a line of the output, or nothing for a time
// that is not known.
func timeOf(d time.Duration) string {
	if d < 0 {
		return " "
	}
	return fmt.Sprintf("%8.3fms ", float64(d.Microseconds())/1000)
}
