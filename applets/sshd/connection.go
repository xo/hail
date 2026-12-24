package sshd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/applets/internal/sshpipe"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

// The bounds of one connection.
const (
	maxListeners = 100
	maxForwards  = 1000
	maxEnv       = 128
	maxEnvBytes  = 64 << 10
)

// connection is one client after its login.
type connection struct {
	s    *server
	conn ssh.Conn
	peer *peer
	set  *settings
	key  *grant

	mu       sync.Mutex
	sessions int
	forwards int
	// closed is true after the client promised to open no more sessions.
	closed    bool
	listeners map[string]net.Listener
	tasks     []*applet.Task
}

// newConnection returns the connection conn of the client p.
func newConnection(s *server, conn ssh.Conn, p *peer, set *settings, g *grant) *connection {
	return &connection{s: s, conn: conn, peer: p, set: set, key: g, listeners: map[string]net.Listener{}}
}

// goTask runs g as a task of the connection.
func (c *connection) goTask(g func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.tasks[:0]
	for _, t := range c.tasks {
		select {
		case <-t.Done():
		default:
			kept = append(kept, t)
		}
	}
	c.tasks = append(kept, applet.Go(g))
}

// run serves the channels and the requests of the client until the
// connection ends, and then waits for its sessions. A program that the
// client left goes on, as with OpenSSH, until its next write fails or the
// server ends.
func (c *connection) run(ctx context.Context, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request) {
	defer c.conn.Close()
	fctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.goTask(func() { c.requests(fctx, reqs) })
	c.goTask(func() { c.keepAlive(fctx) })
	c.goTask(func() {
		// The end of the server ends the connection.
		<-fctx.Done()
		_ = c.conn.Close()
	})
	for nc := range chans {
		switch nc.ChannelType() {
		case "session":
			c.session(ctx, nc)
		case sshpipe.DirectTCP, sshpipe.DirectUnix:
			c.direct(fctx, nc)
		default:
			_ = nc.Reject(ssh.UnknownChannelType, "unknown channel type")
		}
	}
	cancel()
	c.mu.Lock()
	for _, l := range c.listeners {
		_ = l.Close()
	}
	c.mu.Unlock()
	for {
		c.mu.Lock()
		if len(c.tasks) == 0 {
			c.mu.Unlock()
			return
		}
		t := c.tasks[0]
		c.tasks = c.tasks[1:]
		c.mu.Unlock()
		if err := t.Wait(); err != nil {
			c.s.logf(levelError, "a task of the connection ended: %s", err)
		}
	}
}

// keepAlive asks the client for an answer when ClientAliveInterval says so,
// and ends the connection when ClientAliveCountMax answers are missing.
func (c *connection) keepAlive(ctx context.Context) {
	every := c.set.time("clientaliveinterval", 0)
	limit := int32(c.set.number("clientalivecountmax", 3))
	if every <= 0 || limit == 0 {
		return
	}
	var missing atomic.Int32
	for c.s.inv.Sleep(ctx, every) == nil {
		if n := missing.Load(); n > 0 {
			if missing.Add(1) > limit {
				c.s.logf(levelInfo, "Timeout, client not responding from user %s %s port %d", c.peer.user, c.peer.addr, c.peer.port)
				_ = c.conn.Close()
				return
			}
			continue
		}
		missing.Store(1)
		c.goTask(func() {
			if _, _, err := c.conn.SendRequest(sshpipe.KeepAlive, true, nil); err == nil {
				missing.Store(0)
			}
		})
	}
}

// requests answers the requests of the client that no channel carries.
func (c *connection) requests(ctx context.Context, reqs <-chan *ssh.Request) {
	for r := range reqs {
		var ok bool
		var answer []byte
		switch r.Type {
		case sshpipe.ForwardTCP:
			ok, answer = c.listen(ctx, r.Payload)
		case sshpipe.CancelTCP:
			ok = c.cancel(r.Payload)
		case sshpipe.KeepAlive:
			ok = true
		case sshpipe.NoMoreSessions:
			c.mu.Lock()
			c.closed = true
			c.mu.Unlock()
			ok = true
		}
		if r.WantReply {
			_ = r.Reply(ok, answer)
		}
	}
}

// allows reports whether the keyword key of a forwarding lets the client
// forward in the direction way, "local" or "remote".
func (c *connection) allows(key, way string) bool {
	if c.key.noForward || c.set.yes("disableforwarding", false) {
		return false
	}
	switch v := strings.ToLower(c.set.get(key, "yes")); v {
	case "yes", "true", "all":
		return true
	default:
		return v == way
	}
}

