package mtr

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// output is a form of the output.
type output int

const (
	outScreen output = iota
	outReport
	outJSON
	outXML
	outCSV
	outRaw
	outSplit
)

// maxFile is the most bytes of a file of hosts that mtr reads.
const maxFile = 1 << 20

// options holds the command line.
type options struct {
	hosts  []string
	files  []string
	family int
	source netip.Addr
	device string
	// first and last are the times to live of the first and of the last
	// router, unknown is how many routers with no answer mtr takes, and
	// paths how many addresses it shows for each router.
	first, last, unknown, paths int
	// size is the size of a packet, and pattern the byte that fills it. A
	// negative one is random.
	size, pattern, tos int
	interval, grace    time.Duration
	// cycles is the number of the cycles, or -1 for no limit.
	cycles  int
	output  output
	wide    bool
	numeric bool
	both    bool
	order   string
	mode    int
	// info is the field of the owner of an address that mtr shows, or
	// noInfo, and provider4 and provider6 are the zones that it asks.
	info                 int
	provider4, provider6 string
}

// missing holds the flags of mtr that the applet does not have, with what
// each one does.
var missing = []struct{ long, short, about string }{
	{"udp", "u", "UDP in place of ICMP"},
	{"tcp", "T", "TCP in place of ICMP"},
	{"sctp", "S", "SCTP in place of ICMP"},
	{"mpls", "e", "the labels of MPLS"},
	{"mark", "M", "the mark of a packet"},
}

