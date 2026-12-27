package sshd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/applets/internal/sshpipe"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

// version is the version that the applet gives a client. It names hail and
// not OpenSSH, because a client turns on the faults that it knows of an
// OpenSSH by that name.
const version = "SSH-2.0-hail"

// server is one run of sshd.
type server struct {
	inv  *applet.Invocation
	file *file
	// base is the configuration without the lines Match.
	base *settings
	me   *account
	keys []ssh.Signer
	log  *logger
	// logCtx lets the log go on while the server ends.
	logCtx context.Context

	listen []listenAddr
	grace  time.Duration

	mu sync.Mutex
	// waiting counts the connections before their login.
	waiting int
	tasks   []*applet.Task
}

// listenAddr is an address that the server listens on.
type listenAddr struct {
	network, address string
}

// newServer returns the server that the configuration f and the flags o
// describe.
func newServer(inv *applet.Invocation, f *file, o *options) (*server, error) {
	me, err := newAccount(inv)
	if err != nil {
		return nil, err
	}
	s := &server{inv: inv, file: f, base: f.settings(nil), me: me, logCtx: context.Background()}
	s.log = &logger{inv: inv, level: levels[strings.ToLower(s.base.get("loglevel", "info"))], facility: 4}
	for i, n := range facilityNames {
		if strings.EqualFold(n, s.base.get("syslogfacility", "auth")) {
			s.log.facility = facilities[i]
		}
	}
	if o.debug > 0 {
		s.log.level = levelDebug
	}
	if o.quiet {
		s.log.level = levelQuiet
	}
	if o.stderr || o.debug > 0 {
		s.log.out = inv.Stderr
	}
	s.grace = s.base.time("logingracetime", 2*time.Minute)
	if o.grace != "" {
		s.grace, _ = sshconf.ParseTime(o.grace)
	}
	if s.listen, err = s.addresses(o); err != nil {
		return nil, err
	}
	return s, nil
}

// logf writes a line to the log.
func (s *server) logf(level int, format string, args ...any) {
	s.log.logf(s.logCtx, level, format, args...)
}

// addresses returns the addresses to listen on, from the flags -p, -4 and
// -6 and the keywords Port, ListenAddress and AddressFamily.
func (s *server) addresses(o *options) ([]listenAddr, error) {
	ports := o.ports
	if ports == nil {
		ports = s.base.all["port"]
	}
	if ports == nil {
		ports = []string{"22"}
	}
	family := o.family
	if family == "" {
		family = map[string]string{"inet": "4", "inet6": "6"}[strings.ToLower(s.base.get("addressfamily", "any"))]
	}
	var out []listenAddr
	add := func(host, port string) error {
		network := "tcp4"
		if strings.Contains(host, ":") {
			network = "tcp6"
		} else if net.ParseIP(host) == nil {
			network = "tcp" + family
		}
		if family != "" && !strings.HasSuffix(network, family) {
			return nil
		}
		if len(out) == maxListen {
			return fmt.Errorf("more than %d addresses to listen on", maxListen)
		}
		out = append(out, listenAddr{network, net.JoinHostPort(host, port)})
		return nil
	}
	hosts := s.base.all["listenaddress"]
	if hosts == nil {
		hosts = []string{"0.0.0.0", "::"}
	}
	for _, h := range hosts {
		host, port, _ := parseListen(h)
		for _, p := range ports {
			if port != 0 && o.ports == nil {
				p = strconv.Itoa(port)
			}
			if err := add(host, p); err != nil {
				return nil, err
			}
			if port != 0 {
				break
			}
		}
	}
	return out, nil
}

// maxListen is the largest number of addresses to listen on.
const maxListen = 64

// errListen is the error of a server that no client can reach.
var errListen = errors.New("cannot bind any address")

// exitSignal is the cause of the end of a server that a signal ends.
type exitSignal syscall.Signal

// Error satisfies the error interface.
func (e exitSignal) Error() string {
	return "ended by signal " + strconv.Itoa(int(e))
}

// result returns the end of sshd after the signal, as in OpenSSH: 0 after
// SIGTERM and 255 after SIGQUIT. The other signals end sshd as they end any
// program.
func (e exitSignal) result() applet.Result {
	switch syscall.Signal(e) {
	case syscall.SIGTERM:
		return applet.Exit(0)
	case applet.SIGQUIT:
		return applet.Exit(statusSignal)
	}
	return applet.Killed(syscall.Signal(e))
}

