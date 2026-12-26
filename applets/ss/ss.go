// Package ss is the applet ss, which follows ss of iproute2 7.4.0 (D47, D51,
// W262). It lists the sockets of the system through the part SocketTable of
// the host. On Linux that part asks the kernel through netlink, which gives
// the timers, the memory and the information of -i. On another system, ss
// shows the columns that the system can fill, and an option that the system
// cannot answer fails with a message.
//
// ss only reads sockets: the options that close sockets (-K), wait for events
// (-E), enter a namespace (-N) or read programs of BPF (-b) are out. No code
// of iproute2 is in it.
package ss

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sockets"
	"github.com/xo/hail/vfs"
)

// Ss is the applet ss.
var Ss = &applet.Command{Name: "ss", Run: run}

// The limits of the files that ss reads.
const (
	maxFilterFile = 1 << 20
	maxDumpFile   = 64 << 20
)

// statusUsage is the status of an error in the command line.
const statusUsage = 255

// usageText is the usage of ss, in the words of hail.
const usageText = `Usage: ss [OPTION]... [FILTER]
List the sockets of the system.

What to list:
  -t, --tcp              TCP
  -u, --udp              UDP
  -w, --raw              raw sockets
  -x, --unix             the sockets of the domain unix
  -M, --mptcp            MPTCP
  -S, --sctp             SCTP
  -0, --packet           packet sockets
      --vsock            the sockets between a virtual machine and its host
      --xdp              the sockets of XDP
  -4, --ipv4             IPv4 only
  -6, --ipv6             IPv6 only
  -f, --family=FAMILY    inet, inet6, link, unix, netlink, vsock or xdp
  -A, --query=LIST       a list with commas of: all, inet, tcp, mptcp, udp,
                         raw, sctp, unix, unix_stream, unix_dgram,
                         unix_seqpacket, packet, packet_raw, packet_dgram,
                         netlink, vsock, vsock_stream, vsock_dgram, xdp.
                         A ! before a name takes it out.
  -a, --all              every state
  -l, --listening        the sockets that listen
  -B, --bound-inactive   the sockets of TCP with an address and no use

What to show:
  -n, --numeric          the numbers of ports, not their names
  -r, --resolve          the names of hosts
  -p, --processes        the processes that have the socket
  -T, --threads          with -p, the threads
  -o, --options          the timer
  -e, --extended         the user, the inode, the cookie and more
  -m, --memory           the memory
  -i, --info             what the protocol says about itself
      --tos              the type of service and the class of traffic
      --cgroup           the control group
      --inet-sockopt     the options of the socket
  -s, --summary          counts of the sockets
  -H, --no-header        no line of titles
  -Q, --no-queues        no columns for the queues
  -O, --oneline          one line for each socket
  -D, --diag=FILE        write the raw messages about TCP to FILE
  -F, --filter=FILE      read the filter from FILE
  -h, --help             show this help
  -V, --version          show the version

FILTER is [state STATE]... [exclude STATE]... [EXPRESSION]
  STATE is established, syn-sent, syn-recv, fin-wait-1, fin-wait-2,
  time-wait, closed, close-wait, last-ack, listening, closing,
  bound-inactive, or one of the groups all, connected, synchronized, bucket
  and big.
  EXPRESSION joins these with and, or, not and ( ):
    src HOST, dst HOST, sport OP PORT, dport OP PORT, dev LINK,
    fwmark MARK[/MASK], cgroup PATH, autobound
  OP is =, !=, >, <, >= or <=.
`