// parse reads the command line and the variable MTR_OPTIONS.
func parse(inv *applet.Invocation) (options, applet.Result, bool) {
	o := options{
		first: 1, last: 30, unknown: 12, paths: 8, size: 64, interval: time.Second, grace: 5 * time.Second,
		cycles: -1, order: defaultOrder, info: noInfo, provider4: provider4, provider6: provider6,
	}
	bad := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1}
	}
	number := func(set func(n int) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 32)
			if err != nil {
				return bad("invalid argument: '%s'", s)
			}
			return set(int(n))
		})
	}
	seconds := func(dst *time.Duration) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			v, err := strconv.ParseFloat(strings.TrimLeft(s, " \t\n\v\f\r"), 64)
			if err != nil || math.IsNaN(v) {
				return bad("invalid argument: '%s'", s)
			}
			if v <= 0 {
				return bad("wait time must be positive")
			}
			*dst = max(time.Duration(min(v, 1e9)*float64(time.Second)), time.Microsecond)
			return nil
		})
	}
	text := func(set func(s string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error { return set(s) })
	}
	provider := func(dst *string) ox.Option {
		return text(func(s string) error {
			zone := strings.TrimSuffix(s, ".")
			if zone == "" {
				return bad("invalid argument: '%s'", s)
			}
			*dst = zone
			return nil
		})
	}
	any1 := func(int) error { return nil }
	family := func(n int) func(*ox.Context) error {
		return func(*ox.Context) error { o.family = n; return nil }
	}
	form := func(f output) func(*ox.Context) error {
		return func(*ox.Context) error { o.output = f; return nil }
	}
	letter := func(s string) []ox.Option { return []ox.Option{ox.Short(s), ox.ShortOnly()} }
	fs := ox.Flags().
		Var("filename", "read the hosts from FILE, one in each line", ox.Short("F"), ox.HookT, text(func(s string) error {
			o.files = append(o.files, s)
			return nil
		}), ox.Spec("FILE")).
		Hook("ipv4", "use IPv4 only", family(4), letter("4")...).
		Hook("ipv6", "use IPv6 only", family(6), letter("6")...).
		Var("interface", "send from the interface NAME", ox.Short("I"), ox.Bind(&o.device), ox.Spec("NAME")).
		Var("address", "send from the address ADDRESS", ox.Short("a"), ox.HookT, text(func(s string) error {
			a, err := netip.ParseAddr(s)
			if err != nil {
				return bad("invalid local address")
			}
			o.source = a
			return nil
		}), ox.Spec("ADDRESS")).
		Var("first-ttl", "start with the time to live N", ox.Short("f"), ox.HookT, number(func(n int) error {
			o.first = min(max(n, 1), maxHops)
			return nil
		}), ox.Spec("N")).
		Var("max-ttl", "end with the time to live N", ox.Short("m"), ox.HookT, number(func(n int) error {
			o.last = min(max(n, 1), maxHops)
			return nil
		}), ox.Spec("N")).
		Var("max-unknown", "stop after N routers with no answer", ox.Short("U"), ox.HookT, number(func(n int) error {
			o.unknown = max(n, 1)
			return nil
		}), ox.Spec("N")).
		Var("max-display-path", "show at most N addresses for each router", ox.Short("E"), ox.HookT, number(func(n int) error {
			o.paths = min(max(n, 1), 128)
			return nil
		}), ox.Spec("N")).
		Var("port", "do nothing, because ICMP has no port", ox.Short("P"), ox.HookT, number(any1), ox.Spec("PORT")).
		Var("localport", "do nothing, because ICMP has no port", ox.Short("L"), ox.HookT, number(any1), ox.Spec("PORT")).
		Var("psize", "send packets of N bytes, or of a random size up to -N", ox.Short("s"), ox.HookT, number(func(n int) error {
			if !validSize(n) {
				return bad("value out of range (%d - %d): %d", minSize, maxSize, n)
			}
			o.size = n
			return nil
		}), ox.Spec("N")).
		Var("bitpattern", "fill the packets with the byte N, or with a random one when N is negative", ox.Short("B"), ox.HookT, number(func(n int) error {
			if o.pattern = n; n > 255 {
				o.pattern = -1
			}
			return nil
		}), ox.Spec("N")).
		Var("interval", "send a request to each router every SECS seconds", ox.Short("i"), ox.HookT, seconds(&o.interval), ox.Spec("SECS")).
		Var("gracetime", "wait SECS seconds for the last answers", ox.Short("G"), ox.HookT, seconds(&o.grace), ox.Spec("SECS")).
		Var("tos", "set the type of service to N", ox.Short("Q"), ox.HookT, number(func(n int) error {
			if o.tos = n; n < 0 || n > 255 {
				o.tos = 0
			}
			return nil
		}), ox.Spec("N")).
		Var("timeout", "do nothing, because one socket sends every request", ox.Short("Z"), ox.HookT, number(any1), ox.Spec("SECS")).
		Hook("report", "write a report at the end", form(outReport), ox.Short("r")).
		Hook("report-wide", "write a report with whole names", func(*ox.Context) error {
			o.output, o.wide = outReport, true
			return nil
		}, ox.Short("w")).
		Var("report-cycles", "send N requests to each router", ox.Short("c"), ox.HookT, number(func(n int) error {
			o.cycles = max(n, 0)
			return nil
		}), ox.Spec("N")).
		Hook("json", "write a report in JSON", form(outJSON), ox.Short("j")).
		Hook("xml", "write a report in XML", form(outXML), ox.Short("x")).
		Hook("csv", "write a report in lines with commas", form(outCSV), ox.Short("C")).
		Hook("raw", "write a line for each request and each answer", form(outRaw), ox.Short("l")).
		Hook("split", "write a line for each change of a router", form(outSplit), ox.Short("p")).
		Hook("curses", "show the routers on the terminal", form(outScreen), ox.Short("t")).
		Var("displaymode", "start with the view N of the screen, from 0 to 3", ox.HookT, number(func(n int) error {
			if n < 0 || n >= modes {
				return bad("value out of range (0 - %d): %d", modes-1, n)
			}
			o.mode = n
			return nil
		}), ox.Spec("N")).
		Bool("no-dns", "show addresses only, and no names", ox.Short("n"), ox.Bind(&o.numeric)).
		Bool("show-ips", "show the names and the addresses", ox.Short("b"), ox.Bind(&o.both)).
		Var("order", "show the fields FIELDS: a letter for each one, as the key o of the screen lists them", ox.Short("o"), ox.HookT, text(func(s string) error {
			if err := checkOrder(s); err != "" {
				return bad("%s", err)
			}
			o.order = s
			return nil
		}), ox.Spec("FIELDS")).
		Hook("aslookup", "show the number of the network (AS) of each router, which asks the same service as -y", func(*ox.Context) error {
			o.info = networkInfo
			return nil
		}, ox.Short("z")).
		Var("ipinfo", infoUsage(), ox.Short("y"), ox.HookT, number(func(n int) error {
			if n < 0 || n >= len(infos) {
				return bad("value %d out of range (0 - %d)", n, len(infos)-1)
			}
			o.info = n
			return nil
		}), ox.Spec("N")).
		Var("ipinfo_provider4", "ask the zone DOMAIN about IPv4, in place of "+provider4, ox.HookT, provider(&o.provider4), ox.Spec("DOMAIN")).
		Var("ipinfo_provider6", "ask the zone DOMAIN about IPv6, in place of "+provider6, ox.HookT, provider(&o.provider6), ox.Spec("DOMAIN"))
	for _, m := range missing {
		opts := []ox.Option{ox.Hidden(true)}
		if m.short != "" {
			opts = append(opts, ox.Short(m.short))
		}
		lacks := func() error { return bad("--%s is not in hail: %s", m.long, m.about) }
		if m.short == "u" || m.short == "T" || m.short == "S" || m.short == "e" {
			fs = fs.Hook(m.long, "not in hail", func(*ox.Context) error { return lacks() }, opts...)
			continue
		}
		fs = fs.Var(m.long, "not in hail", append(opts, ox.HookT, text(func(string) error { return lacks() }))...)
	}
	env := strings.Fields(inv.Env.Get("MTR_OPTIONS"))
	line := *inv
	line.Args = append(append([]string{inv.Args[0]}, env...), inv.Args[1:]...)
	hosts, res, ok := line.Parse(applet.Spec{
		Usage:        "show the routers on the way to a host, with their loss and their times",
		Operands:     "[HOST...]",
		Status:       1,
		HelpShort:    "h",
		VersionShort: "v",
		Flags:        fs,
	})
	if !ok {
		return o, res, false
	}
	for _, name := range o.files {
		more, err := readHosts(inv, name)
		if err != nil {
			inv.Errorf("open %s: %s", name, applet.ErrorText(err))
			return o, applet.Exit(1), false
		}
		o.hosts = append(o.hosts, more...)
	}
	if o.hosts = append(o.hosts, hosts...); len(o.hosts) == 0 {
		o.hosts = []string{"localhost"}
	}
	if o.showsInfo() && !canInfo(inv) {
		inv.Errorf("this system cannot ask DNS for the owner of an address")
		return o, applet.Exit(1), false
	}
	if o.first > o.last {
		inv.Errorf("firstTTL(%d) cannot be larger than maxTTL(%d). ", o.first, o.last)
		return o, applet.Exit(1), false
	}
	if o.cycles < 0 && o.output != outScreen && o.output != outRaw {
		o.cycles = 10
	}
	return o, applet.Result{}, true
}

