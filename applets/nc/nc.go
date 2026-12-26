// Package nc is the applet nc, also named netcat, which follows OpenBSD
// netcat as Debian builds it, at the release that Arch Linux installs as
// openbsd-netcat (D47, D51, W157). It connects to a server or listens for
// one client over TCP, UDP or a socket of Unix, and copies the standard
// input to the socket and the socket to the standard output. It reaches
// the network only through the part Sockets of the host (D49).
package nc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/services"
)

// Nc is the applet nc.
var Nc = &applet.Command{Name: "nc", Run: run}

// Netcat is the applet netcat, the same program as nc.
var Netcat = &applet.Command{Name: "netcat", Run: run}

// optstring is the string of getopt of netcat 1.239 of Debian. A letter
// before ':' takes a value.
const optstring = "46bCDdFhI:i:klM:m:NnO:P:p:q:rSs:T:tUuV:vW:w:X:x:Zz"

// unsupported holds the flags of netcat that the applet does not have.
// The applet ends with a message that names the flag, so that a script does
// not go on with a wrong result.
const unsupported = "bDFIMmOPrSTtVXxZ"

// options holds what the flags ask for.
type options struct {
	family     string // "", "4" or "6"
	crlf       bool
	noStdin    bool
	keep       bool
	listen     bool
	shutdown   bool
	numeric    bool
	port       string
	quit       time.Duration
	quitSet    bool
	source     string
	unixSock   bool
	udp        bool
	verbose    bool
	recvLimit  int
	interval   time.Duration
	timeout    time.Duration
	timeoutSet bool
	scan       bool
}

// nc is one run of nc.
type nc struct {
	ctx  context.Context
	inv  *applet.Invocation
	o    options
	sock applet.Sockets
	// services holds /etc/services, read once.
	services []services.Service
	read     bool
}

// run runs nc.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	n := &nc{ctx: ctx, inv: inv, sock: inv.SocketsOf()}
	args, res, ok := n.parse()
	if !ok {
		return res
	}
	var st int
	switch {
	case n.o.listen:
		st = n.serve(args)
	default:
		st = n.connect(args)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if st < 0 {
		return applet.Killed(applet.SIGPIPE)
	}
	return applet.Exit(st)
}

// usage writes the lines of usage of netcat to the standard error, and
// returns the status 1.
func (n *nc) usage() applet.Result {
	writeUsage(n.inv.Stderr)
	return applet.Exit(1)
}

// writeUsage writes the lines of usage of netcat 1.239 of Debian to w.
// They name nc under every name.
func writeUsage(w io.Writer) {
	_, _ = io.WriteString(w, "usage: nc [-46CDdFhklNnrStUuvZz] [-I length] [-i interval] [-M ttl]\n"+
		"\t  [-m minttl] [-O length] [-P proxy_username] [-p source_port]\n"+
		"\t  [-q seconds] [-s sourceaddr] [-T keyword] [-V rtable] [-W recvlimit]\n"+
		"\t  [-w timeout] [-X proxy_protocol] [-x proxy_address[:port]]\n"+
		"\t  [destination] [port]\n")
}

// writeHelp writes the help of nc to the standard error, as netcat does.
func (n *nc) writeHelp() {
	w := n.inv.Stderr
	if line := applet.Known(n.inv.Applet).Line; line != "" {
		_, _ = fmt.Fprintln(w, line)
	}
	writeUsage(w)
	_, _ = io.WriteString(w, `	Connect to a server, or listen for a client, and copy the standard
	input to the socket and the socket to the standard output.

		-4		use IPv4 only
		-6		use IPv6 only
		-C		send CR and LF at the end of each line
		-d		do not read the standard input
		-h		show this help
		-i interval	wait this many seconds between lines and ports
		-k		after a client leaves, wait for another (with -l)
		-l		listen for a client
		-N		shut down the socket for writes at the end of the input
		-n		do not look up names of hosts
		-p port		use this local port
		-q seconds	end this many seconds after the end of the input
		-s sourceaddr	use this local address
		-U		use a socket of Unix
		-u		use UDP
		-v		say more
		-W recvlimit	end after this many reads from the socket
		-w timeout	end a connect or an idle socket after this many seconds
		-z		only check that each port is open
	A port can be a range, lo-hi, or a name of /etc/services.
	This nc is an applet of hail. It does not have the flags -b, -D, -F,
	-I, -M, -m, -O, -P, -r, -S, -T, -t, -V, -X, -x and -Z.
`)
}

