//go:build !tinygo && !js && !wasip1

// Package dig is the applet dig, which follows dig of BIND at the release
// that Arch Linux installs (D51, D89, W258). It asks a server of DNS and
// prints the answer. The package dnsclient holds the messages, the records
// and the connections, and the applet reaches the network only through the
// parts of the host (D49).
//
// The applet does not read ~/.digrc. It has no TSIG, no PROXY and no
// certificate of a client, and it prints a name of IDN in its form of ASCII.
package dig

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/dnsclient"
)

// Dig is the applet dig.
var Dig = &applet.Command{Name: "dig", Run: run}

// The statuses of dig.
const (
	statusUsage   = 1
	statusBatch   = 8
	statusNoReply = 9
	statusFatal   = 10
)

// maxLine is the length of the longest line of a batch file.
const maxLine = 64 << 10

// dig is one run of dig.
type dig struct {
	ctx context.Context
	inv *applet.Invocation
	out *bufio.Writer

	// def holds the options that a name takes from the ones before it.
	def   lookup
	batch string

	// These options hold for every lookup, wherever they are.
	short    bool
	cmd      bool
	yaml     bool
	split    int // -1 when it is not given
	keepOpen bool
	port     int
	family   int
	source   netip.AddrPort
	timeout  time.Duration
	ndots    int // -1 when it is not given
	domain   string
	question bool // whether +question came before a transfer
	comments bool // whether +comments came before a transfer

	greeted bool // whether the first greeting was made
	conf    *dnsclient.Conf
	cookie  []byte // the cookie of the client
	conn    *dnsclient.Conn
	connVia dnsclient.Transport
	status  int
}

// fatal is an error that ends dig with a status.
type fatal struct {
	status int
	text   string
	// first is a line for the standard output.
	first string
	// plain is a text without the name of the program, and usage asks for
	// the lines of usage.
	plain, usage bool
}

// Error returns the text of the error.
func (f *fatal) Error() string { return f.text }

// fatalf returns an error that ends dig with the status st.
func fatalf(st int, format string, args ...any) error {
	return &fatal{status: st, text: fmt.Sprintf(format, args...)}
}

// errDone ends dig with the status 0, after its help or its version.
var errDone = errors.New("done")

// run runs dig.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	d := &dig{
		ctx: ctx, inv: inv, out: bufio.NewWriter(inv.Stdout),
		def: newLookup(), cmd: true, split: -1, ndots: -1, port: -1,
	}
	err := d.main(inv.Args[1:])
	if d.conn != nil {
		_ = d.conn.Close()
	}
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
		return applet.Exit(d.status)
	case errors.Is(err, errDone):
		return applet.Exit(0)
	case errors.As(err, &f):
		if f.first != "" {
			_, _ = fmt.Fprintln(inv.Stdout, f.first)
		}
		switch {
		case f.usage:
			if f.text != "" {
				_, _ = fmt.Fprintln(inv.Stderr, f.text)
			}
			writeUsage(inv.Stderr)
		case f.plain:
			_, _ = fmt.Fprintln(inv.Stderr, f.text)
		default:
			inv.Errorf("%s", f.text)
		}
		return applet.Exit(f.status)
	}
	return inv.WriteError(err)
}

// main reads the command line and the batch file, and runs the lookups.
func (d *dig) main(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "--version") {
		if args[0] == "--help" {
			writeHelp(d.out)
		} else {
			d.writeVersion(d.out)
		}
		return errDone
	}
	list, err := d.parse(args, false)
	if err != nil {
		return err
	}
	if d.batch == "" {
		return d.lookups(list)
	}
	var r io.Reader = d.inv.Stdin
	if d.batch != "-" {
		f, err := d.inv.Open(d.batch)
		if err != nil {
			_, _ = fmt.Fprintf(d.inv.Stderr, "%s: %s\n", d.batch, applet.ErrorText(err))
			return fatalf(statusBatch, "couldn't open specified batch file")
		}
		defer f.Close()
		r = f
	}
	s := bufio.NewScanner(r)
	s.Buffer(nil, maxLine)
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) == 0 || f[0][0] == '#' || f[0][0] == ';' {
			continue
		}
		if list, err = d.parse(f, true); err != nil {
			return err
		}
		if err := d.lookups(list); err != nil {
			return err
		}
	}
	if err := s.Err(); err != nil {
		return fatalf(statusBatch, "%s: %s", d.batch, applet.ErrorText(err))
	}
	return nil
}

