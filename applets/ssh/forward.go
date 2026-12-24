package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/applets/internal/sshpipe"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

// forwarder runs the forwardings of a connection.
type forwarder struct {
	c   *client
	ctx context.Context

	mu        sync.Mutex
	listeners []net.Listener
	// remote holds the forwardings that the server accepted, by the
	// address and the port that a channel of the server names.
	remote map[string]sshconf.Forward
	tasks  []*applet.Task
	// open counts the connections that are open, and idle wakes finish
	// when none is left.
	open int
	idle *sync.Cond
}

// newForwarder returns the forwarder of c, and starts to answer the
// channels and the requests of the server.
func newForwarder(ctx context.Context, c *client) *forwarder {
	f := &forwarder{c: c, ctx: ctx, remote: map[string]sshconf.Forward{}}
	f.idle = sync.NewCond(&f.mu)
	reqs := c.reqs
	f.tasks = append(f.tasks,
		applet.Go(func() { ssh.DiscardRequests(reqs) }),
		applet.Go(f.accept),
	)
	return f
}

// wait closes every listener and waits for every task. The connection is
// closed before.
func (f *forwarder) wait() {
	f.mu.Lock()
	for _, l := range f.listeners {
		_ = l.Close()
	}
	f.listeners = nil
	f.mu.Unlock()
	for {
		f.mu.Lock()
		if len(f.tasks) == 0 {
			f.mu.Unlock()
			return
		}
		t := f.tasks[0]
		f.tasks = f.tasks[1:]
		f.mu.Unlock()
		_ = t.Wait()
	}
}

// finish waits until no forwarded connection is open.
func (f *forwarder) finish() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for f.open > 0 {
		f.idle.Wait()
	}
}

// goConn runs g for one forwarded connection.
func (f *forwarder) goConn(g func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open++
	// Tasks that ended leave the list, so that it does not grow.
	kept := f.tasks[:0]
	for _, t := range f.tasks {
		select {
		case <-t.Done():
		default:
			kept = append(kept, t)
		}
	}
	f.tasks = append(kept, applet.Go(func() {
		defer func() {
			f.mu.Lock()
			f.open--
			f.mu.Unlock()
			f.idle.Broadcast()
		}()
		g()
	}))
}

// start starts every forwarding of the configuration. It returns false when
// one failed and ExitOnForwardFailure asks for the end.
func (f *forwarder) start() bool {
	strict := f.c.conf.yes("exitonforwardfailure", false)
	failed := false
	for _, fw := range f.c.conf.local {
		failed = !f.listen(fw) || failed
	}
	if failed {
		f.c.errorf("Could not request local forwarding.")
		if strict {
			return false
		}
	}
	for _, fw := range f.c.conf.remote {
		if err := f.request(fw); err != nil {
			what := "Warning"
			if strict {
				what = "Error"
			}
			if fw.Listen.Path != "" {
				f.c.errorf("%s: remote port forwarding failed for listen path %s", what, fw.Listen.Path)
			} else {
				f.c.errorf("%s: remote port forwarding failed for listen port %d", what, fw.Listen.Port)
			}
			if strict {
				return false
			}
		}
	}
	return true
}

// bindAddresses returns the addresses that a forwarding of -L or -D listens
// on. Without an address it listens only on the loopback addresses, unless
// GatewayPorts is on.
func bindAddresses(fw sshconf.Forward, gateway bool) []string {
	switch h := fw.Listen.Host; {
	case !fw.HasBind && !gateway, strings.EqualFold(h, "localhost"):
		return []string{"127.0.0.1", "::1"}
	case h == "" || h == "*":
		return []string{"0.0.0.0", "::"}
	default:
		return []string{h}
	}
}

