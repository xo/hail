package ping

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
)

// minInterval is the shortest interval for a user who is not root.
const minInterval = 2 * time.Millisecond

// options holds what the command line asks for.
type options struct {
	host   string
	family int

	count    int
	deadline time.Duration
	interval time.Duration
	// intervalSet says that -i gave the interval.
	intervalSet bool
	linger      time.Duration
	preload     int
	flood       bool
	adaptive    bool

	size    int
	pattern []byte
	ttl     int
	ttlSet  bool
	tos     int
	pathMTU applet.PathMTU
	id      int

	device    string
	source    netip.Addr
	sticky    bool
	broadcast bool
	noLoop    bool

	numeric     bool
	audible     bool
	stamps      bool
	outstanding bool
	precise     bool
	quiet       bool
	verbose     bool
}

// missing holds the flags of ping of iputils that the applet does not have,
// with what each one does.
var missing = map[string]string{
	"F": "the flow label of IPv6",
	"m": "the mark of a packet",
	"N": "the queries for the information of a node",
	"R": "the record of the route",
	"r": "the bypass of the table of routes",
	"S": "the size of the buffer of the socket",
	"T": "the option for times of IP",
}

// parse reads the command line.
func (p *pinger) parse(six bool) (applet.Result, bool) {
	inv, o := p.inv, &p.o
	*o = options{interval: time.Second, linger: 10 * time.Second, preload: 1, size: 56}
	if six {
		o.family = 6
	}
	var resolve bool
	number := func(dst *int, lo, hi int64) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			n, err := p.number(s, lo, hi)
			*dst = int(min(n, math.MaxInt))
			return err
		}
	}
	bad := func(format string, args ...any) error {
		p.errorf(format, args...)
		return &applet.Stop{Status: 2}
	}
	family := func(f int) func(*ox.Context) error {
		return func(*ox.Context) error {
			if o.family != 0 {
				return bad("only one -4 or -6 option may be specified")
			}
			o.family = f
			return nil
		}
	}
	interval := func(_ *ox.Context, s string) error {
		v := p.float(s)
		if v < 0 || v >= math.MaxInt32/1000 || math.IsNaN(v) {
			return bad("bad timing interval: %s", s)
		}
		// iputils counts the interval in milliseconds.
		o.interval, o.intervalSet = time.Duration(v*1000)*time.Millisecond, true
		return nil
	}
	linger := func(_ *ox.Context, s string) error {
		v := p.float(s)
		if v < 0 || v > math.MaxInt32/1000000 || math.IsNaN(v) {
			return bad("bad linger time: %s", s)
		}
		o.linger = time.Duration(v*1000) * time.Millisecond
		return nil
	}
	ttl := func(c *ox.Context, s string) error {
		o.ttlSet = true
		return number(&o.ttl, 0, 255)(c, s)
	}
	pathMTU := func(_ *ox.Context, s string) error {
		v, ok := map[string]applet.PathMTU{
			"do": applet.PathMTUDo, "dont": applet.PathMTUDont, "want": applet.PathMTUWant, "probe": applet.PathMTUProbe,
		}[s]
		if !ok {
			return bad("invalid -M argument: %s", s)
		}
		o.pathMTU = v
		return nil
	}
	tos := func(_ *ox.Context, s string) error {
		base, digits := 10, s
		if h, ok := strings.CutPrefix(strings.ToLower(s), "0x"); ok {
			base, digits = 16, h
		}
		n, err := strconv.ParseInt(digits, base, 32)
		if err != nil {
			return bad("bad TOS value: %s", s)
		}
		if n < 0 || n > 255 {
			return bad("the decimal value of TOS bits must be in range 0-255: %d", n)
		}
		o.tos = int(n)
		return nil
	}
	pattern := func(_ *ox.Context, s string) error {
		if strings.Trim(s, "0123456789abcdefABCDEF") != "" {
			return bad("patterns must be specified as hex digits: %s", s)
		}
		if len(s)%2 == 1 {
			// The last digit is a byte of its own.
			s = s[:len(s)-1] + "0" + s[len(s)-1:]
		}
		b, err := hex.DecodeString(s)
		if err != nil {
			return bad("patterns must be specified as hex digits: %s", s)
		}
		o.pattern = b[:min(len(b), 16)]
		return nil
	}
	source := func(_ *ox.Context, s string) error {
		if a, err := netip.ParseAddr(s); err == nil {
			o.source = a
			return nil
		}
		o.device = s
		return nil
	}
	names := func(on bool) func(*ox.Context) error {
		return func(*ox.Context) error {
			o.numeric, resolve = !on, on
			return nil
		}
	}
	lacks := func(flag string) func(*ox.Context) error {
		return func(*ox.Context) error {
			return bad("-%s is not in hail: %s", flag, missing[flag])
		}
	}
	short := func(s string) []ox.Option { return []ox.Option{ox.Short(s), ox.ShortOnly()} }
	fs := ox.Flags().
		Hook("ipv4", "use IPv4 only", family(4), short("4")...).
		Hook("ipv6", "use IPv6 only", family(6), short("6")...).
		Bool("precise", "show each time with three digits after the point", append(short("3"), ox.Bind(&o.precise))...).
		Bool("audible", "ring the bell at each reply", append(short("a"), ox.Bind(&o.audible))...).
		Bool("adaptive", "send the next request when the reply comes", append(short("A"), ox.Bind(&o.adaptive))...).
		Bool("broadcast", "allow a broadcast address", append(short("b"), ox.Bind(&o.broadcast))...).
		Bool("sticky", "keep the address that the requests come from", append(short("B"), ox.Bind(&o.sticky))...).
		Var("count", "stop after N replies", append(short("c"), ox.HookT, ox.Default(number(&o.count, 1, math.MaxInt64)), ox.Spec("N"))...).
		Bool("connect", "do nothing, for scripts that give it", short("C")...).
		Bool("debug", "do nothing, for scripts that give it", short("d")...).
		Bool("stamps", "show the time before each line", append(short("D"), ox.Bind(&o.stamps))...).
		Var("identifier", "give the requests the identifier N", append(short("e"), ox.HookT, ox.Default(number(&o.id, 1, 65535)), ox.Spec("N"))...).
		Bool("flood", "write a dot for each request, and take it away for each reply", append(short("f"), ox.Bind(&o.flood))...).
		Hook("names", "show the names of the hosts, for an address too", names(true), short("H")...).
		Var("interface", "send from the interface or the address NAME", append(short("I"), ox.HookT, ox.Default(source), ox.Spec("NAME"))...).
		Var("interval", "wait SECS seconds between two requests", append(short("i"), ox.HookT, ox.Default(interval), ox.Spec("SECS"))...).
		Bool("noloop", "keep the packets of a multicast address from this host", append(short("L"), ox.Bind(&o.noLoop))...).
		Var("preload", "send N requests before the first wait", append(short("l"), ox.HookT, ox.Default(number(&o.preload, 1, 65536)), ox.Spec("N"))...).
		Var("pmtu", "set how a large packet goes: do, dont, want or probe", append(short("M"), ox.HookT, ox.Default(pathMTU), ox.Spec("HOW"))...).
		Hook("numeric", "show addresses only, and no names", names(false), short("n")...).
		Bool("outstanding", "say when a request has no reply before the next one", append(short("O"), ox.Bind(&o.outstanding))...).
		Var("pattern", "fill the data with the bytes HEX", append(short("p"), ox.HookT, ox.Default(pattern), ox.Spec("HEX"))...).
		Bool("quiet", "show only the first line and the statistics", append(short("q"), ox.Bind(&o.quiet))...).
		Var("tos", "set the type of service to N", append(short("Q"), ox.HookT, ox.Default(tos), ox.Spec("N"))...).
		Var("size", "send N bytes of data", append(short("s"), ox.HookT, ox.Default(number(&o.size, 0, math.MaxInt32)), ox.Spec("N"))...).
		Var("ttl", "set the time to live to N", append(short("t"), ox.HookT, ox.Default(ttl), ox.Spec("N"))...).
		Bool("user", "do nothing, for scripts that give it", short("U")...).
		Bool("verbose", "show more of each reply", append(short("v"), ox.Bind(&o.verbose))...).
		Var("deadline", "stop after SECS seconds", append(short("w"), ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
			n, err := p.number(s, 0, math.MaxInt32)
			o.deadline = time.Duration(n) * time.Second
			return err
		}), ox.Spec("SECS"))...).
		Var("linger", "wait SECS seconds for the first reply", append(short("W"), ox.HookT, ox.Default(linger), ox.Spec("SECS"))...)
	for _, f := range []string{"F", "m", "N", "R", "r", "S", "T"} {
		fs = fs.Hook("missing-"+f, "not in hail", lacks(f), append(short(f), ox.Hidden(true))...)
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "send echo requests of ICMP to a host, and show the replies",
		Operands:     "DESTINATION",
		Status:       2,
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        fs,
	})
	if !ok {
		return res, false
	}
	switch len(operands) {
	case 0:
		return p.fail("usage error: Destination address required")
	case 1:
		o.host = operands[0]
	default:
		return p.fail("a route through more than one host is not in hail: %s", operands[1])
	}
	if !o.intervalSet && (o.flood || o.adaptive) {
		o.interval = 0
	}
	// A flood and an address need no names, unless -H asks for them.
	if v := inv.Env.Get("IPUTILS_PING_PTR_LOOKUP"); v == "0" && !resolve && !o.numeric {
		p.errorf("WARNING: reverse DNS resolution (PTR lookup) disabled, enforce with -H")
		o.numeric = true
	}
	if _, err := applet.ParseHostAddr(o.host); (err == nil || o.flood) && !resolve {
		o.numeric = true
	}
	return applet.Result{}, true
}

