// Package whois is the applet whois, which follows the client of the whois
// package (D51, W255). It asks a server of RFC 3912 about a domain name, an
// address, a prefix, an AS number or another object, and writes the answer.
//
// The reference holds a table of servers under the GPL. This package has no
// such table, and nothing in it comes from that table. It asks
// whois.iana.org which server knows an object (D87). The few servers that
// the package names have a syntax of their own for a query, which the
// manual page of the reference and the documents of the registries give.
//
// The package reaches the network only through the parts Sockets and
// Resolver of the host (D49).
package whois

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Whois is the applet whois.
var Whois = &applet.Command{Name: "whois", Run: run}

// The exit statuses of whois.
const (
	exitOK = 0
	// exitNone is the status of a usage error, of an object that no server
	// is known for, and of a referral that the applet does not follow.
	exitNone = 1
	// exitNetwork is the status of a failure of the network, and of a line
	// of whois.conf that the applet cannot read.
	exitNetwork = 2
)

// maxServers is the largest number of servers whose answers one run shows.
const maxServers = 5

// unknownObject is the line for an object that no server is known for.
const unknownObject = "No whois server is known for this kind of object.\n"

// options holds what the flags ask for.
type options struct {
	host, port  string
	iana        bool
	hide        bool
	verbose     bool
	noRecursion bool
	// flags holds the flags for a server of the RIPE kind, in the order of
	// the command line, such as "-r" and "-T person".
	flags []string
	// noObject is true with -q, -t and -v, which ask about the server and
	// take no object.
	noObject bool
}

// client is one run of whois.
type client struct {
	inv  *applet.Invocation
	o    options
	out  *bufio.Writer
	term bool
	// private is true when the last server that the client asked is not on
	// the public internet. Only then can its referral lead to a server that
	// is not there either (D87).
	private bool
}

// errStatus is an error that ends whois with a status of its own. The
// reference writes its text with no name of the program before it.
type errStatus struct {
	status int
	text   string
}

func (e *errStatus) Error() string {
	return e.text
}

// errWrite is the failure of a write to the standard output.
type errWrite struct {
	err error
}

func (e *errWrite) Error() string {
	return e.err.Error()
}

func (e *errWrite) Unwrap() error {
	return e.err
}

// run runs whois.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &client{inv: inv, out: bufio.NewWriter(inv.Stdout), term: inv.IsTerminal(1)}
	operands, res, ok := c.parse()
	if !ok {
		return res
	}
	status, err := c.query(ctx, strings.Join(operands, " "))
	if ferr := c.out.Flush(); err == nil && ferr != nil {
		err = &errWrite{ferr}
	}
	var we *errWrite
	var se *errStatus
	switch {
	case err == nil:
		return applet.Exit(status)
	case errors.As(err, &we):
		return inv.WriteError(we.err)
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.As(err, &se):
		_, _ = fmt.Fprintln(inv.Stderr, quotestyle.Terminal(inv, 2, se.text))
		return applet.Exit(se.status)
	}
	inv.Errorf("%s", applet.ErrorText(err))
	return applet.Exit(exitNetwork)
}

// parse reads the flags of WHOIS_OPTIONS and then those of the command
// line. It returns the operands.
func (c *client) parse() ([]string, applet.Result, bool) {
	o := &c.o
	args, err := c.inv.EnvArgs(func(v string) ([]string, error) { return applet.Fields(v), nil }, "WHOIS_OPTIONS")
	if err != nil {
		return nil, c.inv.Usage(exitNone, "%v", err), false
	}
	// Parse reads the arguments of its invocation, so give it a copy.
	inv := *c.inv
	inv.Args = args
	flags := ox.Flags().
		Var("host", "ask the server HOST", ox.HookT, ox.Short("h"), ox.Spec("HOST"), value(func(s string) { o.host = s })).
		Var("port", "connect to PORT of the server of -h", ox.HookT, ox.Short("p"), ox.Spec("PORT"), value(func(s string) { o.port = s })).
		Hook("I", "ask whois.iana.org first, and then the server that it names", func(*ox.Context) { o.iana = true }, ox.Short("I"), ox.ShortOnly()).
		Hook("H", "hide the legal text after the record", func(*ox.Context) { o.hide = true }, ox.Short("H"), ox.ShortOnly()).
		Hook("verbose", "name each server and the query that it gets", func(*ox.Context) { o.verbose = true }).
		Hook("no-recursion", "do not follow the referral of a registry", func(*ox.Context) { o.noRecursion = true })
	for _, f := range ripeFlags {
		opts := []ox.Option{ox.Short(f.letter), ox.ShortOnly()}
		word := "-" + f.letter
		if f.value == "" {
			flags = flags.Hook(f.letter, "RIPE: "+f.usage, func(*ox.Context) { o.flags = append(o.flags, word) }, opts...)
			continue
		}
		flags = flags.Var(f.letter, "RIPE: "+f.usage, append(opts, ox.HookT, ox.Spec(f.value), value(func(s string) {
			o.flags = append(o.flags, word+" "+s)
			o.noObject = o.noObject || f.noObject
		}))...)
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:       "ask a whois server about a domain name, an address or an AS number",
		Operands:    "OBJECT...",
		Flags:       flags,
		Status:      exitNone,
		LongOptions: []string{"version", "verbose", "help", "host", "port", "no-recursion"},
	})
	if ok && len(operands) == 0 && !o.noObject {
		return nil, inv.Usage(exitNone, "missing object"), false
	}
	return operands, res, ok
}