// watch returns a context that ends when a signal ends the server, so that
// the server ends in order. In the shell no signal arrives here, and the
// shell ends ctx. SIGHUP ends the server too: it does not read its
// configuration again, as sshd of OpenSSH does.
func (s *server) watch(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	// OpenSSH takes the first two also when its parent ignores them.
	sigs := append([]syscall.Signal{syscall.SIGTERM, applet.SIGQUIT}, s.inv.Unignored(applet.SIGINT, applet.SIGHUP)...)
	ch, stop := s.inv.WatchSignals(sigs...)
	task := applet.Go(func() {
		select {
		case <-ctx.Done():
		case sig := <-ch:
			n, _ := sig.(syscall.Signal)
			s.logf(levelInfo, "Received signal %d; terminating.", int(n))
			cancel(exitSignal(n))
		}
	})
	return ctx, func() {
		stop()
		cancel(nil)
		_ = task.Wait()
	}
}

// serve listens and serves each client, until ctx ends. With once, it
// serves one client.
func (s *server) serve(ctx context.Context, once bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var listeners []net.Listener
	closeAll := func() {
		for _, l := range listeners {
			_ = l.Close()
		}
	}
	defer closeAll()
	var last error
	for _, a := range s.listen {
		l, err := s.inv.SocketsOf().Listen(ctx, a.network, a.address)
		host, port, _ := net.SplitHostPort(a.address)
		if err != nil {
			last = err
			if a.address == "[::]:"+port && len(listeners) > 0 {
				// A host without IPv6, or one whose IPv4 socket took both.
				s.logf(levelVerbose, "Bind to port %s on %s failed: %s.", port, host, applet.ErrorText(err))
				continue
			}
			s.logf(levelError, "Bind to port %s on %s failed: %s.", port, host, applet.ErrorText(err))
			continue
		}
		listeners = append(listeners, l)
		if h, p, err := net.SplitHostPort(l.Addr().String()); err == nil {
			host, port = h, p
		}
		s.logf(levelInfo, "Server listening on %s port %s.", host, port)
	}
	if len(listeners) == 0 {
		s.logf(levelFatal, "Cannot bind any address.")
		return errors.Join(errListen, last)
	}
	removePID := s.writePID()
	conns := make(chan net.Conn)
	var accepts []*applet.Task
	for _, l := range listeners {
		accepts = append(accepts, applet.Go(func() {
			for {
				c, err := l.Accept()
				if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
					return
				}
				if err != nil {
					// The process has no descriptor left, for example.
					s.logf(levelError, "accept: %s", applet.ErrorText(err))
					if s.inv.Sleep(ctx, 100*time.Millisecond) != nil {
						return
					}
					continue
				}
				select {
				case conns <- c:
				case <-ctx.Done():
					_ = c.Close()
					return
				}
			}
		}))
	}
	// The end of the server ends the sessions too. Their programs get
	// SIGHUP, whatever ended the server.
	sctx, end := context.WithCancelCause(context.WithoutCancel(ctx))
	var served <-chan struct{}
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-served:
			break loop
		case c := <-conns:
			if once {
				if served != nil {
					_ = c.Close()
					continue
				}
				closeAll()
				done := make(chan struct{})
				served = done
				s.start(func() {
					defer close(done)
					s.admit(sctx, c)
				})
				continue
			}
			s.start(func() { s.admit(sctx, c) })
		}
	}
	end(&applet.SignalCause{Signal: applet.SIGHUP})
	closeAll()
	// The next server can write its own file from here on, so this one does
	// not wait for its sessions first.
	removePID()
	cancel()
	for _, t := range accepts {
		_ = t.Wait()
	}
	s.mu.Lock()
	tasks := s.tasks
	s.tasks = nil
	s.mu.Unlock()
	// A program can leave a child that holds the files of the session. The
	// server does not wait for it without end.
	wctx, ended := context.WithCancel(context.WithoutCancel(ctx))
	applet.Go(func() {
		defer ended()
		for _, t := range tasks {
			_ = t.Wait()
		}
	})
	_ = s.inv.Sleep(wctx, endWait)
	return nil
}

// endWait is how long the end of the server waits for its sessions.
const endWait = 3 * time.Second

// start runs g as a task of the server, and forgets the tasks that ended.
func (s *server) start(g func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.tasks[:0]
	for _, t := range s.tasks {
		select {
		case <-t.Done():
			if err := t.Wait(); err != nil {
				s.logf(levelError, "a connection ended: %s", err)
			}
		default:
			kept = append(kept, t)
		}
	}
	s.tasks = append(kept, applet.Go(g))
}

