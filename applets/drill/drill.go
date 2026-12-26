//go:build !tinygo && !js && !wasip1

// Package drill is the applet drill, which follows drill of ldns at the
// release that Arch Linux installs (D51, D89, W258). It asks a server of DNS
// and prints the answer, follows a name from the root down, and checks the
// signatures of DNSSEC up to a key that the user trusts. The package dnsclient
// holds the messages, the records and the connections, and the applet reaches
// the network only through the parts of the host (D49).
//
// The applet has no TSIG. It does not check signatures on the way down from
// the root, and it checks no proof that a name does not exist.
package drill

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/dnsclient"
	"github.com/xo/hail/vfs"
)

// Drill is the applet drill.
var Drill = &applet.Command{Name: "drill", Run: run}

// The bounds of a query. ldns waits for 5 seconds and asks a server 3 times.
const (
	timeout = 5 * time.Second
	tries   = 3
	// secureSize is the size of an answer that a query for DNSSEC allows.
	secureSize = 4096
	// maxFile bounds what drill reads of a file.
	maxFile = 16 << 20
)

// statusError is the status of a fault that has no number of its own.
const statusError = 1

// drill is one run of drill.
type drill struct {
	ctx context.Context
	inv *applet.Invocation
	out *bufio.Writer

	name        string
	typ, class  uint16
	typeSet     bool
	classSet    bool
	servers     []netip.Addr
	client      dnsclient.Client
	port        uint16
	family      int
	tcp, secure bool
	fallback    bool // -a
	fixedOrder  bool // -z
	size        int
	nsid        bool
	flags       uint16
	verbose     int
	showDS      bool

	reverse, trace, chase              bool
	conf, hints, start                 string
	keyFiles                           []string
	keys                               []trusted
	queryFile, answerFile, sendF, read string
}

// fatal is an error that ends drill with a status. Its text is the whole
// message.
type fatal struct {
	status int
	text   string
}

func (f *fatal) Error() string { return f.text }

// fatalf returns an error that ends drill with the status 1.
func fatalf(format string, args ...any) error {
	return &fatal{statusError, fmt.Sprintf(format, args...)}
}

// errDone ends drill with the status 0, after its help or its version.
var errDone = errors.New("done")

// run runs drill.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	d := &drill{
		ctx: ctx, inv: inv, out: bufio.NewWriter(inv.Stdout), client: dnsclient.Client{Inv: inv},
		port: 53, flags: dnsclient.FlagRD, verbose: -1,
		typ: dnsclient.TypeA, class: dnsclient.ClassIN, conf: dnsclient.ConfPath,
	}
	status, err := d.main(inv.Args[1:])
	if ctx.Err() != nil {
		_ = d.out.Flush()
		return applet.Canceled(ctx)
	}
	if werr := d.out.Flush(); werr != nil {
		return inv.WriteError(werr)
	}
	var f *fatal
	switch {
	case err == nil:
		return applet.Exit(status)
	case errors.Is(err, errDone):
		return applet.Exit(0)
	case errors.As(err, &f):
		_, _ = fmt.Fprintln(inv.Stderr, f.text)
		return applet.Exit(f.status)
	}
	return inv.WriteError(err)
}

// main reads the command line and does what it asks for.
func (d *drill) main(args []string) (int, error) {
	if err := d.parse(args); err != nil {
		return 0, err
	}
	for _, f := range d.keyFiles {
		if err := d.readKeys(f); err != nil {
			return 0, err
		}
	}
	if d.chase && len(d.keyFiles) == 0 {
		// The file of the system can be missing.
		_ = d.readKeys(defaultKeys)
	}
	if len(d.keys) > 0 {
		d.printf(";; Number of trusted keys: %d\n", len(d.keys))
	}
	if d.read != "" {
		return d.show()
	}
	if err := d.findServers(); err != nil {
		return 0, err
	}
	if d.sendF != "" {
		return d.send()
	}
	n, err := d.question()
	if err != nil {
		return 0, err
	}
	switch {
	case d.trace:
		return d.follow(n)
	case d.chase:
		return d.chaseUp(n)
	case d.queryFile != "":
		b, err := d.query(n, d.typ, d.flags).Pack()
		if err != nil {
			return 0, fatalf("Error: %s", err)
		}
		return 0, d.writeHex(d.queryFile, b)
	case d.typ == dnsclient.TypeAXFR:
		return d.transfer(n)
	}
	return d.lookup(n)
}

