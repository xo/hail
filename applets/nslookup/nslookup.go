//go:build !tinygo && !js && !wasip1

// Package nslookup is the applet nslookup, which follows nslookup of BIND at
// the release that Arch Linux installs (D51, D89, W259). It asks a server of
// DNS for a name of the command line, or for the names that it reads from the
// standard input. The package dnsclient holds the messages, the records and
// the connections, and the applet reaches the network only through the parts
// of the host (D49).
package nslookup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/dnsclient"
)

// Nslookup is the applet nslookup.
var Nslookup = &applet.Command{Name: "nslookup", Run: run}

// The defaults of nslookup.
const (
	defaultTries = 3
	udpTimeout   = 5 * time.Second
	tcpTimeout   = 10 * time.Second
	// maxLine bounds a line of the standard input.
	maxLine = 64 << 10
)

// The statuses of nslookup.
const (
	statusFailed = 1
	statusFatal  = 10
)

// server is a server to ask. name is the text that named it.
type server struct {
	addr netip.Addr
	name string
}

// session is one run of nslookup.
type session struct {
	ctx context.Context
	inv *applet.Invocation
	out *bufio.Writer

	servers []server
	domains []string

	typ, class          uint16
	typeName, className string
	// typeSet says that the user gave a type, so that a name is not asked for
	// both kinds of addresses.
	typeSet                            bool
	tcp, debug, trail, search, recurse bool
	timeout, tries, port, ndots        int
	// answered says that a server answered, and failed that a lookup went
	// wrong.
	answered, failed bool
}

// fatal is an error that ends nslookup with a status.
type fatal struct {
	status int
	text   string
}

func (f *fatal) Error() string { return f.text }

// fatalf returns an error that ends nslookup with the status status.
func fatalf(status int, format string, args ...any) error {
	return &fatal{status, fmt.Sprintf(format, args...)}
}

// errDone ends nslookup with the status 0 after its help or its version.
var errDone = errors.New("done")

// run runs nslookup.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &session{
		ctx: ctx, inv: inv, out: bufio.NewWriter(inv.Stdout),
		typ: dnsclient.TypeA, class: dnsclient.ClassIN, typeName: "A", className: "IN",
		search: true, recurse: true, port: 53,
	}
	err := s.main(inv.Args[1:])
	if ctx.Err() != nil {
		_ = s.out.Flush()
		return applet.Canceled(ctx)
	}
	if werr := s.out.Flush(); werr != nil {
		return inv.WriteError(werr)
	}
	var f *fatal
	switch {
	case errors.Is(err, errDone):
		return applet.Exit(0)
	case errors.As(err, &f):
		_, _ = fmt.Fprintln(inv.Stderr, f.text)
		return applet.Exit(f.status)
	case err != nil:
		return inv.WriteError(err)
	case s.failed || !s.answered:
		return applet.Exit(statusFailed)
	}
	return applet.Exit(0)
}

// main reads the command line, and asks for its name or for the names of the
// standard input.
func (s *session) main(args []string) error {
	c, err := dnsclient.ReadConf(s.inv)
	if err != nil {
		return fatalf(statusFailed, "nslookup: %s", err)
	}
	for _, a := range c.OrLocal() {
		s.servers = append(s.servers, server{a, a.String()})
	}
	s.domains, s.ndots, s.timeout, s.tries = c.Search, c.Ndots, c.Timeout, defaultTries
	if c.Attempts > 0 {
		s.tries = c.Attempts
	}
	var words []string
	for _, a := range args {
		switch {
		case a == "--help":
			writeHelp(s.out)
			return errDone
		case a == "--version", a == "-version":
			_, _ = fmt.Fprintln(s.out, applet.Known("nslookup").Line)
			return errDone
		case len(a) > 1 && a[0] == '-':
			s.option(a[1:])
		default:
			words = append(words, a)
		}
	}
	if len(words) > 2 {
		return fatalf(statusFailed, "Usage: nslookup [-option...] [name | -] [server]\nTry 'nslookup --help' for more information.")
	}
	if len(words) == 2 {
		if err := s.setServer(words[1]); err != nil {
			return err
		}
	}
	if len(words) > 0 && words[0] != "-" {
		err = s.lookup(words[0])
	} else {
		err = s.commands()
	}
	if err == nil {
		s.printf("\n")
	}
	return err
}