// listen starts a forwarding of -L or -D.
func (f *forwarder) listen(fw sshconf.Forward) bool {
	sock := f.c.inv.SocketsOf()
	if p := fw.Listen.Path; p != "" {
		p = f.c.inv.Abs(p)
		if f.c.conf.yes("streamlocalbindunlink", false) {
			if fsys, name, err := f.c.inv.Resolve(p); err == nil {
				_ = vfs.Remove(fsys, name)
			}
		}
		l, err := sock.Listen(f.ctx, "unix", p)
		if err != nil {
			f.c.errorf("unix_listener: cannot bind to path %s: %s", p, applet.ErrorText(err))
			return false
		}
		f.serve(l, fw)
		return true
	}
	ok := false
	var last error
	addrs := bindAddresses(fw, f.c.conf.yes("gatewayports", false))
	for _, a := range addrs {
		network := "tcp"
		if ip, err := netip.ParseAddr(a); err == nil {
			network = "tcp4"
			if ip.Is6() {
				network = "tcp6"
			}
		}
		l, err := sock.Listen(f.ctx, network, net.JoinHostPort(a, strconv.Itoa(fw.Listen.Port)))
		if err != nil {
			last = err
			if isInUse(err) || len(addrs) == 1 {
				f.c.errorf("bind [%s]:%d: %s", a, fw.Listen.Port, applet.ErrorText(err))
			}
			continue
		}
		ok = true
		f.c.debugf("Local forwarding listening on %s port %d.", a, fw.Listen.Port)
		f.serve(l, fw)
	}
	if !ok {
		f.c.debugf("listen: %v", last)
		f.c.errorf("channel_setup_fwd_listener_tcpip: cannot listen to port: %d", fw.Listen.Port)
	}
	return ok
}

// serve accepts the clients of l, and joins each one to a channel.
func (f *forwarder) serve(l net.Listener, fw sshconf.Forward) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listeners = append(f.listeners, l)
	f.tasks = append(f.tasks, applet.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			f.goConn(func() {
				defer conn.Close()
				to := fw.Connect
				reply := func(bool) error { return nil }
				if fw.Dynamic {
					var err error
					if to, reply, err = socks(conn); err != nil {
						f.c.debugf("dynamic forwarding: %s", err)
						return
					}
				}
				ch, err := f.c.open(to, conn.RemoteAddr())
				if err != nil {
					f.c.errorf("%s", openText(err))
					_ = reply(false)
					return
				}
				if reply(true) != nil {
					_ = ch.Close()
					return
				}
				sshpipe.Join(conn, ch)
			})
		}
	}))
}

// remoteKey names a forwarding of -R in the map of the forwarder.
func remoteKey(host string, port int) string {
	return host + "\x00" + strconv.Itoa(port)
}