// value makes an option that runs f on the value of a flag.
func value(f func(string)) ox.Option {
	return ox.Default(func(_ *ox.Context, s string) error {
		f(s)
		return nil
	})
}

// ripeFlag is a flag that the applet passes to a server of the RIPE kind.
type ripeFlag struct {
	letter, value, usage string
	// noObject is true for a flag that asks about the server.
	noObject bool
}

// ripeFlags holds the flags for a server of the RIPE kind, in the order of
// the help of the reference.
var ripeFlags = []ripeFlag{
	{letter: "l", usage: "show the range one level above"},
	{letter: "L", usage: "show the ranges of all levels above"},
	{letter: "m", usage: "show the ranges one level below"},
	{letter: "M", usage: "show the ranges of all levels below"},
	{letter: "c", usage: "show the smallest range that names an irt object"},
	{letter: "x", usage: "show only a range that is equal to OBJECT"},
	{letter: "b", usage: "show ranges in brief, with the contact for abuse"},
	{letter: "B", usage: "show whole objects, with addresses of mail"},
	{letter: "G", usage: "do not group objects that belong together"},
	{letter: "d", usage: "also show the objects of reverse DNS"},
	{letter: "i", value: "ATTR[,ATTR]...", usage: "find the objects whose ATTR has the value OBJECT"},
	{letter: "T", value: "TYPE[,TYPE]...", usage: "find only objects of TYPE"},
	{letter: "K", usage: "show only the attributes of the key"},
	{letter: "r", usage: "do not also show the contacts of an object"},
	{letter: "R", usage: "show the copy of this server, and follow no referral"},
	{letter: "a", usage: "search every database that the server has a copy of"},
	{letter: "s", value: "SOURCE[,SOURCE]...", usage: "search the database SOURCE"},
	{letter: "g", value: "SOURCE:FIRST-LAST", usage: "show the updates of SOURCE from FIRST to LAST"},
	{letter: "t", value: "TYPE", usage: "show the template of an object of TYPE", noObject: true},
	{letter: "v", value: "TYPE", usage: "show the template of TYPE with an explanation", noObject: true},
	{letter: "q", value: "WORD", usage: "show the version, the sources or the types of the server", noObject: true},
}

// query finds the server for the object text, writes its answer, and then
// the answer of each server that a referral names. It returns the status.
func (c *client) query(ctx context.Context, text string) (int, error) {
	object := normalize(text, c.inv.LocaleUTF8(applet.LCCtype))
	if c.o.noObject {
		object = ""
	}
	r, status, err := c.choose(ctx, object)
	if err != nil || r.host == "" {
		return status, err
	}
	asked := make(map[string]bool)
	for range maxServers {
		asked[r.key()] = true
		ans, err := c.show(ctx, r, object)
		if err != nil {
			return 0, err
		}
		next, status := c.next(r, ans, object)
		if next.host == "" || asked[next.key()] {
			return status, nil
		}
		if next.announce {
			c.printf("\n\nFound a referral to %s.\n\n", next.label())
		}
		if r.registry {
			// A registrar gets the name alone, without a word of the registry
			// such as "domain".
			object = object[strings.LastIndexByte(object, ' ')+1:]
		}
		r = next
	}
	c.inv.Errorf("stopped after %d servers, because each one names another", maxServers)
	return exitNone, nil
}

// next returns the server that the answer ans of the server r names for
// object, or a server with no host, and the status when no server follows.
func (c *client) next(r server, ans *answer, object string) (server, int) {
	if r.first {
		// The answer is that of whois.iana.org for -I.
		host := ans.refer
		if host == "" && strings.ContainsAny(object, ".:/0123456789") {
			host = ans.whois
		}
		if s, ok := bareServer(host); ok {
			s.explicit = true
			return s, exitOK
		}
		return server{}, exitNone
	}
	// The applet cannot read a query in the syntax of a server, so the next
	// server gets no such query.
	plain := len(c.o.flags) == 0 && !c.o.noRecursion
	single := plain && object != "" && !strings.Contains(object, " ")
	switch {
	case r.host == hostIANA && single:
		if s, ok := bareServer(ans.refer); ok {
			s.announce = true
			return s, exitOK
		}
	case r.host == hostARIN && single:
		if s, ok := referralServer(ans.referral); ok {
			s.announce = true
			return s, exitOK
		}
	case r.registry && plain:
		if s, ok := bareServer(ans.registrar); ok && !ans.registrant && s.host != r.host {
			s.explicit = true
			return s, exitOK
		}
		if r.host == hostVerisign {
			// The registry has no such domain. It holds a referral for
			// each domain that it has.
			return server{}, exitNone
		}
	}
	return server{}, exitOK
}

// printf writes a line of the client to the standard output. The writer
// keeps an error for the next flush.
func (c *client) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.out, format, args...)
}
