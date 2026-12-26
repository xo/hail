// Package netstat is the applet netstat, which follows netstat of net-tools
// 2.10 on every system (D47, D51, W262). It lists the sockets of the system,
// the routes, the links, the multicast groups and the counters of the
// protocols. The sockets come from the part SocketTable of the host, and the
// routes and the links from the part NetConfig, which ip uses. The counters
// come from /proc/net, so only Linux has them.
//
// No code of net-tools is in it. The words of the counters are those that the
// reference prints, taken from its output.
package netstat

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sockets"
)

// Netstat is the applet netstat.
var Netstat = &applet.Command{Name: "netstat", Run: run}

// The statuses of netstat.
const (
	statusError = 1
	statusUsage = 3
)

// usageText is the usage of netstat, in the words of hail.
const usageText = `Usage: netstat [OPTION]...
List the sockets of the system, or what else the network has.

What to list, in place of the sockets:
  -r, --route           the routes
  -i, --interfaces      the links and their counters
  -g, --groups          the multicast groups
  -s, --statistics      the counters of the protocols

Which sockets:
  -t, --tcp             TCP
  -u, --udp             UDP
  -U, --udplite         UDP-Lite
  -S, --sctp            SCTP
  -w, --raw             raw sockets
  -x, --unix            the sockets of the domain unix
  -4, --inet            IPv4 only
  -6, --inet6           IPv6 only
  -A, --protocol=LIST   the families of LIST, with commas: inet, inet6, unix
  -l, --listening       the sockets that listen
  -a, --all             every socket, and with -i every link
                        Without -a or -l, the sockets with a peer

What to show:
  -n, --numeric         numbers, not names
      --numeric-hosts   the numbers of hosts
      --numeric-ports   the numbers of ports
      --numeric-users   the numbers of users
  -W, --wide            whole addresses
  -e, --extend          the user and the inode, and more for the routes
  -p, --programs        the process that has the socket
  -o, --timers          the timer
  -F, --fib             with -r, the table of routes, as without it
  -C, --cache           with -r, the cache of routes
  -c, --continuous      list again each second
  -v, --verbose         no effect
  -N, --symbolic        no effect
  -h, --help            show this help
  -V, --version         show the version
`

// optionList holds the options of netstat.
var optionList = []sockets.Option{
	{Name: "route", Short: 'r', Long: "route"},
	{Name: "interfaces", Short: 'i', Long: "interfaces"},
	{Name: "groups", Short: 'g', Long: "groups"},
	{Name: "statistics", Short: 's', Long: "statistics"},
	{Name: "masquerade", Short: 'M', Long: "masquerade"},
	{Name: "tcp", Short: 't', Long: "tcp"},
	{Name: "udp", Short: 'u', Long: "udp"},
	{Name: "udplite", Short: 'U', Long: "udplite"},
	{Name: "sctp", Short: 'S', Long: "sctp"},
	{Name: "raw", Short: 'w', Long: "raw"},
	{Name: "unix", Short: 'x', Long: "unix"},
	{Name: "inet", Short: '4', Long: "inet"},
	{Name: "inet6", Short: '6', Long: "inet6"},
	{Name: "ax25", Long: "ax25"}, {Name: "ipx", Long: "ipx"}, {Name: "netrom", Long: "netrom"},
	{Name: "rose", Long: "rose"}, {Name: "x25", Long: "x25"},
	{Name: "protocol", Short: 'A', Long: "protocol", Value: true},
	{Name: "listening", Short: 'l', Long: "listening"},
	{Name: "all", Short: 'a', Long: "all"},
	{Name: "numeric", Short: 'n', Long: "numeric"},
	{Name: "numeric-hosts", Long: "numeric-hosts"},
	{Name: "numeric-ports", Long: "numeric-ports"},
	{Name: "numeric-users", Long: "numeric-users"},
	{Name: "wide", Short: 'W', Long: "wide"},
	{Name: "extend", Short: 'e', Long: "extend"},
	{Name: "programs", Short: 'p', Long: "programs"},
	{Name: "timers", Short: 'o', Long: "timers"},
	{Name: "fib", Short: 'F', Long: "fib"},
	{Name: "cache", Short: 'C', Long: "cache"},
	{Name: "continuous", Short: 'c', Long: "continuous"},
	{Name: "verbose", Short: 'v', Long: "verbose"},
	{Name: "symbolic", Short: 'N', Long: "symbolic"},
	{Name: "context", Short: 'Z', Long: "context"},
	{Name: "help", Short: 'h', Long: "help"},
	{Name: "version", Short: 'V', Long: "version"},
}