// question returns the name to ask for.
func (d *drill) question() (dnsclient.Name, error) {
	if !d.reverse {
		n, _, err := dnsclient.ParseName(d.name)
		if err != nil {
			return "", fatalf("Error: error in making qname")
		}
		return n, nil
	}
	a, err := netip.ParseAddr(d.name)
	if err != nil || a.Zone() != "" {
		family := "IPv4"
		if strings.Contains(d.name, ":") {
			family = "IPv6"
		}
		return "", fatalf("Error: Syntax error: cannot parse %s address\n", family)
	}
	return dnsclient.ReverseName(a), nil
}

// findServers finds the servers to ask.
func (d *drill) findServers() error {
	if len(d.servers) == 0 {
		c, err := d.readConf()
		if err != nil {
			return err
		}
		d.servers = c.Servers
	}
	var out []netip.Addr
	for _, a := range d.servers {
		if d.family == 0 || a.Is4() == (d.family == 4) {
			out = append(out, a)
		}
	}
	d.servers = out
	return nil
}

// readConf reads the file that names the servers of the system.
func (d *drill) readConf() (*dnsclient.Conf, error) {
	bad := func(why string) error {
		return fatalf("Warning: Could not create a resolver structure: %s (%s)\n"+
			"Try drill @localhost if you have a resolver running on your machine.", why, d.conf)
	}
	if d.conf != dnsclient.ConfPath {
		if _, err := d.inv.Stat(d.conf); err != nil {
			return nil, bad("Could not open the files")
		}
	}
	c, err := dnsclient.ReadConfFile(d.inv, d.conf)
	switch {
	case errors.Is(err, dnsclient.ErrConf):
		return nil, bad("Syntax error, could not parse the RR")
	case err != nil:
		return nil, fatalf("Error: %s", err)
	}
	return c, nil
}

// query returns the query for the type t at the name n.
func (d *drill) query(n dnsclient.Name, t, flags uint16) *dnsclient.Query {
	q := &dnsclient.Query{ID: dnsclient.RandomID(), Flags: flags, Question: &dnsclient.Question{Name: n, Type: t, Class: d.class}}
	if !d.secure && d.size == 0 && !d.nsid {
		return q
	}
	q.EDNS = &dnsclient.EDNS{Size: d.size}
	if d.size == 0 {
		q.EDNS.Size = secureSize
	}
	if d.secure {
		q.EDNS.Flags = dnsclient.FlagDO
	}
	if d.nsid {
		q.EDNS.Options = []dnsclient.Option{{Code: 3}}
	}
	return q
}

// reply is an answer to a query.
type reply struct {
	m         *dnsclient.Message
	raw       []byte
	from      netip.Addr
	sent, got time.Time
}

// The faults of an answer, in the words of ldns.
var (
	errNetwork   = errors.New("Could not send or receive, because of network error")
	errNoServers = errors.New("No (valid) nameservers defined in the resolver")
	errSocket    = errors.New("Error creating socket")
	errID        = errors.New("Response ID did not match the query ID")
	errQuestion  = errors.New("The question in the response did not match the query")
	errNoQuery   = errors.New("The query section MUST contain exactly one question")
)

// ask sends the query q to the servers and returns the first answer.
func (d *drill) ask(servers []netip.Addr, q *dnsclient.Query) (*reply, error) {
	if len(servers) == 0 {
		return nil, errNoServers
	}
	if !d.fixedOrder {
		servers = shuffle(servers)
	}
	if d.verbose >= 5 {
		d.showQuery(q)
	}
	via := dnsclient.UDP
	if d.tcp {
		via = dnsclient.TCP
	}
	last := errNetwork
	for _, a := range servers {
		for range tries {
			r, err := d.attempt(a, q, via)
			if d.ctx.Err() != nil {
				return nil, d.ctx.Err()
			}
			if err != nil {
				last = err
				continue
			}
			if !d.fallback || via != dnsclient.UDP || !r.m.Has(dnsclient.FlagTC) {
				return r, nil
			}
			// -a asks with a larger size first, and then over TCP.
			big := *q
			if q.EDNS == nil {
				big.EDNS = &dnsclient.EDNS{Size: secureSize}
				if again, err := d.attempt(a, &big, via); err == nil && !again.m.Has(dnsclient.FlagTC) {
					return again, nil
				}
			}
			if again, err := d.attempt(a, &big, dnsclient.TCP); err == nil {
				return again, nil
			}
			return r, d.ctx.Err()
		}
	}
	return nil, last
}