// permitted reports whether the keyword of the configuration, and the
// options of the key, let the client use the end e of a forwarding.
func (c *connection) permitted(list []string, own []sshconf.Endpoint, e sshconf.Endpoint, listen bool) bool {
	match := func(w sshconf.Endpoint) bool {
		if w.Port != 0 && w.Port != e.Port {
			return false
		}
		if listen {
			return sshconf.Match(e.Host, w.Host)
		}
		return w.Host == "*" || w.Host == e.Host
	}
	if len(list) > 0 && list[0] != "any" {
		ok := false
		for _, v := range list {
			w, valid := parsePermit(v, listen)
			ok = ok || valid && v != "none" && match(w)
		}
		if !ok {
			return false
		}
	}
	if len(own) == 0 {
		return true
	}
	for _, w := range own {
		if match(w) {
			return true
		}
	}
	return false
}

// takeForward counts a forwarded connection, up to a bound.
func (c *connection) takeForward() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.forwards >= maxForwards {
		return false
	}
	c.forwards++
	return true
}

func (c *connection) dropForward() {
	c.mu.Lock()
	c.forwards--
	c.mu.Unlock()
}

// direct connects a channel of the client to the end that it names.
func (c *connection) direct(ctx context.Context, nc ssh.NewChannel) {
	var e sshconf.Endpoint
	var allowed bool
	if nc.ChannelType() == sshpipe.DirectUnix {
		var m sshpipe.OpenUnix
		if ssh.Unmarshal(nc.ExtraData(), &m) != nil || m.Path == "" {
			_ = nc.Reject(ssh.ConnectionFailed, "bad request")
			return
		}
		e.Path = c.s.fromHome(m.Path)
		allowed = c.allows("allowstreamlocalforwarding", "local")
	} else {
		var m sshpipe.OpenTCP
		if ssh.Unmarshal(nc.ExtraData(), &m) != nil || m.Port == 0 || m.Port > 65535 {
			_ = nc.Reject(ssh.ConnectionFailed, "bad request")
			return
		}
		e.Host, e.Port = m.Host, int(m.Port)
		allowed = c.allows("allowtcpforwarding", "local") && c.permitted(c.set.all["permitopen"], c.key.open, e, false)
	}
	if !allowed {
		c.s.logf(levelInfo, "refused local port forward: %s", e)
		_ = nc.Reject(ssh.Prohibited, "open failed")
		return
	}
	if !c.takeForward() {
		_ = nc.Reject(ssh.ResourceShortage, "too many connections")
		return
	}
	c.goTask(func() {
		defer c.dropForward()
		conn, err := c.s.inv.SocketsOf().Dial(ctx, e.Network(), "", e.Address(), 0)
		if err != nil {
			c.s.logf(levelInfo, "connect_to %s: failed.", e)
			_ = nc.Reject(ssh.ConnectionFailed, applet.ErrorText(err))
			return
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			_ = conn.Close()
			return
		}
		sshpipe.Refuse(reqs)
		sshpipe.Join(conn, ch)
	})
}

// fromHome returns the path p of the client, relative to the home directory.
func (s *server) fromHome(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	return s.me.Home + "/" + p
}

// bindHosts returns the addresses that a forwarding of the client listens
// on. GatewayPorts decides whether other hosts can reach it.
func (c *connection) bindHosts(host string) []string {
	loopback := []string{"127.0.0.1", "::1"}
	every := []string{"0.0.0.0", "::"}
	switch strings.ToLower(c.set.get("gatewayports", "no")) {
	case "yes", "true":
		return every
	case "clientspecified":
		switch {
		case host == "" || host == "*":
			return every
		case strings.EqualFold(host, "localhost"):
			return loopback
		}
		return []string{host}
	}
	if a, err := netip.ParseAddr(host); err == nil && a.IsLoopback() {
		return []string{host}
	}
	return loopback
}