// oldFamilies are the families that the reference knows and that hail does not
// list, with their names in a message.
var oldFamilies = map[string]string{"ax25": "AX25", "ipx": "IPX", "netrom": "NETROM", "rose": "ROSE", "x25": "X25"}

// options holds what the options of netstat ask for.
type options struct {
	routes, links, groups, statistics bool
	// kinds are the kinds of sockets that an option names, and unix says
	// that one names the domain unix.
	kinds map[applet.SocketKind]bool
	unix  bool
	// inet and inet6 are the families that an option names.
	inet, inet6 bool
	// old is a family of oldFamilies, or "".
	old string

	listening, all                         bool
	numericHosts, numericPorts, numericIDs bool
	wide, programs, timers                 bool
	fib, cache, continuous                 bool
	extend                                 int
}

// family returns the family that the options name: 4, 6, or 0 for both.
func (o *options) family() int {
	switch {
	case o.inet && !o.inet6:
		return 4
	case o.inet6 && !o.inet:
		return 6
	}
	return 0
}

// inetSockets reports whether to list the sockets with addresses of IP.
func (o *options) inetSockets() bool {
	return len(o.kinds) > 0 || o.inet || o.inet6 || !o.unix && !o.groups && o.old == ""
}

// unixSockets reports whether to list the sockets of the domain unix.
func (o *options) unixSockets() bool {
	return o.unix || len(o.kinds) == 0 && !o.inet && !o.inet6 && !o.groups && o.old == ""
}

// title returns the words in parentheses after the titles of the sockets.
func (o *options) title() string {
	switch {
	case o.all:
		return "servers and established"
	case o.listening:
		return "only servers"
	}
	return "w/o servers"
}

// wants reports whether to list a socket. server says that it has no peer.
func (o *options) wants(server bool) bool {
	return o.all || server == o.listening
}

// fatal is an error that ends netstat with a status. Its text goes to the
// standard error, and the usage after it when usage is true.
type fatal struct {
	status int
	text   string
	usage  bool
}

// Error returns the text of the error.
func (f *fatal) Error() string { return strings.TrimSuffix(f.text, "\n") }

// failure returns an error with the status 1, whose text has the name of
// netstat.
func failure(format string, args ...any) error {
	return &fatal{status: statusError, text: "netstat: " + fmt.Sprintf(format, args...) + "\n"}
}

// noSupport returns the error for something that the system does not have.
func noSupport(what string) error {
	return failure("no support for `%s' on this system.", what)
}

// errDone ends netstat with the status 0, after its help or its version.
var errDone = errors.New("done")

// netstat is one run of netstat.
type netstat struct {
	ctx   context.Context
	inv   *applet.Invocation
	o     options
	out   *bufio.Writer
	names *sockets.Names
	own   *sockets.Owners
	users map[int]string
	utf8  bool
}

// run runs netstat.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	n := &netstat{ctx: ctx, inv: inv, out: bufio.NewWriter(inv.Stdout), utf8: inv.LocaleUTF8("LC_CTYPE")}
	err := n.main()
	if werr := n.out.Flush(); werr != nil {
		return inv.WriteError(werr)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	var f *fatal
	switch {
	case err == nil, errors.Is(err, errDone):
		return applet.Exit(0)
	case errors.As(err, &f):
		_, _ = io.WriteString(inv.Stderr, f.text)
		if f.usage {
			_, _ = io.WriteString(inv.Stderr, usageText)
		}
		return applet.Exit(f.status)
	}
	inv.Errorf("%s", applet.ErrorText(err))
	return applet.Exit(statusError)
}