// infoUsage returns the help of -y, which names the service that gets the
// addresses.
func infoUsage() string {
	var b strings.Builder
	b.WriteString("show the field N of the owner of each router")
	for i, f := range infos {
		fmt.Fprintf(&b, ", %d for %s", i, f.about)
	}
	b.WriteString(". This sends the address of each router to " + provider4 + " or " + provider6 + ", the DNS service of Team Cymru")
	return b.String()
}

// validSize reports whether n is a size of a packet, or a negative limit for
// a random one.
func validSize(n int) bool {
	if n < 0 {
		n = -n
	}
	return n >= minSize && n <= maxSize
}

// checkOrder returns what is wrong with the order of the fields s, or "".
func checkOrder(s string) string {
	if len(s) > maxOrder {
		return "Too many fields: " + applet.SafeName(s)
	}
	for i := range len(s) {
		if _, ok := findField(s[i]); !ok {
			return "Unknown field identifier: " + applet.SafeName(s[i:i+1])
		}
	}
	return ""
}

// readHosts reads the hosts of the file name, one in each line. The name -
// is the standard input.
func readHosts(inv *applet.Invocation, name string) ([]string, error) {
	in := inv.Stdin
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = f
	}
	var hosts []string
	sc := bufio.NewScanner(&limited{r: in, left: maxFile})
	for sc.Scan() {
		if h := strings.TrimSpace(sc.Text()); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts, sc.Err()
}

// errLarge is the error of a file that is larger than maxFile.
var errLarge = errors.New("the file is too large")

// limited reads at most left bytes from r, and then fails.
type limited struct {
	r    interface{ Read(p []byte) (int, error) }
	left int
}

// Read reads from r.
func (l *limited) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, errLarge
	}
	n, err := l.r.Read(p[:min(len(p), l.left)])
	l.left -= n
	return n, err
}