// options are the options of ss, in the order of its help.
var optionList = []sockets.Option{
	{Name: "help", Short: 'h', Long: "help"},
	{Name: "version", Short: 'V', Long: "version"}, {Name: "version", Short: 'v'},
	{Name: "numeric", Short: 'n', Long: "numeric"},
	{Name: "resolve", Short: 'r', Long: "resolve"},
	{Name: "options", Short: 'o', Long: "options"},
	{Name: "extended", Short: 'e', Long: "extended"},
	{Name: "memory", Short: 'm', Long: "memory"},
	{Name: "info", Short: 'i', Long: "info"},
	{Name: "processes", Short: 'p', Long: "processes"},
	{Name: "threads", Short: 'T', Long: "threads"},
	{Name: "bpf", Short: 'b', Long: "bpf"}, {Name: "bpf-maps", Long: "bpf-maps"}, {Name: "bpf-map-id", Long: "bpf-map-id", Value: true},
	{Name: "events", Short: 'E', Long: "events"},
	{Name: "tcp", Short: 't', Long: "tcp"},
	{Name: "mptcp", Short: 'M', Long: "mptcp"},
	{Name: "sctp", Short: 'S', Long: "sctp"},
	{Name: "udp", Short: 'u', Long: "udp"},
	{Name: "raw", Short: 'w', Long: "raw"},
	{Name: "unix", Short: 'x', Long: "unix"},
	{Name: "tipc", Long: "tipc"}, {Name: "tipcinfo", Long: "tipcinfo"},
	{Name: "vsock", Long: "vsock"}, {Name: "xdp", Long: "xdp"},
	{Name: "all", Short: 'a', Long: "all"},
	{Name: "listening", Short: 'l', Long: "listening"},
	{Name: "bound-inactive", Short: 'B', Long: "bound-inactive"},
	{Name: "ipv4", Short: '4', Long: "ipv4"}, {Name: "ipv6", Short: '6', Long: "ipv6"},
	{Name: "packet", Short: '0', Long: "packet"},
	{Name: "family", Short: 'f', Long: "family", Value: true},
	{Name: "query", Short: 'A', Long: "query", Value: true}, {Name: "query", Long: "socket", Value: true},
	{Name: "summary", Short: 's', Long: "summary"},
	{Name: "diag", Short: 'D', Long: "diag", Value: true},
	{Name: "filter", Short: 'F', Long: "filter", Value: true},
	{Name: "net", Short: 'N', Long: "net", Value: true},
	{Name: "context", Short: 'Z', Long: "context"}, {Name: "contexts", Short: 'z', Long: "contexts"},
	{Name: "kill", Short: 'K', Long: "kill"},
	{Name: "no-header", Short: 'H', Long: "no-header"},
	{Name: "oneline", Short: 'O', Long: "oneline"},
	{Name: "tos", Long: "tos"}, {Name: "cgroup", Long: "cgroup"}, {Name: "inet-sockopt", Long: "inet-sockopt"},
	{Name: "no-queues", Short: 'Q', Long: "no-queues"},
}

// options holds what the options of ss ask for.
type options struct {
	numeric, resolve               bool
	timers, extended, memory, info bool
	processes, threads             bool
	tos, cgroup, sockopt           bool
	noHeader, noQueues, oneline    bool
	summary                        bool
	dump, filterFile               string
	selection
}

// fatal is an error that ends ss with a status.
type fatal struct {
	status int
	// text is what goes to the standard error, with its newlines.
	text string
	// usage asks for the usage after the text.
	usage bool
}

// Error returns the text of the error.
func (f *fatal) Error() string { return strings.TrimSuffix(f.text, "\n") }

// usageError returns an error in the command line, which shows the usage.
func usageError(format string, args ...any) error {
	return &fatal{status: statusUsage, text: "ss: " + fmt.Sprintf(format, args...) + "\n", usage: true}
}

// failure returns an error with the status 1, whose text has the name of ss.
func failure(format string, args ...any) error {
	return &fatal{status: 1, text: "ss: " + fmt.Sprintf(format, args...) + "\n"}
}

// errDone ends ss with the status 0, after its help or its version.
var errDone = errors.New("done")

// ss is one run of ss.
type ss struct {
	ctx   context.Context
	inv   *applet.Invocation
	o     options
	names *sockets.Names
	own   *sockets.Owners
	out   *bufio.Writer
	utf8  bool

	filter expression
	// needAuto says that the filter has the test autobound. auto then holds
	// the cookies of the sockets whose port the system chose, for each table
	// of a system that knows them.
	needAuto bool
	auto     map[tableKey]map[uint64]bool
	// askKernel says that the test autobound takes the answer of auto.
	askKernel bool
	// kinds are the kinds of addresses that the filter names.
	kinds  []kindOf
	cgroup cgroups
	table  table
}

// tableKey names a table of sockets with addresses of IP.
type tableKey struct {
	kind   applet.SocketKind
	family int
}