// writePID writes the ID of the process to PidFile, and returns a function
// that removes the file.
func (s *server) writePID() func() {
	p := s.base.get("pidfile", "/run/sshd.pid")
	if strings.EqualFold(p, "none") || !s.inv.Whole {
		// In the shell, the ID is the one of hail, and a signal to it
		// would end the shell.
		return func() {}
	}
	f, err := s.inv.OpenFile(p, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		s.logf(levelError, "Couldn't create pid file \"%s\": %s", p, applet.ErrorText(err))
		return func() {}
	}
	_, err = fmt.Fprintf(f, "%d\n", s.inv.PID())
	if err = errors.Join(err, f.Close()); err != nil {
		s.logf(levelError, "Couldn't create pid file \"%s\": %s", p, applet.ErrorText(err))
	}
	return func() {
		if fsys, name, err := s.inv.Resolve(p); err == nil {
			_ = vfs.Remove(fsys, name)
		}
	}
}

// drop reports whether the server refuses a new connection while n wait for
// their login, as MaxStartups says.
func (s *server) drop(n int) bool {
	start, rate, full, ok := parseStartups(s.base.get("maxstartups", "10:30:100"))
	switch {
	case !ok || n >= full:
		return true
	case n < start:
		return false
	case rate == 100:
		return true
	}
	p := rate + (100-rate)*(n-start)/(full-start)
	return rand.IntN(100) < p
}

// admit serves the client on c, when the server is not too busy.
func (s *server) admit(ctx context.Context, c net.Conn) {
	defer c.Close()
	p := newPeer(c)
	s.mu.Lock()
	busy := s.drop(s.waiting)
	if !busy {
		s.waiting++
	}
	n := s.waiting
	s.mu.Unlock()
	if busy {
		s.logf(levelInfo, "drop connection #%d from [%s]:%d on [%s]:%d past MaxStartups", n, p.addr, p.port, p.laddr, p.lport)
		_ = c.SetDeadline(s.inv.Now().Add(time.Second))
		_, _ = io.WriteString(c, "Not allowed at this time\r\n")
		return
	}
	var once sync.Once
	done := func() {
		once.Do(func() {
			s.mu.Lock()
			s.waiting--
			s.mu.Unlock()
		})
	}
	defer done()
	s.login(ctx, c, p, done)
}

// newPeer returns what is known of the client on c before its login.
func newPeer(c net.Conn) *peer {
	p := &peer{}
	split := func(a net.Addr) (string, int) {
		host, port := sshpipe.Origin(a)
		if ip := net.ParseIP(host); ip != nil {
			host = ip.String()
		}
		return host, int(port)
	}
	p.addr, p.port = split(c.RemoteAddr())
	p.laddr, p.lport = split(c.LocalAddr())
	return p
}

// maxUserName is the longest name of a user that sshd looks at.
const maxUserName = 256

// login runs the handshake with the client on c, and then its session.
// admitted runs after the login.
func (s *server) login(ctx context.Context, c net.Conn, p *peer, admitted func()) {
	s.logf(levelVerbose, "Connection from %s port %d on %s port %d", p.addr, p.port, p.laddr, p.lport)
	if s.grace > 0 {
		_ = c.SetDeadline(s.inv.Now().Add(s.grace))
	}
	var set *settings
	// known fills p and set for the user that the client names. The client
	// can name another one in its next attempt.
	known := func(user string) {
		if len(user) > maxUserName {
			user = user[:maxUserName]
		}
		if set != nil && user == p.user {
			return
		}
		p.user, p.known, p.groups = user, user == s.me.Name, nil
		if p.known {
			p.groups = s.me.groups
		} else {
			s.logf(levelInfo, "Invalid user %s from %s port %d", user, p.addr, p.port)
		}
		set = s.file.settings(p)
	}
	// The library does not count the first offers of keys that fail, and
	// OpenSSH does. So the callback counts them, and ends the connection.
	failed := 0
	conf := &ssh.ServerConfig{
		ServerVersion: version,
		MaxAuthTries:  max(s.base.number("maxauthtries", 6), 1),
		PublicKeyCallback: func(m ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			known(m.User())
			g, why := s.authorize(p, set, key)
			if g == nil {
				s.logf(levelVerbose, "Failed publickey for %s%s from %s port %d ssh2: %s", invalid(p), p.user, p.addr, p.port, why)
				if failed++; failed >= max(set.number("maxauthtries", 6), 1) {
					s.logf(levelError, "maximum authentication attempts exceeded for %s%s from %s port %d ssh2 [preauth]", invalid(p), p.user, p.addr, p.port)
					_ = c.Close()
				}
				return nil, errDenied
			}
			return &ssh.Permissions{ExtraData: map[any]any{grantKey{}: g}}, nil
		},
		BannerCallback: func(m ssh.ConnMetadata) string {
			known(m.User())
			return s.banner(set)
		},
		PublicKeyAuthAlgorithms: sshconf.Algorithms(sshconf.PublicKeys, s.base.get("pubkeyacceptedalgorithms", "")),
	}
	for key, list := range map[string]*[]string{"ciphers": &conf.Ciphers, "macs": &conf.MACs, "kexalgorithms": &conf.KeyExchanges} {
		if spec := s.base.get(key, ""); spec != "" {
			*list = sshconf.Algorithms(algorithmKeys[key], spec)
		}
	}
	for _, k := range s.hostKeys() {
		conf.AddHostKey(k)
	}
	conn, chans, reqs, err := ssh.NewServerConn(c, conf)
	if err != nil {
		s.explain(p, set != nil, err)
		return
	}
	_ = c.SetDeadline(time.Time{})
	admitted()
	// The library keeps the answers of the callback. So the callback can
	// have seen another user last than the one that logged in, and the
	// lines Match of that other user must not apply.
	known(conn.User())
	g, _ := conn.Permissions.ExtraData[grantKey{}].(*grant)
	if g == nil {
		// No login without the options of its key.
		_ = conn.Close()
		return
	}
	s.logf(levelInfo, "Accepted publickey for %s from %s port %d ssh2", p.user, p.addr, p.port)
	newConnection(s, conn, p, set, g).run(ctx, chans, reqs)
	s.logf(levelInfo, "Disconnected from user %s %s port %d", p.user, p.addr, p.port)
}