// shuffle returns the servers in a random order.
func shuffle(servers []netip.Addr) []netip.Addr {
	out := append([]netip.Addr(nil), servers...)
	for i := len(out) - 1; i > 0; i-- {
		j := int(dnsclient.RandomID()) % (i + 1)
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// dial connects to the server a and sends the query q.
func (d *drill) dial(a netip.Addr, q *dnsclient.Query, via dnsclient.Transport) (*dnsclient.Conn, time.Time, error) {
	b, err := q.Pack()
	if err != nil {
		return nil, time.Time{}, err
	}
	c, err := d.client.Dial(d.ctx, netip.AddrPortFrom(a, d.port), via, timeout)
	if err != nil {
		if dnsclient.Reason(err) == "address not available" {
			return nil, time.Time{}, errSocket
		}
		return nil, time.Time{}, errNetwork
	}
	sent := d.inv.Now()
	if err := c.Send(d.ctx, b, timeout); err != nil {
		_ = c.Close()
		return nil, time.Time{}, errNetwork
	}
	return c, sent, nil
}

// attempt asks the server a once. It waits for the answer to q, and passes
// over a message with another ID or question.
func (d *drill) attempt(a netip.Addr, q *dnsclient.Query, via dnsclient.Transport) (*reply, error) {
	c, sent, err := d.dial(a, q, via)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	fault := errNetwork
	for {
		r, err := d.receive(c, q, sent)
		switch {
		case err == nil:
			r.from, r.sent = a, sent
			return r, nil
		case errors.Is(err, errID), errors.Is(err, errQuestion):
			fault = err
			continue
		case errors.Is(err, errNetwork):
			return nil, fault
		}
		return nil, err
	}
}

// receive returns the next message, which must be an answer to q.
func (d *drill) receive(c *dnsclient.Conn, q *dnsclient.Query, since time.Time) (*reply, error) {
	b, err := c.Receive(d.ctx, timeout-d.inv.Now().Sub(since))
	if err != nil {
		return nil, errNetwork
	}
	got := d.inv.Now()
	m, err := dnsclient.Read(b)
	switch dnsclient.Check(q, m) {
	case dnsclient.ShortMessage:
		return nil, errors.New("header section incomplete")
	case dnsclient.OtherID:
		return nil, errID
	case dnsclient.OtherQuestion:
		return nil, errQuestion
	}
	if err != nil {
		return nil, errors.New(readFault(m, err))
	}
	if len(m.Question) != 1 && q.Question != nil {
		return nil, errNoQuery
	}
	return &reply{m: m, raw: b, got: got}, nil
}

// readFault returns the words of ldns for the fault err of the message m.
func readFault(m *dnsclient.Message, err error) string {
	switch {
	case m == nil:
		return "header section incomplete"
	case dnsclient.IsPointerFault(err):
		return "Invalid compression pointer"
	case len(m.Question) < m.Count(0):
		return "question section incomplete"
	case len(m.Answer) < m.Count(1):
		return "answer section incomplete"
	case len(m.Authority) < m.Count(2):
		return "authority section incomplete"
	}
	return "additional section incomplete"
}

// lookup asks for the name n and prints the answer.
func (d *drill) lookup(n dnsclient.Name) (int, error) {
	if len(d.keyFiles) > 0 {
		d.secure = true
	}
	r, err := d.ask(d.servers, d.query(n, d.typ, d.flags))
	if err != nil {
		return 0, sendError(err)
	}
	return d.finish(r, n)
}

// sendError returns the error of a query that got no answer.
func sendError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fatalf("Error: error sending query: %s", err)
}

// finish prints the answer r and does what the options ask for after that.
func (d *drill) finish(r *reply, n dnsclient.Name) (int, error) {
	d.answer(r)
	if d.showDS && d.verbose != quiet {
		d.keyDigests(r.m)
	}
	if d.answerFile != "" {
		if err := d.writeHex(d.answerFile, r.raw); err != nil {
			return 0, err
		}
	}
	if len(d.keyFiles) > 0 {
		return d.verify(r.m, n), nil
	}
	return 0, nil
}

// transfer runs a transfer of the zone n over TCP.
func (d *drill) transfer(n dnsclient.Name) (int, error) {
	q := d.query(n, dnsclient.TypeAXFR, d.flags&^dnsclient.FlagRD)
	if len(d.servers) == 0 {
		return 0, sendError(errNoServers)
	}
	c, sent, err := d.dial(d.servers[0], q, dnsclient.TCP)
	if err != nil {
		return 0, sendError(err)
	}
	defer c.Close()
	x := new(dnsclient.Transfer)
	last := sent
	for {
		r, err := d.receive(c, q, last)
		if err != nil {
			return 0, sendError(err)
		}
		last = r.got
		if r.m.Rcode() != dnsclient.RcodeSuccess || x.Records == 0 && (len(r.m.Answer) == 0 || r.m.Answer[0].Type != dnsclient.TypeSOA) {
			r.sent = sent
			d.answer(r)
			_, _ = fmt.Fprintln(d.inv.Stderr, "AXFR failed.")
			return 0, nil
		}
		end := x.Add(r.m)
		d.records(r.m.Answer)
		if err := d.out.Flush(); err != nil {
			return 0, err
		}
		if end {
			return 0, nil
		}
	}
}

// send sends the query of the file of -f.
func (d *drill) send() (int, error) {
	b, err := d.readHex(d.sendF)
	if err != nil {
		return 0, fatalf("%s", err)
	}
	m, _ := dnsclient.Read(b)
	if m == nil || len(m.Question) != 1 {
		return 0, fatalf("Error: %s", errNoQuery)
	}
	q := &dnsclient.Query{ID: dnsclient.RandomID(), Flags: m.Flags, Question: &m.Question[0], EDNS: m.EDNS}
	r, err := d.ask(d.servers, q)
	if err != nil {
		return 0, sendError(err)
	}
	return d.finish(r, m.Question[0].Name)
}

// show prints the message of the file of -i.
func (d *drill) show() (int, error) {
	b, err := d.readHex(d.read)
	why := "General LDNS error"
	if err == nil {
		var m *dnsclient.Message
		if m, err = dnsclient.Read(b); err == nil {
			d.answer(&reply{m: m, raw: b, got: time.Unix(0, 0), sent: time.Unix(0, 0)})
			return 0, nil
		}
		why = readFault(m, err)
	} else {
		_, _ = fmt.Fprintln(d.inv.Stderr, err)
	}
	_, _ = fmt.Fprintf(d.inv.Stderr, "Error parsing hex file: %s\n", why)
	return 0, nil
}

// readFile reads the file name of the command line.
func (d *drill) readFile(name string) ([]byte, error) {
	f, err := d.inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxFile))
}