// run runs ss.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &ss{
		ctx: ctx, inv: inv, names: sockets.NewNames(inv), out: bufio.NewWriter(inv.Stdout),
		utf8: inv.LocaleUTF8("LC_CTYPE"),
	}
	s.cgroup.inv = inv
	err := s.main()
	if werr := s.out.Flush(); werr != nil {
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
	return applet.Exit(1)
}

// left holds the options that hail does not have, with the reason.
var left = map[string]string{
	"kill":       "hail does not close the sockets of other programs",
	"events":     "hail does not wait for sockets that end",
	"net":        "run ss in the namespace with ip netns exec",
	"bpf":        "hail does not read programs of BPF",
	"bpf-maps":   "hail does not read programs of BPF",
	"bpf-map-id": "hail does not read programs of BPF",
	"tipc":       "hail does not list the sockets of TIPC",
	"tipcinfo":   "hail does not list the sockets of TIPC",
}

// set sets the option name with the value value.
func (s *ss) set(name, value string) error {
	o := &s.o
	if reason, ok := left[name]; ok {
		return failure("--%s: %s", name, reason)
	}
	switch name {
	case "help":
		_, _ = s.out.WriteString(usageText)
		return errDone
	case "version":
		_ = s.out.Flush()
		s.inv.WriteVersion()
		return errDone
	case "context", "contexts":
		return failure("SELinux is not enabled.")
	case "numeric":
		o.numeric = true
	case "resolve":
		o.resolve = true
	case "options":
		o.timers = true
	case "extended":
		o.extended = true
	case "memory":
		o.memory = true
	case "info":
		o.info = true
	case "processes":
		o.processes = true
	case "threads":
		o.threads = true
	case "tos":
		o.tos = true
	case "cgroup":
		o.cgroup = true
	case "inet-sockopt":
		o.sockopt = true
	case "no-header":
		o.noHeader = true
	case "no-queues":
		o.noQueues = true
	case "oneline":
		o.oneline = true
	case "summary":
		o.summary = true
	case "diag":
		if o.dump != "" {
			return usageError("the option -D can be there only once")
		}
		o.dump = value
	case "filter":
		if o.filterFile != "" {
			return &fatal{status: statusUsage, text: "More than one filter file\n"}
		}
		o.filterFile = value
	default:
		return s.o.choose(name, value, s.out)
	}
	return nil
}

// main reads the command line and lists the sockets.
func (s *ss) main() error {
	_, posix := s.inv.Env.Lookup("POSIXLY_CORRECT")
	args, err := sockets.Getopt(s.inv.Args[1:], optionList, posix, s.set)
	if err != nil {
		var f *fatal
		if errors.As(err, &f) || errors.Is(err, errDone) {
			return err
		}
		return usageError("%s", err)
	}
	if s.o.summary {
		if err := s.summary(); err != nil {
			return err
		}
		if !s.o.chosen() && len(args) == 0 && s.o.filterFile == "" {
			return nil
		}
	}
	if s.o.filterFile != "" {
		words, err := s.readFilter(s.o.filterFile)
		if err != nil {
			return err
		}
		args = append(words, args...)
	}
	if args, err = s.o.states(args); err != nil {
		return err
	}
	if s.filter, err = s.parseFilter(args); err != nil {
		return err
	}
	s.narrow()
	if err := s.o.finish(); err != nil {
		return err
	}
	if s.o.dump != "" {
		return s.writeDump()
	}
	if err := s.load(); err != nil {
		return err
	}
	s.table.write(s.out, s.width())
	return nil
}

// width returns the width of the screen for the layout: the value of COLUMNS,
// the width of the terminal, or 0 without either.
func (s *ss) width() int {
	if n, err := strconv.Atoi(s.inv.Env.Get("COLUMNS")); err == nil && n > 0 {
		return min(n, maxWidth)
	}
	if !s.inv.IsTerminal(1) {
		return 0
	}
	if size, err := s.inv.TerminalSize(1); err == nil && size.Cols > 0 {
		return int(size.Cols)
	}
	return 80
}

// maxWidth is the widest screen.
const maxWidth = 1 << 16