// parse reads the flags as getopt of glibc reads them: the operands can
// come before the flags, and "--" ends the flags. It returns the operands.
func (n *nc) parse() ([]string, applet.Result, bool) {
	var operands []string
	args := n.inv.Args[1:]
	_, posix := n.inv.Env.Lookup("POSIXLY_CORRECT")
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			operands = append(operands, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			if posix {
				operands = append(operands, args[i:]...)
				break
			}
			operands = append(operands, a)
			continue
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			k := strings.IndexByte(optstring, c)
			if k < 0 || c == ':' {
				// getopt of glibc names the program as argv[0] gives it.
				_, _ = fmt.Fprintf(n.inv.Stderr, "%s: invalid option -- '%c'\n", n.inv.Name(), c)
				return nil, n.usage(), false
			}
			var val string
			if k+1 < len(optstring) && optstring[k+1] == ':' {
				switch {
				case j+1 < len(a):
					val = a[j+1:]
				case i+1 < len(args):
					i++
					val = args[i]
				default:
					_, _ = fmt.Fprintf(n.inv.Stderr, "%s: option requires an argument -- '%c'\n", n.inv.Name(), c)
					return nil, n.usage(), false
				}
				j = len(a)
			}
			if res, ok := n.flag(c, val); !ok {
				return nil, res, false
			}
		}
	}
	o := &n.o
	switch {
	case o.listen && o.scan:
		n.inv.Errorf("cannot use -z and -l")
		return nil, applet.Exit(1), false
	case !o.listen && o.keep:
		n.inv.Errorf("must use -l with -k")
		return nil, applet.Exit(1), false
	}
	return operands, applet.Result{}, true
}

// flag acts on the flag c with the value val.
func (n *nc) flag(c byte, val string) (applet.Result, bool) {
	o := &n.o
	fail := func(format string, args ...any) (applet.Result, bool) {
		n.inv.Errorf(format, args...)
		return applet.Exit(1), false
	}
	if strings.IndexByte(unsupported, c) >= 0 {
		return fail("the flag -%c is not supported by this nc", c)
	}
	switch c {
	case '4', '6':
		o.family = string(c)
	case 'C':
		o.crlf = true
	case 'd':
		o.noStdin = true
	case 'h':
		n.writeHelp()
		return applet.Exit(0), false
	case 'i':
		v, err := strconv.ParseUint(val, 10, 31)
		if err != nil {
			return fail("interval invalid: %s", val)
		}
		o.interval = time.Duration(v) * time.Second
	case 'k':
		o.keep = true
	case 'l':
		o.listen = true
	case 'N':
		o.shutdown = true
	case 'n':
		o.numeric = true
	case 'p':
		o.port = val
	case 'q':
		v, err := strconv.ParseInt(val, 10, 32)
		if err != nil {
			return fail("quit timer invalid: %s", val)
		}
		o.quitSet = v >= 0
		o.quit = time.Duration(v) * time.Second
	case 's':
		o.source = val
	case 'U':
		o.unixSock = true
	case 'u':
		o.udp = true
	case 'v':
		o.verbose = true
	case 'W':
		v, err := strconv.ParseUint(val, 10, 31)
		if err != nil {
			return fail("receive limit invalid: %s", val)
		}
		o.recvLimit = int(v)
	case 'w':
		v, err := strconv.ParseInt(val, 10, 32)
		switch {
		case err != nil:
			return fail("timeout invalid: %s", val)
		case v < 0:
			return fail("timeout too small: %s", val)
		}
		o.timeout, o.timeoutSet = time.Duration(v)*time.Second, true
	case 'z':
		o.scan = true
	}
	return applet.Result{}, true
}