// readHex reads a message in hexadecimal. A semicolon starts a comment.
func (d *drill) readHex(name string) ([]byte, error) {
	b, err := d.readFile(name)
	if err != nil {
		return nil, fmt.Errorf("Unable to open file for reading: %s", applet.ErrorText(err))
	}
	var digits strings.Builder
	for l := range strings.Lines(string(b)) {
		l, _, _ = strings.Cut(l, ";")
		for _, f := range strings.Fields(l) {
			digits.WriteString(f)
		}
	}
	// A file that is not hexadecimal gives the bytes before its fault.
	out, _ := hex.DecodeString(digits.String())
	return out, nil
}

// hexRow is the number of the bytes in a line of a file of -w and -q.
const hexRow = 20

// writeHex writes the message b in hexadecimal to the file name.
func (d *drill) writeHex(name string, b []byte) error {
	var s strings.Builder
	s.WriteString(";")
	for i := range hexRow {
		fmt.Fprintf(&s, " %2d", i)
	}
	s.WriteString("\n;" + strings.Repeat("-- ", hexRow)[:3*hexRow-1] + "\n")
	for i := 0; i < len(b); i += hexRow {
		row := b[i:min(i+hexRow, len(b))]
		for _, c := range row {
			fmt.Fprintf(&s, " %02x", c)
		}
		if len(row) == hexRow {
			fmt.Fprintf(&s, "\t;\t%4d-%4d", i+1, i+hexRow)
		}
		s.WriteByte('\n')
	}
	f, err := d.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return fatalf("Error: Unable to open %s for writing", name)
	}
	_, err = io.WriteString(f, s.String())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fatalf("Error: %s: %s", name, applet.ErrorText(err))
	}
	return nil
}