// listen starts a forwarding that the client asks for with -R. The answer
// holds the port when the client gave 0.
func (c *connection) listen(ctx context.Context, payload []byte) (bool, []byte) {
	var m sshpipe.ListenTCP
	if ssh.Unmarshal(payload, &m) != nil || m.Port > 65535 {
		return false, nil
	}
	e := sshconf.Endpoint{Host: m.Host, Port: int(m.Port)}
	if !c.allows("allowtcpforwarding", "remote") || !c.permitted(c.set.all["permitlisten"], c.key.listen, e, true) {
		c.s.logf(levelInfo, "refused remote port forward: listen %s", e)
		return false, nil
	}
	c.mu.Lock()
	n, _ := len(c.listeners), 0
	_, taken := c.listeners[listenKey(m.Host, m.Port, 0)]
	c.mu.Unlock()
	if n+2 > maxListeners || taken && m.Port != 0 {
		return false, nil
	}
	port := m.Port
	var open []net.Listener
	for _, h := range c.bindHosts(m.Host) {
		network := "tcp4"
		if strings.Contains(h, ":") {
			network = "tcp6"
		}
		l, err := c.s.inv.SocketsOf().Listen(ctx, network, net.JoinHostPort(h, strconv.Itoa(int(port))))
		if err != nil {
			if errors.Is(err, syscall.EADDRINUSE) || len(c.bindHosts(m.Host)) == 1 {
				c.s.logf(levelError, "bind [%s]:%d: %s", h, port, applet.ErrorText(err))
			}
			continue
		}
		if port == 0 {
			// The other address gets the same port.
			_, port = sshpipe.Origin(l.Addr())
		}
		open = append(open, l)
	}
	if len(open) == 0 {
		return false, nil
	}
	for i, l := range open {
		c.mu.Lock()
		c.listeners[listenKey(m.Host, port, i)] = l
		c.mu.Unlock()
		c.goTask(func() { c.accept(l, m.Host, port) })
	}
	if m.Port == 0 {
		return true, ssh.Marshal(&sshpipe.ListenedTCP{Port: port})
	}
	return true, nil
}

// listenKey names the listener i of a forwarding.
func listenKey(host string, port uint32, i int) string {
	return host + "\x00" + strconv.FormatUint(uint64(port), 10) + "\x00" + strconv.Itoa(i)
}

// cancel ends a forwarding that listen started.
func (c *connection) cancel(payload []byte) bool {
	var m sshpipe.ListenTCP
	if ssh.Unmarshal(payload, &m) != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	found := false
	for i := range 2 {
		k := listenKey(m.Host, m.Port, i)
		if l, ok := c.listeners[k]; ok {
			_ = l.Close()
			delete(c.listeners, k)
			found = true
		}
	}
	return found
}

// accept opens a channel to the client for each connection to l.
func (c *connection) accept(l net.Listener, host string, port uint32) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		if !c.takeForward() {
			_ = conn.Close()
			continue
		}
		c.goTask(func() {
			defer c.dropForward()
			from, fromPort := sshpipe.Origin(conn.RemoteAddr())
			c.join(conn, sshpipe.ForwardedTCP, ssh.Marshal(&sshpipe.OpenTCP{Host: host, Port: port, OriginHost: from, OriginPort: fromPort}))
		})
	}
}

// join opens a channel of the kind kind to the client, and joins it to conn.
func (c *connection) join(conn net.Conn, kind string, payload []byte) {
	ch, reqs, err := c.conn.OpenChannel(kind, payload)
	if err != nil {
		_ = conn.Close()
		return
	}
	sshpipe.Refuse(reqs)
	sshpipe.Join(conn, ch)
}

// agent starts a socket that leads to the agent of the client, in a new
// folder that only the user can enter. It returns the path of the socket
// and a function that removes it.
func (c *connection) agent(ctx context.Context) (string, func(), error) {
	inv := c.s.inv
	tmp := inv.Env.Get("TMPDIR")
	if !strings.HasPrefix(tmp, "/") {
		tmp = "/tmp"
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	dir := path.Join(tmp, "ssh-"+hex.EncodeToString(b[:]))
	fsys, name, err := inv.Resolve(dir)
	if err != nil {
		return "", nil, err
	}
	// Mkdir fails when the name is there, even as a link.
	if err := vfs.Mkdir(fsys, name, 0o700); err != nil {
		return "", nil, err
	}
	sock := dir + "/agent." + strconv.Itoa(inv.PID())
	remove := func() {
		if fsys, name, err := inv.Resolve(sock); err == nil {
			_ = vfs.Remove(fsys, name)
		}
		_ = vfs.Remove(fsys, name)
	}
	l, err := inv.SocketsOf().Listen(ctx, "unix", sock)
	if err != nil {
		remove()
		return "", nil, err
	}
	c.goTask(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			if !c.takeForward() {
				_ = conn.Close()
				continue
			}
			c.goTask(func() {
				defer c.dropForward()
				c.join(conn, sshpipe.Agent, nil)
			})
		}
	})
	return sock, func() {
		_ = l.Close()
		remove()
	}, nil
}

// output is a stream of a session to the client. It fails like a pipe
// without a reader after the client said that it reads no more.
type output struct {
	w    io.Writer
	gone *atomic.Bool
}

func (o *output) Write(p []byte) (int, error) {
	if o.gone.Load() {
		return 0, syscall.EPIPE
	}
	return o.w.Write(p)
}