// grantKey is the key of the grant in the permissions of a connection.
type grantKey struct{}

// invalid returns the words of the log before the name of a user that
// cannot log in.
func invalid(p *peer) string {
	if p.known {
		return ""
	}
	return "invalid user "
}

// hostKeys returns the keys of the host, with the algorithms of
// HostKeyAlgorithms.
func (s *server) hostKeys() []ssh.Signer {
	spec := s.base.get("hostkeyalgorithms", "")
	if spec == "" {
		return s.keys
	}
	var out []ssh.Signer
	for _, k := range s.keys {
		as, ok := k.(ssh.AlgorithmSigner)
		if !ok {
			continue
		}
		var algs []string
		t := k.PublicKey().Type()
		for _, a := range sshconf.Algorithms(sshconf.HostKeys, spec) {
			if a == t || t == ssh.KeyAlgoRSA && strings.HasPrefix(a, "rsa-sha2-") && !strings.Contains(a, "-cert-") {
				algs = append(algs, a)
			}
		}
		if len(algs) == 0 {
			continue
		}
		if ms, err := ssh.NewSignerWithAlgorithms(as, algs); err == nil {
			out = append(out, ms)
		}
	}
	return out
}

// maxBanner is the largest file of Banner, in bytes.
const maxBanner = 1 << 20

// banner returns the text of the file of Banner.
func (s *server) banner(set *settings) string {
	p := set.get("banner", "none")
	if strings.EqualFold(p, "none") {
		return ""
	}
	data, err := sshconf.ReadFile(s.inv, p, maxBanner)
	if err != nil {
		s.logf(levelError, "Banner: %s", err)
		return ""
	}
	return string(data)
}

// explain writes to the log why the handshake with p ended.
func (s *server) explain(p *peer, named bool, err error) {
	who := ""
	if named {
		who = "authenticating user " + p.user + " "
		if !p.known {
			who = "invalid user " + p.user + " "
		}
	}
	var auth *ssh.ServerAuthError
	var neg *ssh.AlgorithmNegotiationError
	var ne net.Error
	switch {
	case errors.As(err, &neg):
		s.logf(levelInfo, "Unable to negotiate with %s port %d: no matching %s found. Their offer: %s [preauth]",
			p.addr, p.port, neg.What, strings.Join(neg.RequestedAlgorithms, ","))
	case errors.As(err, &ne) && ne.Timeout():
		s.logf(levelInfo, "Timeout before authentication for %s%s port %d", who, p.addr, p.port)
	case errors.As(err, &auth), errors.Is(err, io.EOF):
		s.logf(levelInfo, "Connection closed by %s%s port %d [preauth]", who, p.addr, p.port)
	default:
		s.logf(levelInfo, "Disconnected from %s%s port %d: %s [preauth]", who, p.addr, p.port, err)
	}
}