// printf writes to the standard output.
func (d *drill) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(d.out, format, args...)
}

// quiet is the level of -Q.
const quiet = -2

// valued holds the options with a value.
const valued = "fiwqbcdkoprVIy"

// parse reads the arguments args.
func (d *drill) parse(args []string) error {
	named := false
	var err error
	word := func(a string) error {
		if a == "" {
			return fatalf("Error: error in making qname")
		}
		switch a[0] {
		case '@':
			return d.server(a[1:])
		case '+':
			if a != "+nsid" {
				return fatalf("Error: Unsupported argument after '+'")
			}
			d.nsid = true
			return nil
		}
		if !d.typeSet {
			if t, ok := dnsclient.LDNS.ParseType(a); ok {
				d.typ, d.typeSet = t, true
				return nil
			}
		}
		if !d.classSet {
			if c, ok := dnsclient.ParseClass(a); ok {
				d.class, d.classSet = c, true
				return nil
			}
		}
		d.name, named = a, true
		return nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			for _, a := range args[i+1:] {
				if err := word(a); err != nil {
					return err
				}
			}
			i = len(args)
		case a == "--help":
			writeHelp(d.out)
			return errDone
		case a == "--version":
			writeVersion(d.out)
			return errDone
		case len(a) > 1 && a[0] == '-':
			for j := 1; j < len(a); j++ {
				if strings.IndexByte(valued, a[j]) < 0 {
					if err := d.option(a[j]); err != nil {
						return err
					}
					continue
				}
				v := a[j+1:]
				if v == "" {
					if i++; i == len(args) {
						return fatalf("drill: option requires an argument -- '%c'\nUnknown argument: -?, use -h to see usage", a[j])
					}
					v = args[i]
				}
				if err := d.value(a[j], v); err != nil {
					return err
				}
				break
			}
		default:
			if err = word(a); err != nil {
				return err
			}
		}
	}
	switch {
	case d.chase && d.trace:
		return fatalf("drill: the options -S and -T do not go together")
	case d.trace && (d.secure || len(d.keyFiles) > 0):
		return fatalf("drill: this drill does not check signatures from the root down. Use -S to check them from the name up")
	case !named && !d.reverse:
		d.name, d.typ = ".", dnsclient.TypeNS
	case d.reverse && !d.typeSet:
		d.typ = dnsclient.TypePTR
	}
	return nil
}

// option acts on the option c, which has no value.
func (d *drill) option(c byte) error {
	switch c {
	case '4', '6':
		d.family = int(c - '0')
	case 'a':
		d.fallback = true
	case 'D':
		d.secure = true
	case 'h':
		writeHelp(d.out)
		return errDone
	case 'Q':
		d.verbose = quiet
	case 's':
		d.showDS = true
	case 'S':
		d.chase, d.secure = true, true
	case 't':
		d.tcp = true
	case 'T':
		d.trace = true
	case 'u':
		d.tcp = false
	case 'v':
		writeVersion(d.out)
		return errDone
	case 'x':
		d.reverse = true
	case 'z':
		d.fixedOrder = true
	default:
		return fatalf("drill: invalid option -- '%s'\nUnknown argument: -?, use -h to see usage", dnsclient.Printable(string(rune(c))))
	}
	return nil
}

// value acts on the option c with the value v.
func (d *drill) value(c byte, v string) error {
	switch c {
	case 'b':
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return fatalf("Error: <bufsize> could not be converted")
		}
		d.size = min(n, 65535)
	case 'c':
		d.conf = v
	case 'd':
		d.start = v
	case 'f':
		d.sendF = v
	case 'i':
		d.read = v
	case 'I':
		a, err := netip.ParseAddr(v)
		if err != nil {
			return fatalf("-I must be a valid IP[v6] address.")
		}
		d.client.Source = netip.AddrPortFrom(a, 0)
	case 'k':
		d.keyFiles = append(d.keyFiles, v)
	case 'o':
		d.setFlags(v)
	case 'p':
		n, err := strconv.ParseUint(v, 10, 16)
		if err != nil || n == 0 {
			return fatalf("Error: <port> could not be converted")
		}
		d.port = uint16(n)
	case 'q':
		d.queryFile = v
	case 'r':
		d.hints = v
	case 'V':
		n, err := strconv.Atoi(v)
		if err != nil {
			return fatalf("-V expects an number as an argument.")
		}
		if d.verbose != quiet {
			d.verbose = n
		}
	case 'w':
		d.answerFile = v
	case 'y':
		return fatalf("drill: the option -y is not supported by this drill, which has no TSIG")
	}
	return nil
}