// setServer asks the server name from now on.
func (s *session) setServer(name string) error {
	addrs, err := dnsclient.Resolve(s.ctx, s.inv, name, 0)
	if err != nil {
		return fatalf(statusFailed, "nslookup: couldn't get address for '%s': %s", dnsclient.Printable(name), err)
	}
	s.servers = nil
	for _, a := range addrs {
		s.servers = append(s.servers, server{a, name})
	}
	return nil
}

// commands runs the lines of the standard input.
func (s *session) commands() error {
	terminal := s.inv.IsTerminal(0)
	var buf []byte
	chunk := make([]byte, 4096)
	ended := false
	for {
		if i := strings.IndexByte(string(buf), '\n'); i >= 0 || ended && len(buf) > 0 {
			line := buf
			buf = nil
			if i >= 0 {
				line, buf = line[:i], line[i+1:]
			}
			if done, err := s.command(string(line)); done || err != nil {
				return err
			}
			continue
		}
		if ended {
			return nil
		}
		if len(buf) > maxLine {
			return fatalf(statusFailed, "nslookup: a line of the standard input is too long")
		}
		if terminal {
			s.printf("> ")
		}
		if err := s.out.Flush(); err != nil {
			return err
		}
		n, stopped, err := s.inv.ReadInput(chunk, s.ctx.Done())
		if stopped {
			return s.ctx.Err()
		}
		buf = append(buf, chunk[:n]...)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return fatalf(statusFailed, "nslookup: reading the standard input: %s", applet.ErrorText(err))
			}
			ended = true
		}
	}
}

// command runs a line of the standard input. done says that it was the last.
func (s *session) command(line string) (done bool, err error) {
	f := strings.Fields(line)
	if len(f) == 0 {
		return false, nil
	}
	switch strings.ToLower(f[0]) {
	case "exit":
		return true, nil
	case "set":
		if len(f) > 1 {
			s.option(f[1])
			return false, nil
		}
	case "server", "lserver":
		if len(f) > 1 {
			if err := s.setServer(f[1]); err != nil {
				return false, err
			}
		}
		s.showServers()
		return false, nil
	case "help", "?":
		s.printf("The '%s' command is not yet implemented.\n", f[0])
		return false, nil
	case "finger", "ls", "root", "view":
		s.printf("The '%s' command is not implemented.\n", f[0])
		return false, nil
	}
	if len(f) > 1 {
		// The server of a line holds for that line alone.
		defer func(old []server) { s.servers = old }(s.servers)
		if err := s.setServer(f[1]); err != nil {
			return false, err
		}
	}
	return false, s.lookup(f[0])
}

// showServers prints the servers that nslookup asks.
func (s *session) showServers() {
	for _, v := range s.servers {
		s.printf("Default server: %s\nAddress: %s\n", dnsclient.Printable(v.name), s.place(v))
	}
}

// showOptions prints the options, for "set all".
func (s *session) showOptions() {
	word := func(on bool, name string) string {
		if on {
			return name
		}
		return "no" + name
	}
	s.showServers()
	s.printf("\nSet options:\n  %s\t\t\t%s\t\t%s\n  %s\t\t%s\n", word(s.tcp, "vc"), word(s.debug, "debug"), word(s.trail, "d2"),
		word(s.search, "search"), word(s.recurse, "recurse"))
	s.printf("  timeout = %d\t\tretry = %d\tport = %d\tndots = %d\n", s.timeout, s.tries, s.port, s.ndots)
	s.printf("  querytype = %-8s\tclass = %s\n  srchlist = %s\n", dnsclient.Printable(s.typeName), dnsclient.Printable(s.className),
		dnsclient.Printable(strings.Join(s.domains, "/")))
}

// valued holds the options with a value, by each of their names.
var valued = map[string]func(s *session, v string){
	"class": (*session).setClass, "cl": (*session).setClass,
	"type": (*session).setType, "ty": (*session).setType, "querytype": (*session).setType,
	"query": (*session).setType, "qu": (*session).setType, "q": (*session).setType,
	"domain": (*session).setDomain, "do": (*session).setDomain,
	"port": (*session).setPort, "po": (*session).setPort,
	"timeout": (*session).setTimeout, "t": (*session).setTimeout,
	"retry": (*session).setTries, "ret": (*session).setTries,
	"ndots": func(s *session, v string) { s.number("ndots", v, maxDots, &s.ndots) },
}

