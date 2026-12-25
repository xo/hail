package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/applets/internal/sshpipe"
	"golang.org/x/crypto/ssh"
)

// client is one connection to a server.
type client struct {
	inv  *applet.Invocation
	conf *config

	// host is the real name of the server, port its port, and user the
	// user on it. addr is the address of the connection, or "" through a
	// proxy.
	host string
	port int
	user string
	addr string

	conn  ssh.Conn
	chans <-chan ssh.NewChannel
	reqs  <-chan *ssh.Request
	// closers end what the connection stands on, the last first.
	closers []func()

	mu    sync.Mutex
	log   io.Writer
	level int
}

// version is the version that the applet gives a server. It names hail and
// not OpenSSH, because a server turns on the faults that it knows of an
// OpenSSH by that name.
const version = "SSH-2.0-hail"

// maxHops is the longest chain of ProxyJump.
const maxHops = 16

// errReported is an error whose message the client wrote already.
var errReported = errors.New("reported")

// close closes the connection and what it stands on.
func (c *client) close() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
	for _, f := range slices.Backward(c.closers) {
		f()
	}
	c.closers = nil
}

// peer returns the name of the server for a message about the connection.
func (c *client) peer() string {
	if c.addr == "" {
		return "UNKNOWN port 65535"
	}
	return c.addr + " port " + strconv.Itoa(c.port)
}

// connect connects to the server, checks its key and proves the user. It
// writes the message of a failure, and then returns errReported.
func (c *client) connect(ctx context.Context, depth int) error {
	if depth > maxHops {
		c.errorf("the chain of ProxyJump is longer than %d", maxHops)
		return errReported
	}
	sock, err := c.dial(ctx, depth)
	if err != nil {
		if !errors.Is(err, errReported) {
			c.errorf("%s", err)
		}
		return errReported
	}
	c.debugf("Connection established.")
	keys, err := newHostKeys(ctx, c)
	if err != nil {
		_ = sock.Close()
		c.errorf("%s", err)
		return errReported
	}
	timeout := c.conf.time("connecttimeout")
	if timeout > 0 {
		_ = sock.SetDeadline(c.inv.Now().Add(timeout))
	}
	auth := newAuthenticator(ctx, c)
	defer func() { auth.done() }()
	cfg := &ssh.ClientConfig{
		User:              c.user,
		ClientVersion:     version,
		HostKeyAlgorithms: keys.algorithms(),
		HostKeyCallback: func(name string, remote net.Addr, key ssh.PublicKey) error {
			// The time of a question to the user is not the time of the
			// server.
			if timeout > 0 {
				_ = sock.SetDeadline(time.Time{})
			}
			return keys.check(name, remote, key)
		},
		BannerCallback: func(text string) error {
			if c.level >= levelInfo {
				_, _ = io.WriteString(c.inv.Stderr, printable(text))
			}
			return nil
		},
		AuthCallback: auth.next,
	}
	for key, list := range map[string]*[]string{"ciphers": &cfg.Ciphers, "macs": &cfg.MACs, "kexalgorithms": &cfg.KeyExchanges} {
		if spec := c.conf.get(key, ""); spec != "" {
			*list = sshconf.Algorithms(algorithmKeys[key], spec)
		}
	}
	if len(cfg.HostKeyAlgorithms) == 0 {
		_ = sock.Close()
		c.errorf("no host key algorithm of the configuration is supported")
		return errReported
	}
	c.debugf("Authenticating to %s:%d as '%s'", c.host, c.port, c.user)
	c.conn, c.chans, c.reqs, err = ssh.NewClientConn(sock, net.JoinHostPort(c.host, strconv.Itoa(c.port)), cfg)
	if err != nil {
		_ = sock.Close()
		c.explain(err, auth)
		return errReported
	}
	c.debugf("Authenticated to %s using the user '%s'.", c.host, c.user)
	return nil
}

// explain writes the message of the error err of the handshake.
func (c *client) explain(err error, auth *authenticator) {
	var neg *ssh.AlgorithmNegotiationError
	switch {
	case errors.Is(err, errHostKey):
		c.errorf("%s", errHostKey)
	case errors.As(err, &neg):
		what := neg.What
		switch {
		case strings.Contains(what, "cipher"):
			what = "cipher"
		case strings.Contains(what, "MAC"):
			what = "MAC"
		case what == "host key":
			what = "host key type"
		case what == "key exchange":
			what = "key exchange method"
		}
		c.errorf("Unable to negotiate with %s: no matching %s found. Their offer: %s", c.peer(), what, printable(strings.Join(neg.RequestedAlgorithms, ",")))
	case errors.Is(err, errDenied):
		c.errorf("%s@%s: Permission denied (%s).", c.user, c.host, printable(strings.Join(auth.methods, ",")))
	case errors.Is(err, io.EOF), errors.Is(err, net.ErrClosed), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.ErrClosedPipe):
		c.errorf("Connection closed by %s", c.peer())
	case errors.Is(err, syscall.ECONNRESET):
		c.errorf("Connection reset by %s", c.peer())
	case isTimeout(err):
		c.errorf("Connection timed out during banner exchange\nConnection to %s timed out", c.peer())
	default:
		c.errorf("Connection to %s failed: %s", c.peer(), printable(strings.TrimPrefix(err.Error(), "ssh: ")))
	}
}

