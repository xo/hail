//go:build tinygo && linux && !wasip2

package applet

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// systemSockets is the part Sockets under TinyGo on Linux. The package net
// of TinyGo has no sockets of Unix, binds no local address, and has no
// CloseWrite, so this part makes the system calls itself. It asks the
// package net of TinyGo only for the addresses of a name, which it finds in
// /etc/hosts or asks of DNS, one address for each name.
type systemSockets struct{}

func (systemSockets) Lookup(ctx context.Context, network, host string) ([]string, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []string{a.Unmap().String()}, nil
	}
	addrs, err := net.LookupHost(host)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range addrs {
		a, err := netip.ParseAddr(s)
		if err != nil {
			continue
		}
		a = a.Unmap()
		if (network == "ip4" && !a.Is4()) || (network == "ip6" && !a.Is6()) {
			continue
		}
		out = append(out, a.String())
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

// family returns the family and the kind of socket of network, and
// whether it is a network of IP.
func family(network string) (fam, kind int, ip bool, err error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
		return unix.AF_INET, unix.SOCK_STREAM, true, nil
	case "udp", "udp4", "udp6":
		return unix.AF_INET, unix.SOCK_DGRAM, true, nil
	case "unix":
		return unix.AF_UNIX, unix.SOCK_STREAM, false, nil
	case "unixgram":
		return unix.AF_UNIX, unix.SOCK_DGRAM, false, nil
	}
	return 0, 0, false, net.UnknownNetworkError(network)
}

// sockaddr returns the address address on network as a Sockaddr, and its
// family. The host of an address of IP must be a number, or a name that
// Lookup finds. An empty host is the address of every interface.
func (s systemSockets) sockaddr(ctx context.Context, network, address string) (unix.Sockaddr, int, error) {
	if strings.HasPrefix(network, "unix") {
		return &unix.SockaddrUnix{Name: address}, unix.AF_UNIX, nil
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, 0, err
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, 0, &net.AddrError{Err: "invalid port", Addr: address}
	}
	var a netip.Addr
	switch {
	case host == "" && strings.HasSuffix(network, "6"):
		a = netip.IPv6Unspecified()
	case host == "":
		a = netip.IPv4Unspecified()
	default:
		fam := "ip"
		if strings.HasSuffix(network, "4") || strings.HasSuffix(network, "6") {
			fam = "ip" + network[len(network)-1:]
		}
		addrs, err := s.Lookup(ctx, fam, host)
		if err != nil {
			return nil, 0, err
		}
		a, err = netip.ParseAddr(addrs[0])
		if err != nil {
			return nil, 0, err
		}
	}
	if a.Is4() {
		return &unix.SockaddrInet4{Port: int(p), Addr: a.As4()}, unix.AF_INET, nil
	}
	return &unix.SockaddrInet6{Port: int(p), Addr: a.As16()}, unix.AF_INET6, nil
}

// open makes a socket of the kind of network for the family fam.
func open(network string, fam int) (int, error) {
	_, kind, ip, err := family(network)
	if err != nil {
		return -1, err
	}
	fd, err := unix.Socket(fam, kind|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, os.NewSyscallError("socket", err)
	}
	if ip && kind == unix.SOCK_STREAM {
		_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
	}
	return fd, nil
}

func (s systemSockets) Dial(ctx context.Context, network, local, address string, timeout time.Duration) (net.Conn, error) {
	ra, fam, err := s.sockaddr(ctx, network, address)
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: network, Err: err}
	}
	fd, err := open(network, fam)
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: network, Err: err}
	}
	fail := func(op string, err error) (net.Conn, error) {
		unix.Close(fd)
		return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError(op, err)}
	}
	if local != "" {
		la, _, err := s.sockaddr(ctx, network, local)
		if err != nil {
			unix.Close(fd)
			return nil, &net.OpError{Op: "dial", Net: network, Err: err}
		}
		if err := unix.Bind(fd, la); err != nil {
			return fail("bind", err)
		}
	}
	cctx, cancel := ctx, context.CancelFunc(func() {})
	if timeout > 0 {
		cctx, cancel = context.WithTimeout(ctx, timeout)
	}
	err = connect(cctx, fd, ra)
	cancel()
	if err != nil {
		return fail("connect", err)
	}
	return newFDConn(ctx, fd, network), nil
}

// connect connects fd to sa, and waits at most until ctx ends.
func connect(ctx context.Context, fd int, sa unix.Sockaddr) error {
	if err := unix.SetNonblock(fd, true); err != nil {
		return err
	}
	err := unix.Connect(fd, sa)
	if err == unix.EINPROGRESS {
		err = waitFD(ctx, fd, unix.POLLOUT)
		if err == nil {
			var soerr int
			soerr, err = unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
			if err == nil && soerr != 0 {
				err = unix.Errno(soerr)
			}
		}
	}
	if err != nil {
		return err
	}
	return unix.SetNonblock(fd, false)
}