// number reads the number s from lo to hi, as strtol of C reads it. A bad
// one gives a message and the status 1.
func (p *pinger) number(s string, lo, hi int64) (int64, error) {
	digits := strings.TrimLeft(s, " \t\n\v\f\r")
	n, err := strconv.ParseInt(digits, 10, 64)
	switch {
	case errors.Is(err, strconv.ErrRange):
		p.errorf("invalid argument: '%s': Numerical result out of range", s)
	case err != nil:
		p.errorf("invalid argument: '%s'", s)
	case n < lo || n > hi:
		p.errorf("invalid argument: '%s': out of range: %d <= value <= %d", s, lo, hi)
	default:
		return n, nil
	}
	return 0, &applet.Stop{Status: 1}
}

// floatStart matches the number at the start of a text, as strtod of C
// reads it.
var floatStart = regexp.MustCompile(`^[ \t\n\v\f\r]*([+-]?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?)`)

// float reads the number at the start of s. It warns about the rest of s,
// as iputils does, and goes on.
func (p *pinger) float(s string) float64 {
	num, rest := 0.0, s
	if m := floatStart.FindStringSubmatch(s); m != nil {
		num, _ = strconv.ParseFloat(m[1], 64)
		rest = s[len(m[0]):]
	}
	if rest != "" {
		p.errorf("option argument contains garbage: %s", rest)
		p.errorf("this will become fatal error in the future")
	}
	return num
}

// lookup finds the address of the destination. It returns the text of the
// error, or "".
func (p *pinger) lookup(ctx context.Context) string {
	p.host = applet.SafeName(p.o.host)
	a, isName, err := p.inv.FindHost(ctx, p.o.host, p.o.family)
	if err != nil {
		return err.Error()
	}
	p.dst = a
	if isName {
		if name, err := p.inv.LookupCNAME(ctx, p.o.host); err == nil && name != "" {
			p.host = name
		}
	}
	return ""
}