// flagNames holds the flags of a header in the order of drill.
var flagNames = []struct {
	name string
	bit  uint16
}{
	{"qr", dnsclient.FlagQR}, {"aa", dnsclient.FlagAA}, {"tc", dnsclient.FlagTC}, {"rd", dnsclient.FlagRD},
	{"cd", dnsclient.FlagCD}, {"ra", dnsclient.FlagRA}, {"ad", dnsclient.FlagAD},
}

// setFlags sets the flags of the pairs of letters v. A pair in lower case
// takes a flag away, and an unknown pair does nothing.
func (d *drill) setFlags(v string) {
	for ; len(v) >= 2; v = v[2:] {
		for _, f := range flagNames {
			switch v[:2] {
			case f.name:
				d.flags &^= f.bit
			case strings.ToUpper(f.name):
				d.flags |= f.bit
			}
		}
	}
}

// server takes the server s of the command line.
func (d *drill) server(s string) error {
	if s == "" {
		return fatalf("Warning: No nameserver given")
	}
	d.servers = nil
	if a, err := netip.ParseAddr(s); err == nil {
		d.servers = []netip.Addr{a}
		return nil
	}
	hosts, err := d.inv.ResolverOf().Lookup(d.ctx, "ip", s)
	if errors.Is(err, errors.ErrUnsupported) {
		return fatalf("Error: %s: %s", dnsclient.Printable(s), err)
	}
	for _, h := range hosts {
		if a, err := netip.ParseAddr(h); err == nil {
			d.servers = append(d.servers, a.Unmap())
		}
	}
	if len(d.servers) == 0 {
		return fatalf("Error: could not find any address for the name: `%s'", dnsclient.Printable(s))
	}
	return nil
}

// writeVersion writes the version.
func writeVersion(w io.Writer) {
	_, _ = fmt.Fprintln(w, applet.Known("drill").Line)
}

// writeHelp writes the help of the applet.
func writeHelp(w io.Writer) {
	_, _ = io.WriteString(w, `Usage: drill [option...] name [@server] [type] [class]
Ask a server of DNS and print its answer.

The arguments can come in any order. Without a name, drill asks for the servers
of the root. +nsid asks for the ID of the server.

  -4, -6         ask only servers with an address of IPv4 or of IPv6
  -a             ask again with EDNS and then over TCP for a cut answer
  -b SIZE        allow an answer of SIZE bytes over UDP, with EDNS
  -c FILE        read the servers from FILE in place of /etc/resolv.conf
  -D             ask for the records of DNSSEC
  -d DOMAIN      start the trace of -T at DOMAIN
  -f FILE        send the query of FILE, which -q wrote
  -h             show this help
  -I ADDRESS     send from this address
  -i FILE        print the message of FILE, which -w wrote
  -k FILE        check the answer with the keys of FILE, which holds records
                 DNSKEY or DS. This option can come more than once.
  -o FLAGS       set flags of the query, as in CD, or take them away, as in rd
  -p PORT        ask this port
  -Q             print the data of the answers alone
  -q FILE        write the query to FILE, and do not send it
  -r FILE        read the servers of the root for -T from FILE
  -S             check the signatures from the name up to a key of -k or of
                 /etc/trusted-key.key
  -s             print the records DS of each key in the answer
  -T             follow the referrals from the root down to the name
  -t             ask over TCP
  -u             ask over UDP, as without an option
  -V LEVEL       print more. Level 5 shows each query.
  -v             show the version
  -w FILE        write the answer to FILE
  -x             ask for the name of an address
  -z             ask the servers in their order

The status is 0 for an answer, and for signatures that are right. It is not 0
for signatures that are wrong, and for a fault.
`)
}