// waitFD waits until fd is ready for the events events, or until ctx ends.
// It polls in slices of 100 milliseconds, so that it sees the end of ctx.
func waitFD(ctx context.Context, fd int, events int16) error {
	for {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return unix.ETIMEDOUT
			}
			return err
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: events}}
		n, err := unix.Poll(fds, 100)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
	}
}

func (s systemSockets) Listen(ctx context.Context, network, address string) (net.Listener, error) {
	fd, err := s.bound(ctx, network, address)
	if err != nil {
		return nil, err
	}
	if err := unix.Listen(fd, 128); err != nil {
		unix.Close(fd)
		return nil, &net.OpError{Op: "listen", Net: network, Err: os.NewSyscallError("listen", err)}
	}
	l := &fdListener{fdSock: newFDSock(ctx, fd, network), ctx: ctx}
	return l, nil
}

func (s systemSockets) ListenPacket(ctx context.Context, network, address string) (net.PacketConn, error) {
	fd, err := s.bound(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return &fdPacket{fdConn: fdConn{fdSock: newFDSock(ctx, fd, network)}}, nil
}

// bound returns a socket of network bound to address.
func (s systemSockets) bound(ctx context.Context, network, address string) (int, error) {
	sa, fam, err := s.sockaddr(ctx, network, address)
	if err != nil {
		return -1, &net.OpError{Op: "listen", Net: network, Err: err}
	}
	fd, err := open(network, fam)
	if err != nil {
		return -1, &net.OpError{Op: "listen", Net: network, Err: err}
	}
	if err := unix.Bind(fd, sa); err != nil {
		unix.Close(fd)
		return -1, &net.OpError{Op: "listen", Net: network, Err: os.NewSyscallError("bind", err)}
	}
	return fd, nil
}

// fdSock is an open socket. When the context of its call ends, it shuts the
// socket down, which ends a read or an accept that waits in another thread.
//
// Each call of the system on fd runs between acquire and release. Close
// closes the descriptor when the last of these calls ends, as the package
// net of Go does. If Close closed it at once, the next socket could get the
// same number, and a thread that still read the old socket would take the
// bytes of the new one.
type fdSock struct {
	fd      int
	network string
	stop    func() bool

	mu sync.Mutex
	// refs counts the calls that use fd. closed is true after Close.
	refs   int
	closed bool
	// halted is true once the socket is shut down, after which a read
	// that gives no bytes means that the socket closed.
	halted atomic.Bool
}

func newFDSock(ctx context.Context, fd int, network string) *fdSock {
	s := &fdSock{fd: fd, network: network}
	s.stop = context.AfterFunc(ctx, s.halt)
	return s
}

// acquire keeps fd open until release. It fails with net.ErrClosed after
// Close.
func (s *fdSock) acquire() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	s.refs++
	return nil
}

// release ends a call that acquire began, and closes fd when it was the
// last call after Close.
func (s *fdSock) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs--; s.refs == 0 && s.closed {
		_ = unix.Close(s.fd)
	}
}

// halt shuts the socket down. On Linux this wakes a read, a receive or an
// accept that waits in another thread, which a close of the descriptor
// does not. A socket of datagrams that is not connected gives ENOTCONN,
// and is still woken.
func (s *fdSock) halt() {
	if s.acquire() != nil {
		return
	}
	defer s.release()
	s.shutdown()
}

// shutdown does the work of halt for a caller that holds fd.
func (s *fdSock) shutdown() {
	s.halted.Store(true)
	_ = unix.Shutdown(s.fd, unix.SHUT_RDWR)
}

// closedErr returns net.ErrClosed when the socket was shut down, and err
// otherwise.
func (s *fdSock) closedErr(err error) error {
	if s.halted.Load() {
		return net.ErrClosed
	}
	return err
}

// Close shuts the socket down, which ends the calls that wait, and gives
// the descriptor back.
func (s *fdSock) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return net.ErrClosed
	}
	s.closed = true
	s.refs++
	s.mu.Unlock()
	defer s.release()
	s.stop()
	s.shutdown()
	return nil
}

func (s *fdSock) LocalAddr() net.Addr {
	if err := s.acquire(); err != nil {
		return nil
	}
	defer s.release()
	sa, err := unix.Getsockname(s.fd)
	if err != nil {
		return nil
	}
	return toAddr(s.network, sa)
}

// setTimeout sets the option opt, SO_RCVTIMEO or SO_SNDTIMEO, for the
// deadline t. The zero time means no deadline.
func (s *fdSock) setTimeout(opt int, t time.Time) error {
	if err := s.acquire(); err != nil {
		return err
	}
	defer s.release()
	var tv unix.Timeval
	if !t.IsZero() {
		d := time.Until(t)
		if d < time.Millisecond {
			d = time.Millisecond
		}
		tv = unix.NsecToTimeval(d.Nanoseconds())
	}
	return unix.SetsockoptTimeval(s.fd, unix.SOL_SOCKET, opt, &tv)
}