// request asks the server for a forwarding of -R.
func (f *forwarder) request(fw sshconf.Forward) error {
	if p := fw.Listen.Path; p != "" {
		ok, _, err := f.c.conn.SendRequest(sshpipe.ForwardUnix, true, ssh.Marshal(&sshpipe.ListenUnix{Path: p}))
		if err != nil || !ok {
			return errors.Join(err, errRefused)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.remote[remoteKey(p, -1)] = fw
		return nil
	}
	host := fw.Listen.Host
	switch {
	case !fw.HasBind:
		host = "localhost"
	case host == "*":
		host = ""
	}
	// The lock holds back a channel of the server until the map has its
	// forwarding.
	f.mu.Lock()
	defer f.mu.Unlock()
	ok, data, err := f.c.conn.SendRequest(sshpipe.ForwardTCP, true, ssh.Marshal(&sshpipe.ListenTCP{Host: host, Port: uint32(fw.Listen.Port)}))
	if err != nil || !ok {
		return errors.Join(err, errRefused)
	}
	port := fw.Listen.Port
	if port == 0 {
		var m sshpipe.ListenedTCP
		if err := ssh.Unmarshal(data, &m); err != nil || m.Port == 0 || m.Port > 65535 {
			return errors.Join(err, errRefused)
		}
		port = int(m.Port)
		to := "SOCKS"
		if !fw.Dynamic {
			to = fw.Connect.String()
		}
		f.c.warnf("Allocated port %d for remote forward to %s", port, to)
	}
	f.remote[remoteKey(host, port)] = fw
	return nil
}

// errRefused is the error of a forwarding that the server refused.
var errRefused = errors.New("the server refused the forwarding")

// accept answers the channels that the server opens. It takes only a
// channel of a forwarding that the client asked for, so that a server
// cannot reach the network of the client.
func (f *forwarder) accept() {
	for nc := range f.c.chans {
		var fw sshconf.Forward
		found := false
		switch nc.ChannelType() {
		case sshpipe.ForwardedTCP:
			var m sshpipe.OpenTCP
			if ssh.Unmarshal(nc.ExtraData(), &m) == nil {
				f.mu.Lock()
				fw, found = f.remote[remoteKey(m.Host, int(m.Port))]
				f.mu.Unlock()
			}
		case sshpipe.ForwardedUnix:
			var m sshpipe.OpenedUnix
			if ssh.Unmarshal(nc.ExtraData(), &m) == nil {
				f.mu.Lock()
				fw, found = f.remote[remoteKey(m.Path, -1)]
				f.mu.Unlock()
			}
		case sshpipe.Agent:
			f.agent(nc)
			continue
		default:
			_ = nc.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		if !found {
			_ = nc.Reject(ssh.Prohibited, "no forwarding was asked for")
			continue
		}
		f.goConn(func() { f.connect(nc, fw) })
	}
}

// connect joins the channel nc of the server to the end of fw.
func (f *forwarder) connect(nc ssh.NewChannel, fw sshconf.Forward) {
	to := fw.Connect
	if !fw.Dynamic {
		conn, err := f.c.inv.SocketsOf().Dial(f.ctx, to.Network(), "", to.Address(), 0)
		if err != nil {
			f.c.debugf("connect to %s: %s", to, applet.ErrorText(err))
			_ = nc.Reject(ssh.ConnectionFailed, "Connection refused")
			return
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			_ = conn.Close()
			return
		}
		sshpipe.Refuse(reqs)
		sshpipe.Join(conn, ch)
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	sshpipe.Refuse(reqs)
	defer ch.Close()
	to, reply, err := socks(ch)
	if err != nil {
		f.c.debugf("remote dynamic forwarding: %s", err)
		return
	}
	if !f.permitted(to) {
		f.c.warnf("the server asked for %s, which PermitRemoteOpen refuses", to)
		_ = reply(false)
		return
	}
	conn, err := f.c.inv.SocketsOf().Dial(f.ctx, to.Network(), "", to.Address(), 0)
	if err != nil {
		_ = reply(false)
		return
	}
	if reply(true) != nil {
		_ = conn.Close()
		return
	}
	sshpipe.Join(conn, ch)
}

// permitted reports whether PermitRemoteOpen lets the server connect to e.
func (f *forwarder) permitted(e sshconf.Endpoint) bool {
	list := f.c.conf.all["permitremoteopen"]
	if len(list) == 0 || strings.EqualFold(list[0], "any") {
		return true
	}
	for _, p := range list {
		w, ok := sshconf.ParseHostPort(p, true)
		if ok && (w.Host == "*" || strings.EqualFold(w.Host, e.Host)) && (w.Port == 0 || w.Port == e.Port) {
			return true
		}
	}
	return false
}

// agent joins a channel of the server to the agent of the user, when -A or
// ForwardAgent allows it.
func (f *forwarder) agent(nc ssh.NewChannel) {
	v := f.c.conf.get("forwardagent", "no")
	if strings.EqualFold(v, "no") || strings.EqualFold(v, "false") {
		_ = nc.Reject(ssh.Prohibited, "the agent is not forwarded")
		return
	}
	if strings.EqualFold(v, "yes") || strings.EqualFold(v, "true") {
		v = ""
	}
	p := f.c.agentSocket(v)
	f.goConn(func() {
		if p == "" {
			_ = nc.Reject(ssh.ConnectionFailed, "no agent")
			return
		}
		conn, err := f.c.inv.SocketsOf().Dial(f.ctx, "unix", "", f.c.inv.Abs(p), 0)
		if err != nil {
			_ = nc.Reject(ssh.ConnectionFailed, "no agent")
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

// The bytes of SOCKS.
const (
	socks4     = 4
	socks5     = 5
	cmdConnect = 1
	addrIPv4   = 1
	addrName   = 3
	addrIPv6   = 4
	maxName    = 255
)

// errSocks is the error of a client that does not speak SOCKS, or that asks
// for something other than a connection.
var errSocks = errors.New("the request of SOCKS is not supported")

// socks reads the request of a client of SOCKS 4, 4A or 5 from rw. It
// returns the end to connect to, and a function that answers the client.
func socks(rw io.ReadWriter) (sshconf.Endpoint, func(ok bool) error, error) {
	var head [2]byte
	if _, err := io.ReadFull(rw, head[:]); err != nil {
		return sshconf.Endpoint{}, nil, err
	}
	switch head[0] {
	case socks4:
		return readSocks4(rw, head[1])
	case socks5:
		return readSocks5(rw, head[1])
	}
	return sshconf.Endpoint{}, nil, fmt.Errorf("version %d: %w", head[0], errSocks)
}

// readName reads a string that a zero byte ends.
func readName(r io.Reader) (string, error) {
	var name []byte
	var b [1]byte
	for {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return "", err
		}
		if b[0] == 0 {
			return string(name), nil
		}
		if len(name) == maxName {
			return "", fmt.Errorf("a name is too long: %w", errSocks)
		}
		name = append(name, b[0])
	}
}

// readSocks4 reads the rest of a request of SOCKS 4 or 4A.
func readSocks4(rw io.ReadWriter, cmd byte) (sshconf.Endpoint, func(bool) error, error) {
	var e sshconf.Endpoint
	var b [6]byte
	if _, err := io.ReadFull(rw, b[:]); err != nil {
		return e, nil, err
	}
	if _, err := readName(rw); err != nil {
		return e, nil, err
	}
	e.Port = int(b[0])<<8 | int(b[1])
	e.Host = netip.AddrFrom4([4]byte(b[2:6])).String()
	if b[2] == 0 && b[3] == 0 && b[4] == 0 && b[5] != 0 {
		name, err := readName(rw)
		if err != nil {
			return e, nil, err
		}
		e.Host = name
	}
	reply := func(ok bool) error {
		code := byte(0x5b)
		if ok {
			code = 0x5a
		}
		_, err := rw.Write([]byte{0, code, 0, 0, 0, 0, 0, 0})
		return err
	}
	if cmd != cmdConnect || e.Port == 0 || e.Host == "" {
		_ = reply(false)
		return e, nil, errSocks
	}
	return e, reply, nil
}

// readSocks5 reads the rest of a request of SOCKS 5. n is the number of the
// methods of authentication that follow. Only "none" is supported.
func readSocks5(rw io.ReadWriter, n byte) (sshconf.Endpoint, func(bool) error, error) {
	var e sshconf.Endpoint
	methods := make([]byte, n)
	if _, err := io.ReadFull(rw, methods); err != nil {
		return e, nil, err
	}
	if !strings.Contains(string(methods), "\x00") {
		_, _ = rw.Write([]byte{socks5, 0xff})
		return e, nil, fmt.Errorf("no method of authentication: %w", errSocks)
	}
	if _, err := rw.Write([]byte{socks5, 0}); err != nil {
		return e, nil, err
	}
	reply := func(ok bool) error {
		code := byte(5)
		if ok {
			code = 0
		}
		_, err := rw.Write([]byte{socks5, code, 0, addrIPv4, 0, 0, 0, 0, 0, 0})
		return err
	}
	var h [4]byte
	if _, err := io.ReadFull(rw, h[:]); err != nil {
		return e, nil, err
	}
	size := 0
	switch h[3] {
	case addrIPv4:
		size = 4
	case addrIPv6:
		size = 16
	case addrName:
		var l [1]byte
		if _, err := io.ReadFull(rw, l[:]); err != nil {
			return e, nil, err
		}
		size = int(l[0])
	}
	if h[0] != socks5 || size == 0 {
		_ = reply(false)
		return e, nil, errSocks
	}
	buf := make([]byte, size+2)
	if _, err := io.ReadFull(rw, buf); err != nil {
		return e, nil, err
	}
	e.Port = int(buf[size])<<8 | int(buf[size+1])
	if h[3] == addrName {
		e.Host = string(buf[:size])
	} else if a, ok := netip.AddrFromSlice(buf[:size]); ok {
		e.Host = a.String()
	}
	if h[1] != cmdConnect || e.Port == 0 {
		_ = reply(false)
		return e, nil, errSocks
	}
	return e, reply, nil
}