// network returns the network of the sockets of nc.
func (n *nc) network() string {
	switch {
	case n.o.unixSock && n.o.udp:
		return "unixgram"
	case n.o.unixSock:
		return "unix"
	case n.o.udp:
		return "udp" + n.o.family
	}
	return "tcp" + n.o.family
}

// proto returns "tcp" or "udp", for the messages.
func (n *nc) proto() string {
	if n.o.udp {
		return "udp"
	}
	return "tcp"
}

// connect connects to the host and the ports of args, and returns the
// status, or -1 when a write to the standard output found no reader.
func (n *nc) connect(args []string) int {
	o := &n.o
	if o.unixSock {
		if len(args) != 1 {
			n.usage()
			return 1
		}
		return n.connectUnix(args[0])
	}
	switch len(args) {
	case 0:
		n.usage()
		return 1
	case 1:
		n.inv.Errorf("missing port number")
		return 1
	}
	host := args[0]
	var ports []int
	for _, p := range args[1:] {
		ps, err := n.ports(p)
		if err != nil {
			n.inv.Errorf("%s", err)
			return 1
		}
		ports = append(ports, ps...)
	}
	addrs, err := n.lookup(host, strconv.Itoa(ports[0]))
	if err != nil {
		n.inv.Errorf("%s", err)
		return 1
	}
	st := 1
	for i, port := range ports {
		if i > 0 && o.interval > 0 {
			if n.inv.Sleep(n.ctx, o.interval) != nil {
				return 1
			}
		}
		c, addr, ok := n.dial(host, addrs, port)
		if !ok {
			continue
		}
		st = 0
		if o.scan {
			if o.udp {
				ok = n.probeUDP(c)
				if !ok {
					_ = c.Close()
					st = 1
					continue
				}
			}
			n.succeeded(host, addr, port)
			_ = c.Close()
			continue
		}
		if o.verbose && !o.udp {
			n.succeeded(host, addr, port)
		}
		r := n.pump(c)
		_ = c.Close()
		if r < 0 {
			return r
		}
	}
	return st
}

// succeeded writes the line of a connection that worked.
func (n *nc) succeeded(host, addr string, port int) {
	name := host
	if addr != host {
		name = fmt.Sprintf("%s (%s)", host, addr)
	}
	_, _ = fmt.Fprintf(n.inv.Stderr, "Connection to %s %d port [%s/%s] succeeded!\n", name, port, n.proto(), n.serviceName(port))
}

// dial connects to port at each address of addrs in turn, and returns the
// first connection that works, with its address.
func (n *nc) dial(host string, addrs []string, port int) (net.Conn, string, bool) {
	o := &n.o
	local := ""
	if o.source != "" || o.port != "" {
		lp := "0"
		if o.port != "" {
			ps, err := n.ports(o.port)
			if err != nil {
				n.inv.Errorf("%s", err)
				return nil, "", false
			}
			lp = strconv.Itoa(ps[0])
		}
		local = net.JoinHostPort(o.source, lp)
	}
	for _, addr := range addrs {
		var timeout time.Duration
		if o.timeoutSet {
			timeout = o.timeout
		}
		c, err := n.sock.Dial(n.ctx, n.network(), local, net.JoinHostPort(addr, strconv.Itoa(port)), timeout)
		if err == nil {
			return c, addr, true
		}
		if n.ctx.Err() != nil {
			return nil, "", false
		}
		if isBind(err) {
			n.inv.Errorf("bind failed: %s", errText(err))
			return nil, "", false
		}
		if o.verbose {
			name := host
			if addr != host {
				name = fmt.Sprintf("%s (%s)", host, addr)
			}
			n.inv.Errorf("connect to %s port %d (%s) failed: %s", name, port, n.proto(), errText(err))
		}
	}
	return nil, "", false
}