// switches holds the options without a value.
var switches = map[string]func(s *session, on bool){
	"recurse": (*session).setRecurse, "rec": (*session).setRecurse,
	"vc": (*session).setTCP, "v": (*session).setTCP,
	"debug": (*session).setDebug, "deb": (*session).setDebug,
	"d2":     func(s *session, on bool) { s.trail = on },
	"search": (*session).setSearch, "sea": (*session).setSearch,
	"defname": (*session).setSearch, "def": (*session).setSearch,
	// Every fault of a server but SERVFAIL ends a lookup.
	"fail": func(*session, bool) {},
}

// The bounds of the numbers.
const (
	maxDots   = 128
	maxPort   = 65535
	maxNumber = 1<<31 - 1
)

func (s *session) setRecurse(on bool) { s.recurse = on }
func (s *session) setTCP(on bool)     { s.tcp = on }
func (s *session) setDebug(on bool)   { s.debug = on }
func (s *session) setSearch(on bool)  { s.search = on }

func (s *session) setPort(v string)    { s.number("port", v, maxPort, &s.port) }
func (s *session) setTimeout(v string) { s.number("timeout", v, maxNumber, &s.timeout) }
func (s *session) setTries(v string)   { s.number("tries", v, maxNumber, &s.tries) }

// number reads the value v of the option name.
func (s *session) number(name, v string, most uint64, to *int) {
	n, err := strconv.ParseUint(v, 10, 64)
	switch {
	case errors.Is(err, strconv.ErrRange), err == nil && n > most:
		s.printf("invalid %s '%s': out of range\n", name, dnsclient.Printable(v))
	case err != nil:
		s.printf("invalid %s '%s': not a valid number\n", name, dnsclient.Printable(v))
	default:
		*to = int(n)
	}
}

// setClass takes the class v.
func (s *session) setClass(v string) {
	c, ok := dnsclient.ParseClass(v)
	if !ok {
		s.printf("unknown query class: %s\n", dnsclient.Printable(v))
		return
	}
	s.class, s.className = c, v
}

// setType takes the type v.
func (s *session) setType(v string) {
	t, ok := dnsclient.BIND.ParseType(v)
	if !ok || t == dnsclient.TypeIXFR {
		s.printf("unknown query type: %s\n", dnsclient.Printable(v))
		return
	}
	s.typ, s.typeName, s.typeSet = t, v, true
}

// setDomain takes the domain v in place of the search list.
func (s *session) setDomain(v string) {
	s.domains, s.search = nil, true
	if v != "" {
		s.domains = []string{v}
	}
}

// option acts on the option o of the command line or of "set".
func (s *session) option(o string) {
	if name, v, ok := strings.Cut(o, "="); ok {
		if f := valued[strings.ToLower(name)]; f != nil {
			f(s, v)
			return
		}
	} else {
		name := strings.ToLower(o)
		if name == "all" {
			s.showOptions()
			return
		}
		bare, off := strings.CutPrefix(name, "no")
		if f := switches[bare]; f != nil {
			f(s, !off)
			return
		}
		if name == "sil" {
			return
		}
	}
	s.printf("*** Invalid option: %s\n", dnsclient.Printable(o))
}

// place returns the address and the port of v as BIND writes them.
func (s *session) place(v server) string {
	return fmt.Sprintf("%s#%d", v.addr, s.port)
}

// printf writes to the standard output.
func (s *session) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(s.out, format, args...)
}

// writeHelp writes the help of the applet.
func writeHelp(w io.Writer) {
	_, _ = io.WriteString(w, `Usage: nslookup [-option...] [name | -] [server]
Ask a server of DNS for a name or an address.

Without a name, or with "-", nslookup reads lines from the standard input. A
line holds a name and an optional server, or one of these commands:

  server [HOST]     ask HOST from now on, and show the servers
  lserver [HOST]    the same
  set OPTION        set an option, as in "set type=mx"
  set all           show the servers and the options
  exit              end nslookup

The options, which stand behind a "-" on the command line:

  type=TYPE         ask for this type of record. The names query, querytype
                    and q do the same.
  class=CLASS       ask for this class
  domain=NAME       add NAME to a short name, in place of the search list
  [no]search        add the names of the search list to a short name
  ndots=NUMBER      ask for a name with this many dots as it is
  port=PORT         ask this port
  timeout=SECONDS   wait this long for an answer
  retry=NUMBER      ask this many times
  [no]recurse       ask the server to do the whole work
  [no]vc            ask over TCP
  [no]debug         show the whole answer
  [no]d2, [no]fail  read, and without an effect here
  all               show the servers and the options

  -version, --version  show the version
  --help               show this help

The status is 0 when a server answered every name, and 1 when not.
`)
}