// readFilter returns the words of the file name, or of the standard input for
// the name -. A line that starts with # is a comment.
func (s *ss) readFilter(name string) ([]string, error) {
	r := io.Reader(s.inv.Stdin)
	if name != "-" {
		f, err := s.inv.Open(name)
		if err != nil {
			return nil, &fatal{status: statusUsage, text: "fopen filter file: " + applet.ErrorText(err) + "\n"}
		}
		defer f.Close()
		r = f
	}
	buf, err := io.ReadAll(io.LimitReader(r, maxFilterFile))
	if err != nil {
		return nil, &fatal{status: statusUsage, text: "fopen filter file: " + applet.ErrorText(err) + "\n"}
	}
	var words []string
	for line := range strings.Lines(string(buf)) {
		if !strings.HasPrefix(line, "#") {
			words = append(words, strings.Fields(line)...)
		}
	}
	return words, nil
}

// details returns what the options need from the kernel for the kind kind.
func (o *options) details() applet.SocketFields {
	var d applet.SocketFields
	for _, x := range []struct {
		on    bool
		field applet.SocketFields
	}{
		{o.memory, applet.SocketMemory}, {o.info, applet.SocketInfo},
		{o.tos, applet.SocketTOS}, {o.extended, applet.SocketExtended},
	} {
		if x.on {
			d |= x.field
		}
	}
	return d
}

// queries returns the sources that hold the sockets of the selection, in the
// order of the output.
func (s *ss) queries() []applet.SocketQuery {
	var out []applet.SocketQuery
	for _, src := range sources {
		if s.o.tables&src.tables == 0 {
			continue
		}
		q := applet.SocketQuery{Kind: src.kind, States: s.o.mask, Details: s.o.details()}
		if src.closed {
			// These sockets have no state. ss counts them as closed.
			if s.o.mask&(1<<applet.SocketClosed) == 0 {
				continue
			}
			q.States = 0
		}
		if !src.kind.Inet() {
			out = append(out, q)
			continue
		}
		for _, family := range []int{4, 6} {
			if s.o.family == 0 || s.o.family == family {
				q.Family = family
				out = append(out, q)
			}
		}
	}
	return out
}

// load reads the sockets and fills the table.
func (s *ss) load() error {
	s.table.columns = s.columns()
	if !s.o.noHeader {
		s.table.header()
	}
	var lists []*applet.SocketList
	inodes, failed := false, error(nil)
	for _, q := range s.queries() {
		list, err := s.list(q)
		if errors.Is(err, errors.ErrUnsupported) {
			// A system lists the kinds that it has. A kind that the user
			// named must be there.
			if s.o.named&tablesOf(q.Kind) == 0 {
				continue
			}
			err = failure("the system does not list sockets of the kind %v", q.Kind)
		}
		if err != nil {
			return err
		}
		if err := s.answers(q, list); err != nil {
			if s.o.named&tablesOf(q.Kind) != 0 || failed == nil {
				failed = err
			}
			continue
		}
		if s.needAuto && q.Kind.Inet() {
			s.findAuto(q)
		}
		inodes = inodes || list.Has&applet.SocketInode != 0
		lists = append(lists, list)
	}
	if failed != nil {
		return failed
	}
	if s.o.processes {
		var err error
		if s.own, err = sockets.NewOwners(s.ctx, s.inv, inodes, s.o.threads); err != nil {
			return err
		}
	}
	for _, list := range lists {
		for i := range list.Sockets {
			sock := &list.Sockets[i]
			if !s.o.wants(sock) || !s.matches(sock) {
				continue
			}
			s.row(sock, list.Has)
		}
	}
	return nil
}

// findAuto finds the sockets of q whose port the system chose. A system that
// does not know them leaves the test to the number of the port.
func (s *ss) findAuto(q applet.SocketQuery) {
	q.AutoPort, q.Details = true, 0
	list, err := s.list(q)
	if err != nil || list.Has&applet.SocketAutoPort == 0 || list.Has&applet.SocketCookie == 0 {
		return
	}
	cookies := make(map[uint64]bool)
	for i := range list.Sockets {
		cookies[list.Sockets[i].Cookie] = true
	}
	if s.auto == nil {
		s.auto = make(map[tableKey]map[uint64]bool)
	}
	s.auto[tableKey{q.Kind, q.Family}] = cookies
}