// probeUDP tells whether a port of UDP answers, as netcat tells it: it
// writes a byte four times, and a refusal of the port fails a write.
func (n *nc) probeUDP(c net.Conn) bool {
	for range 4 {
		if _, err := c.Write([]byte("X")); err != nil {
			return false
		}
		if n.inv.Sleep(n.ctx, 10*time.Millisecond) != nil {
			return false
		}
	}
	return true
}

// connectUnix connects to the socket of Unix at path.
func (n *nc) connectUnix(path string) int {
	c, err := n.sock.Dial(n.ctx, n.network(), "", n.inv.Abs(path), 0)
	if err != nil {
		if n.ctx.Err() == nil {
			n.inv.Errorf("%s: %s", path, errText(err))
		}
		return 1
	}
	defer c.Close()
	if n.o.scan {
		return 0
	}
	if r := n.pump(c); r < 0 {
		return r
	}
	return 0
}

// serve listens, as -l asks, and returns the status.
func (n *nc) serve(args []string) int {
	o := &n.o
	var host, port string
	switch {
	case o.unixSock:
		if len(args) != 1 {
			n.usage()
			return 1
		}
		return n.serveUnix(args[0])
	case len(args) == 0:
		// -s and -p name the address and the port, as in Debian.
		if o.port == "" {
			n.inv.Errorf("missing port number")
			return 1
		}
		host, port = o.source, o.port
	case o.port != "" || o.source != "":
		n.usage()
		return 1
	case len(args) == 1:
		port = args[0]
	case len(args) == 2:
		host, port = args[0], args[1]
	default:
		n.usage()
		return 1
	}
	p, err := n.listenPort(port)
	if err != nil {
		n.inv.Errorf("%s", err)
		return 1
	}
	addr := ""
	switch {
	case host != "":
		addrs, err := n.lookup(host, port)
		if err != nil {
			n.inv.Errorf("%s", err)
			return 1
		}
		addr = addrs[0]
	case o.family == "6":
		addr = "::"
	default:
		addr = "0.0.0.0"
	}
	network := n.network()
	if o.family == "" {
		if a, err := netip.ParseAddr(addr); err == nil && a.Is6() {
			network += "6"
		} else {
			network += "4"
		}
	}
	bind := net.JoinHostPort(addr, strconv.Itoa(p))
	if o.udp {
		return n.serveUDP(network, bind)
	}
	l, err := n.sock.Listen(n.ctx, network, bind)
	if err != nil {
		if n.ctx.Err() == nil {
			n.inv.Errorf("%s", errText(err))
		}
		return 1
	}
	defer l.Close()
	if o.verbose {
		h, p := n.hostPort(l.Addr())
		_, _ = fmt.Fprintf(n.inv.Stderr, "Listening on %s %s\n", h, p)
	}
	return n.accept(l, func(c net.Conn) {
		if o.verbose {
			h, p := n.hostPort(c.RemoteAddr())
			_, _ = fmt.Fprintf(n.inv.Stderr, "Connection received on %s %s\n", h, p)
		}
	})
}

// accept accepts one client of l, or each client in turn with -k, and
// copies data with each. hello writes the line of -v for a client.
func (n *nc) accept(l net.Listener, hello func(net.Conn)) int {
	for {
		c, err := l.Accept()
		if err != nil {
			if n.ctx.Err() == nil {
				n.inv.Errorf("%s", errText(err))
			}
			return 1
		}
		hello(c)
		r := n.pump(c)
		_ = c.Close()
		if r < 0 {
			return r
		}
		if !n.o.keep || n.ctx.Err() != nil {
			return 0
		}
	}
}