// lookups runs the lookups of list.
func (d *dig) lookups(list []*lookup) error {
	for _, l := range list {
		if err := d.lookup(l); err != nil {
			return err
		}
		if err := d.out.Flush(); err != nil {
			return err
		}
	}
	return nil
}

// printf writes to the standard output.
func (d *dig) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(d.out, format, args...)
}

// writeVersion writes the version, as dig -v does.
func (d *dig) writeVersion(w io.Writer) {
	_, _ = fmt.Fprintln(w, applet.Known("dig").Line)
}

// writeUsage writes the lines of usage of dig.
func writeUsage(w io.Writer) {
	_, _ = io.WriteString(w, `Usage:  dig [@server] [name] [type] [class] [option...]
Try "dig -h" for the list of the options.
`)
}

// writeHelp writes the help of the applet.
func writeHelp(w io.Writer) {
	_, _ = io.WriteString(w, `Usage: dig [@server] [name] [type] [class] [option...]
Ask a server of DNS and print its answer.

A name can come more than once. An option before the first name holds for every
name, and an option after a name holds for that name.

  -4, -6                 use only IPv4 or only IPv6
  -b ADDRESS[#PORT]      send from this address
  -c CLASS               ask for this class, such as IN or CH
  -f FILE                read a command line from each line of FILE
  -h                     show this help
  -p PORT                ask this port
  -q NAME                ask for this name
  -r                     do nothing, because this dig reads no ~/.digrc
  -t TYPE                ask for this type, such as MX or ixfr=SERIAL
  -u                     show times in microseconds
  -v                     show the version
  -x ADDRESS             ask for the name of an address

What to print. Each of these options takes "no" after the "+":
  +all +cmd +comments +question +answer +authority +additional +stats +qr
                         the parts of the output
  +short                 only the data of the answers
  +identify              the server beside a short answer
  +multiline +rrcomments +crypto +split=N +ttlid +ttlunits +class +onesoa
  +expandaaaa +unknownformat
                         the form of a record
  +yaml                  print YAML

How to ask. Each of these options without a value takes "no" after the "+":
  +tcp +tls +https[=PATH] +http-plain[=PATH] +https-get +http-plain-get
                         the transport
  +tls-ca[=FILE] +tls-hostname=NAME
                         check the certificate of the server
  +aaflag +adflag +cdflag +raflag +rdflag +tcflag +zflag +opcode=N +qid=N
                         the header of the query
  +edns[=N] +bufsize=N +dnssec +coflag +ednsflags=N +ednsopt=CODE[:HEX]
  +nsid +cookie[=HEX] +subnet=ADDRESS/N +expire +keepalive +padding=N
  +ednsnegotiation +badcookie
                         EDNS
  +search +showsearch +domain=NAME +ndots=N
                         the domains to add to a short name
  +timeout=SECONDS +tries=N +retry=N +ignore +fail +besteffort +keepopen
                         what to do about a fault
  +trace                 follow the referrals from the root
  +nssearch              ask each server of the zone for its SOA
  +dns64prefix           find the prefixes of DNS64
  +header-only           send no question
  +idn                   turn a name of IDN into its form of ASCII

The status is 0 for an answer of a server, 1 for a wrong command line, 8 for
a batch file that does not open, 9 for no answer and 10 for another fault.
`)
}