// isTimeout reports whether err is the end of a time limit.
func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout()
}

// dial opens the stream to the server: through ProxyCommand, through the
// hosts of ProxyJump, or over TCP.
func (c *client) dial(ctx context.Context, depth int) (net.Conn, error) {
	if cmd := c.conf.get("proxycommand", ""); cmd != "" && !strings.EqualFold(cmd, "none") {
		return c.dialCommand(ctx, cmd)
	}
	if jump := c.conf.get("proxyjump", ""); jump != "" && !strings.EqualFold(jump, "none") {
		return c.dialJump(ctx, c.conf.expand(jump, c.conf.tokens(c.host)), depth)
	}
	network, family := "ip", "tcp"
	switch strings.ToLower(c.conf.get("addressfamily", "any")) {
	case "inet":
		network, family = "ip4", "tcp4"
	case "inet6":
		network, family = "ip6", "tcp6"
	}
	addrs, err := c.inv.ResolverOf().Lookup(ctx, network, c.host)
	if err != nil || len(addrs) == 0 {
		c.debugf("resolving %s: %v", c.host, err)
		return nil, fmt.Errorf("ssh: Could not resolve hostname %s: Name or service not known", c.host)
	}
	local := ""
	if b := c.conf.get("bindaddress", ""); b != "" {
		local = net.JoinHostPort(b, "0")
	}
	for try := range max(c.conf.number("connectionattempts", 1), 1) {
		if try > 0 && c.inv.Sleep(ctx, time.Second) != nil {
			break
		}
		for _, a := range addrs {
			c.debugf("Connecting to %s [%s] port %d.", c.host, a, c.port)
			var conn net.Conn
			conn, err = c.inv.SocketsOf().Dial(ctx, family, local, net.JoinHostPort(a, strconv.Itoa(c.port)), c.conf.time("connecttimeout"))
			if err == nil {
				c.addr = a
				return conn, nil
			}
			text := applet.ErrorText(err)
			if isTimeout(err) {
				text = "Connection timed out"
			}
			err = fmt.Errorf("ssh: connect to host %s port %d: %s", c.host, c.port, text) //nolint:errorlint // the text is the message
			if len(addrs) > 1 {
				c.debugf("%s", err)
			}
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	return nil, err
}

// errBadJump is the error of a value of ProxyJump that has no host.
var errBadJump = errors.New("Invalid ProxyJump") //nolint:staticcheck // the text of OpenSSH

// parseJump reads the hosts of -J, "[user@]host[:port]" with commas between
// them. The first is the one to connect to first. A value of the command
// line cannot have a user that a shell reads in another way.
func parseJump(s string) ([][2]string, error) {
	var hops [][2]string
	for h := range strings.SplitSeq(s, ",") {
		var dest, port string
		var ok bool
		if strings.HasPrefix(h, "ssh://") {
			dest, port, ok = splitDestination(h)
		} else if dest, port, ok = splitPort(h); strings.Contains(dest, "/") {
			ok = false
		}
		if !ok {
			return nil, errBadJump
		}
		user, host := "", dest
		if i := strings.LastIndexByte(dest, '@'); i >= 0 {
			user, host = dest[:i], dest[i+1:]
		}
		if !validHost(host) {
			return nil, fmt.Errorf("parse_jump: invalid hostname %q", host)
		}
		if !validUser(user) {
			return nil, fmt.Errorf("parse_jump: invalid username %q", user)
		}
		hops = append(hops, [2]string{dest, port})
	}
	if len(hops) > maxHops {
		return nil, fmt.Errorf("more than %d hosts", maxHops)
	}
	return hops, nil
}

// dialJump connects to the last host of jump, through the others, and opens
// the stream to the server from there. Each host has a configuration of its
// own from the same files, and the flags of the command line do not apply
// to it.
func (c *client) dialJump(ctx context.Context, jump string, depth int) (net.Conn, error) {
	hops, err := parseJump(jump)
	if err != nil {
		return nil, err
	}
	last := hops[len(hops)-1]
	user, host := "", last[0]
	if i := strings.LastIndexByte(host, '@'); i >= 0 {
		user, host = host[:i], host[i+1:]
	}
	conf, err := newConfig(c.inv, host)
	if err != nil {
		return nil, err
	}
	if user != "" {
		conf.setUser(user)
	}
	if last[1] != "" {
		conf.set("port", last[1])
	}
	if i := strings.LastIndexByte(jump, ','); i >= 0 {
		conf.set("proxyjump", jump[:i])
	}
	if err := conf.readFiles(ctx, c.conf.path); err != nil {
		return nil, err
	}
	j, err := newClient(c.inv, conf)
	if err != nil {
		return nil, err
	}
	j.log, j.level = c.log, c.level
	if strings.EqualFold(j.host, c.host) && j.port == c.port && len(hops) == 1 && conf.get("proxyjump", "") != "" {
		return nil, fmt.Errorf("jumphost loop via %s", c.host)
	}
	if err := j.connect(ctx, depth+1); err != nil {
		j.close()
		return nil, err
	}
	c.closers = append(c.closers, j.close)
	drain := j.drain()
	c.closers = append(c.closers, func() {
		_ = j.conn.Close()
		_ = drain.Wait()
	})
	ch, err := j.open(sshconf.Endpoint{Host: c.host, Port: c.port}, nil)
	if err != nil {
		return nil, fmt.Errorf("%s\nstdio forwarding failed", openText(err)) //nolint:errorlint // the text is the message
	}
	return &stream{ReadWriteCloser: ch}, nil
}

// drain answers the requests and refuses the channels of a server that a
// connection only passes through.
func (c *client) drain() *applet.Task {
	reqs := sshpipe.Refuse(c.reqs)
	return applet.Go(func() {
		for nc := range c.chans {
			_ = nc.Reject(ssh.Prohibited, "no channel is expected")
		}
		_ = reqs.Wait()
	})
}

// open opens a channel to the endpoint e from the server. from is the
// address of the client of a forwarding, or nil.
func (c *client) open(e sshconf.Endpoint, from net.Addr) (ssh.Channel, error) {
	var ch ssh.Channel
	var reqs <-chan *ssh.Request
	var err error
	if e.Path != "" {
		ch, reqs, err = c.conn.OpenChannel(sshpipe.DirectUnix, ssh.Marshal(&sshpipe.OpenUnix{Path: e.Path}))
	} else {
		host, port := sshpipe.Origin(from)
		ch, reqs, err = c.conn.OpenChannel(sshpipe.DirectTCP, ssh.Marshal(&sshpipe.OpenTCP{
			Host: e.Host, Port: uint32(e.Port), OriginHost: host, OriginPort: port,
		}))
	}
	if err != nil {
		return nil, err
	}
	sshpipe.Refuse(reqs)
	return ch, nil
}

// openText returns the message of a channel that did not open.
func openText(err error) string {
	var oe *ssh.OpenChannelError
	if errors.As(err, &oe) {
		return fmt.Sprintf("channel 0: open failed: %s: %s", oe.Reason, printable(oe.Message))
	}
	return "channel 0: open failed: " + err.Error()
}

// stream is a connection over something other than a socket. It has no
// addresses and no deadlines.
type stream struct {
	io.ReadWriteCloser
}

// noAddr is the address of a stream.
type noAddr struct{}

func (noAddr) Network() string { return "proxy" }
func (noAddr) String() string  { return "0.0.0.0:0" }

func (*stream) LocalAddr() net.Addr              { return noAddr{} }
func (*stream) RemoteAddr() net.Addr             { return noAddr{} }
func (*stream) SetDeadline(time.Time) error      { return nil }
func (*stream) SetReadDeadline(time.Time) error  { return nil }
func (*stream) SetWriteDeadline(time.Time) error { return nil }

// command is the stream of ProxyCommand: the standard input and output of
// the program.
type command struct {
	io.Reader
	io.WriteCloser
	stop func()
}

// Close closes both pipes, and ends the program when it goes on.
func (p *command) Close() error {
	err := p.WriteCloser.Close()
	p.stop()
	return err
}

// dialCommand starts the program of ProxyCommand with the shell of the
// user, as OpenSSH does. The host and the user in it have no character that
// a shell reads in another way (validHost, validUser).
func (c *client) dialCommand(ctx context.Context, text string) (net.Conn, error) {
	if c.inv.Runner == nil {
		return nil, fmt.Errorf("ProxyCommand: %w", errors.ErrUnsupported)
	}
	text = c.conf.expand(text, c.conf.tokens(c.host))
	c.debugf("Executing proxy command: exec %s", text)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	pctx, cancel := context.WithCancelCause(ctx)
	child := *c.inv
	child.Stdin, child.Stdout = inR, outW
	task := applet.Go(func() {
		_, err := c.inv.Runner.Run(pctx, &child, []string{shellOf(c.inv), "-c", "exec " + text})
		if err != nil {
			c.errorf("%s: %s", shellOf(c.inv), applet.ErrorText(err))
		}
		_ = inR.Close()
		_ = outW.Close()
	})
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = outR.Close()
			cancel(&applet.SignalCause{Signal: applet.SIGHUP})
		})
	}
	c.closers = append(c.closers, func() {
		stop()
		_ = task.Wait()
	})
	return &stream{ReadWriteCloser: &command{Reader: outR, WriteCloser: inW, stop: stop}}, nil
}