// serveUnix listens on the socket of Unix at path. netcat removes the file
// at path first.
func (n *nc) serveUnix(path string) int {
	o := &n.o
	abs := n.inv.Abs(path)
	if fsys, name, err := n.inv.Resolve(abs); err == nil {
		if info, err := n.inv.Lstat(abs); err == nil && !info.IsDir() {
			_ = removeFile(fsys, name)
		}
	}
	if o.udp {
		p, err := n.sock.ListenPacket(n.ctx, "unixgram", abs)
		if err != nil {
			if n.ctx.Err() == nil {
				n.inv.Errorf("%s", errText(err))
			}
			return 1
		}
		defer p.Close()
		if o.verbose {
			_, _ = fmt.Fprintf(n.inv.Stderr, "Bound on %s\n", path)
		}
		return n.pumpPacket(p)
	}
	l, err := n.sock.Listen(n.ctx, "unix", abs)
	if err != nil {
		if n.ctx.Err() == nil {
			n.inv.Errorf("%s", errText(err))
		}
		return 1
	}
	defer l.Close()
	if o.verbose {
		_, _ = fmt.Fprintf(n.inv.Stderr, "Bound on %s\nListening on %s\n", path, path)
	}
	return n.accept(l, func(net.Conn) {
		if o.verbose {
			_, _ = fmt.Fprintf(n.inv.Stderr, "Connection received on %s\n", path)
		}
	})
}

// serveUDP listens for datagrams on bind.
func (n *nc) serveUDP(network, bind string) int {
	p, err := n.sock.ListenPacket(n.ctx, network, bind)
	if err != nil {
		if n.ctx.Err() == nil {
			n.inv.Errorf("%s", errText(err))
		}
		return 1
	}
	defer p.Close()
	if n.o.verbose {
		h, port := n.hostPort(p.LocalAddr())
		_, _ = fmt.Fprintf(n.inv.Stderr, "Bound on %s %s\n", h, port)
	}
	return n.pumpPacket(p)
}

// pumpPacket waits for the first datagram on p, and then copies data with
// its sender. With -k it takes datagrams from every sender, and answers
// the last one.
func (n *nc) pumpPacket(p net.PacketConn) int {
	buf := make([]byte, 64*1024)
	m, from, err := p.ReadFrom(buf)
	if err != nil {
		if n.ctx.Err() == nil {
			n.inv.Errorf("%s", errText(err))
		}
		return 1
	}
	if n.o.verbose {
		if n.o.unixSock {
			_, _ = fmt.Fprintf(n.inv.Stderr, "Connection received on %s\n", from)
		} else {
			h, port := n.hostPort(from)
			_, _ = fmt.Fprintf(n.inv.Stderr, "Connection received on %s %s\n", h, port)
		}
	}
	if _, err := n.inv.Stdout.Write(buf[:m]); err != nil {
		if applet.IsPipe(err) && !n.inv.PipeIgnored {
			return -1
		}
		return 1
	}
	pc := &packetConn{p: p, peer: from, any: n.o.keep}
	if r := n.pump(pc); r < 0 {
		return r
	}
	return 0
}

// packetConn is a socket of datagrams that reads from one peer, or from
// any peer with -k, and writes to the last peer.
type packetConn struct {
	p    net.PacketConn
	peer net.Addr
	any  bool
}

func (c *packetConn) Read(b []byte) (int, error) {
	for {
		m, from, err := c.p.ReadFrom(b)
		if err != nil {
			return 0, err
		}
		if c.any {
			c.peer = from
			return m, nil
		}
		if from != nil && from.String() == c.peer.String() {
			return m, nil
		}
	}
}

func (c *packetConn) Write(b []byte) (int, error) {
	return c.p.WriteTo(b, c.peer)
}

func (c *packetConn) SetReadDeadline(t time.Time) error {
	return c.p.SetReadDeadline(t)
}

func (c *packetConn) Close() error {
	return c.p.Close()
}

// errText returns the text of err as netcat prints it, from the error
// number of the system.
func errText(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return "Connection timed out"
	case errors.Is(err, errors.ErrUnsupported):
		return "Operation not supported"
	}
	return applet.ErrorText(err)
}

// isTimeout reports whether err is the end of a deadline.
func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// isBind reports whether err comes from the bind of a local address.
func isBind(err error) bool {
	var se *os.SyscallError
	return errors.As(err, &se) && se.Syscall == "bind"
}