// toAddr returns the address sa on network as a net.Addr.
func toAddr(network string, sa unix.Sockaddr) net.Addr {
	var ip net.IP
	var port int
	switch a := sa.(type) {
	case *unix.SockaddrInet4:
		ip, port = net.IP(a.Addr[:]), a.Port
	case *unix.SockaddrInet6:
		ip, port = net.IP(a.Addr[:]), a.Port
	case *unix.SockaddrUnix:
		return &net.UnixAddr{Name: a.Name, Net: network}
	default:
		return nil
	}
	if strings.HasPrefix(network, "udp") {
		return &net.UDPAddr{IP: ip, Port: port}
	}
	return &net.TCPAddr{IP: ip, Port: port}
}

// fdConn is a connected socket.
type fdConn struct {
	*fdSock
}

func newFDConn(ctx context.Context, fd int, network string) *fdConn {
	return &fdConn{fdSock: newFDSock(ctx, fd, network)}
}

// ioErr returns the error of a read or a write that gave err, with a
// timeout as os.ErrDeadlineExceeded.
func ioErr(op string, err error) error {
	if err == unix.EAGAIN || err == unix.EWOULDBLOCK {
		return os.ErrDeadlineExceeded
	}
	return os.NewSyscallError(op, err)
}

func (c *fdConn) Read(p []byte) (int, error) {
	if err := c.acquire(); err != nil {
		return 0, err
	}
	defer c.release()
	for {
		n, err := unix.Read(c.fd, p)
		switch {
		case err == unix.EINTR:
			continue
		case err != nil:
			return 0, c.closedErr(ioErr("read", err))
		case n == 0 && len(p) > 0 && (c.network == "unix" || strings.HasPrefix(c.network, "tcp")):
			return 0, io.EOF
		case n == 0 && c.halted.Load():
			return 0, net.ErrClosed
		}
		return n, nil
	}
}

// Write sends p. A peer that is gone gives the error EPIPE, as under Go, and
// not SIGPIPE. The signal ends a program by TinyGo, and so one client could
// end a whole server.
func (c *fdConn) Write(p []byte) (int, error) {
	if err := c.acquire(); err != nil {
		return 0, err
	}
	defer c.release()
	written := 0
	for written < len(p) {
		n, err := unix.SendmsgN(c.fd, p[written:], nil, nil, unix.MSG_NOSIGNAL)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return written, ioErr("write", err)
		}
		written += n
	}
	return written, nil
}

// CloseWrite shuts down the side of the connection that writes.
func (c *fdConn) CloseWrite() error {
	if err := c.acquire(); err != nil {
		return err
	}
	defer c.release()
	return unix.Shutdown(c.fd, unix.SHUT_WR)
}

func (c *fdConn) RemoteAddr() net.Addr {
	if err := c.acquire(); err != nil {
		return nil
	}
	defer c.release()
	sa, err := unix.Getpeername(c.fd)
	if err != nil {
		return nil
	}
	return toAddr(c.network, sa)
}

func (c *fdConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

func (c *fdConn) SetReadDeadline(t time.Time) error {
	return c.setTimeout(unix.SO_RCVTIMEO, t)
}

func (c *fdConn) SetWriteDeadline(t time.Time) error {
	return c.setTimeout(unix.SO_SNDTIMEO, t)
}

// fdListener is a socket that listens.
type fdListener struct {
	*fdSock
	// ctx is the context of the call that opened the listener. Each
	// connection that it accepts closes when ctx ends.
	ctx context.Context
}

func (l *fdListener) Accept() (net.Conn, error) {
	if err := l.acquire(); err != nil {
		return nil, err
	}
	defer l.release()
	for {
		nfd, _, err := unix.Accept4(l.fd, unix.SOCK_CLOEXEC)
		if err == unix.EINTR || err == unix.ECONNABORTED {
			continue
		}
		if err != nil {
			if l.ctx.Err() != nil || l.halted.Load() {
				return nil, net.ErrClosed
			}
			return nil, &net.OpError{Op: "accept", Net: l.network, Err: os.NewSyscallError("accept", err)}
		}
		return newFDConn(l.ctx, nfd, l.network), nil
	}
}

func (l *fdListener) Addr() net.Addr {
	return l.LocalAddr()
}

// fdPacket is a socket of datagrams that is not connected.
type fdPacket struct {
	fdConn
}

func (p *fdPacket) ReadFrom(b []byte) (int, net.Addr, error) {
	if err := p.acquire(); err != nil {
		return 0, nil, err
	}
	defer p.release()
	for {
		n, sa, err := unix.Recvfrom(p.fd, b, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, nil, p.closedErr(ioErr("recvfrom", err))
		}
		if n == 0 && p.halted.Load() {
			return 0, nil, net.ErrClosed
		}
		return n, toAddr(p.network, sa), nil
	}
}

func (p *fdPacket) WriteTo(b []byte, addr net.Addr) (int, error) {
	sa, _, err := systemSockets{}.sockaddr(context.Background(), p.network, addr.String())
	if err != nil {
		return 0, err
	}
	if err := p.acquire(); err != nil {
		return 0, err
	}
	defer p.release()
	if err := unix.Sendto(p.fd, b, 0, sa); err != nil {
		return 0, ioErr("sendto", err)
	}
	return len(b), nil
}