// warn writes a line to the standard error, after what the run has printed.
func (n *netstat) warn(format string, args ...any) {
	_ = n.out.Flush()
	_, _ = fmt.Fprintf(n.inv.Stderr, format+"\n", args...)
}

// kindOf holds the kinds of sockets that an option names.
var kindOf = map[string]applet.SocketKind{
	"tcp": applet.SocketTCP, "udp": applet.SocketUDP, "udplite": applet.SocketUDPLite, "sctp": applet.SocketSCTP, "raw": applet.SocketRaw,
}

// set sets the option name with the value value.
func (n *netstat) set(name, value string) error {
	o := &n.o
	if k, ok := kindOf[name]; ok {
		o.kinds[k] = true
		return nil
	}
	switch name {
	case "help":
		_, _ = n.out.WriteString(usageText)
		return errDone
	case "version":
		_ = n.out.Flush()
		n.inv.WriteVersion()
		return errDone
	case "context":
		return &fatal{status: statusError, text: "SELinux is not enabled for this application.\n"}
	case "masquerade":
		return noSupport("ip_masquerade")
	case "protocol":
		for f := range strings.SplitSeq(value, ",") {
			if err := n.setFamily(f); err != nil {
				return err
			}
		}
	case "route":
		o.routes = true
	case "interfaces":
		o.links = true
	case "groups":
		o.groups = true
	case "statistics":
		o.statistics = true
	case "listening":
		o.listening = true
	case "all":
		o.all = true
	case "numeric":
		o.numericHosts, o.numericPorts, o.numericIDs = true, true, true
	case "numeric-hosts":
		o.numericHosts = true
	case "numeric-ports":
		o.numericPorts = true
	case "numeric-users":
		o.numericIDs = true
	case "wide":
		o.wide = true
	case "extend":
		o.extend++
	case "programs":
		o.programs = true
	case "timers":
		o.timers = true
	case "fib":
		o.fib = true
	case "cache":
		o.cache = true
	case "continuous":
		o.continuous = true
	case "verbose", "symbolic":
	default:
		return n.setFamily(name)
	}
	return nil
}

// setFamily adds the address family name.
func (n *netstat) setFamily(name string) error {
	switch name {
	case "inet":
		n.o.inet = true
	case "inet6":
		n.o.inet6 = true
	case "unix":
		n.o.unix = true
	default:
		if _, ok := oldFamilies[name]; !ok {
			return &fatal{status: statusError, text: fmt.Sprintf("Unknown address family `%s'.\n", sockets.Clean(name, n.utf8))}
		}
		n.o.old = name
	}
	return nil
}

// main reads the command line, and lists what it asks for.
func (n *netstat) main() error {
	n.o.kinds = make(map[applet.SocketKind]bool)
	_, posix := n.inv.Env.Lookup("POSIXLY_CORRECT")
	// The reference ignores the operands.
	if _, err := sockets.Getopt(n.inv.Args[1:], optionList, posix, n.set); err != nil {
		var f *fatal
		if errors.As(err, &f) || errors.Is(err, errDone) {
			return err
		}
		return &fatal{status: statusUsage, text: "netstat: " + err.Error() + "\n", usage: true}
	}
	o := &n.o
	if o.links && (o.routes || o.statistics) || o.routes && o.statistics {
		return &fatal{status: statusUsage, usage: true}
	}
	list := n.sockets
	switch {
	case o.links:
		_, _ = n.out.WriteString("Kernel Interface table\n")
		list = n.linkTable
	case o.routes:
		list = n.routeTables
	case o.statistics:
		list = n.statistics
	}
	for {
		// A name or a process can change between two lists.
		n.names, n.own, n.users = sockets.NewNames(n.inv), nil, make(map[int]string)
		if err := list(); err != nil || !o.continuous {
			return err
		}
		if err := n.out.Flush(); err != nil {
			return err
		}
		if err := n.inv.Sleep(n.ctx, time.Second); err != nil {
			return err
		}
	}
}