// list returns the sockets of q. TCPDIAG_FILE names a file that ss -D wrote,
// which stands for the sockets of TCP.
func (s *ss) list(q applet.SocketQuery) (*applet.SocketList, error) {
	name := s.inv.Env.Get("TCPDIAG_FILE")
	if name == "" || q.Kind != applet.SocketTCP {
		return s.inv.SocketTableOf().ListSockets(s.ctx, q)
	}
	list := &applet.SocketList{Has: ^applet.SocketAutoPort}
	if s.o.family == 0 && q.Family == 6 {
		// The file holds both families, and the query for IPv4 gave them.
		return list, nil
	}
	f, err := s.inv.Open(name)
	if err != nil {
		// The reference goes on without the sockets of TCP.
		_, _ = io.WriteString(s.inv.Stderr, "fopen($TCPDIAG_FILE): "+applet.ErrorText(err)+"\n")
		return list, nil
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, maxDumpFile))
	if err != nil {
		return nil, err
	}
	found, done, err := applet.DecodeSocketDump(q.Kind, buf)
	if err != nil {
		return nil, failure("%s: %s", name, applet.ErrorText(err))
	}
	if !done {
		_, _ = io.WriteString(s.inv.Stderr, "Unexpected EOF reading $TCPDIAG_FILE\n")
	}
	list.Sockets = slices.DeleteFunc(found, func(x applet.Socket) bool { return s.o.family != 0 && x.Family != s.o.family })
	return list, nil
}

// answers fails when an option asks for something that the system does not
// give for the sockets of q.
func (s *ss) answers(q applet.SocketQuery, list *applet.SocketList) error {
	inet := q.Kind.Inet()
	if q.Kind == applet.SocketUnix && list.Has&applet.SocketListen == 0 && s.o.stateOnly(applet.SocketListening) {
		return failure("the system does not say which sockets of the kind unix listen")
	}
	for _, x := range []struct {
		on    bool
		field applet.SocketFields
		flag  string
	}{
		{s.o.processes, applet.SocketInode | applet.SocketOwners, "-p"},
		{s.o.timers && q.Kind == applet.SocketTCP, applet.SocketTimers, "-o"},
		{s.o.memory && q.Kind != applet.SocketVsock, applet.SocketMemory, "-m"},
		{s.o.info && (q.Kind == applet.SocketTCP || q.Kind == applet.SocketMPTCP || q.Kind == applet.SocketSCTP), applet.SocketInfo, "-i"},
		{s.o.tos && inet, applet.SocketTOS, "--tos"},
		{s.o.cgroup && inet, applet.SocketExtended, "--cgroup"},
		{s.o.sockopt && inet, applet.SocketExtended, "--inet-sockopt"},
		{s.o.extended, applet.SocketUser | applet.SocketInode | applet.SocketCookie, "-e"},
	} {
		if x.on && list.Has&x.field == 0 {
			return failure("%s: the system does not give this for sockets of the kind %v", x.flag, q.Kind)
		}
	}
	return nil
}

// writeDump writes the messages of the kernel about the sockets of TCP to the
// file of -D.
func (s *ss) writeDump() error {
	var buf bytes.Buffer
	for _, family := range []int{4, 6} {
		if s.o.family != 0 && s.o.family != family {
			continue
		}
		q := applet.SocketQuery{Kind: applet.SocketTCP, Family: family, States: s.o.mask, Details: s.o.details()}
		list, err := s.list(q)
		if err != nil {
			return err
		}
		for _, x := range list.Sockets {
			if x.Raw == nil {
				return failure("-D: %v: %s", q.Kind, "the system does not give the messages of the kernel")
			}
			buf.Write(x.Raw)
		}
	}
	// The message that ends a dump: a header and a status of 0.
	end := binary.NativeEndian.AppendUint32(nil, 20)
	end = binary.NativeEndian.AppendUint16(end, 3)
	end = append(end, make([]byte, 14)...)
	buf.Write(end)
	if s.o.dump == "-" {
		_, err := s.out.Write(buf.Bytes())
		return err
	}
	f, err := s.inv.OpenFile(s.o.dump, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return &fatal{status: statusUsage, text: "fopen dump file: " + applet.ErrorText(err) + "\n"}
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
