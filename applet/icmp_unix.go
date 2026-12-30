//go:build (linux && !wasip2) || darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"math"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// systemPinger is the part Pinger on Linux, macOS and the BSD systems. Linux
// and macOS give each user a socket of ICMP that sends only echo requests.
// The BSD systems have only the raw socket, which needs root. The files
// icmp_linux.go and icmp_bsd.go hold what differs. The socket waits in
// poll(2) for its answers and for a pipe, so that the end of a context ends
// the wait, under TinyGo too.
type systemPinger struct{}

// probePort is the port of the socket that finds the route. No packet goes
// to it.
const probePort = 1025

// OpenPing opens a socket of ICMP.
func (systemPinger) OpenPing(_ context.Context, o PingOptions) (*PingSocket, error) {
	o.Dst = o.Dst.Unmap()
	c := &unixPing{v6: o.Dst.Is6(), sent: make(sentTimes), fd: -1, wakeR: -1, wakeW: -1}
	if err := pingSource(&o); err != nil {
		return nil, err
	}
	dst, err := pingSockaddr(o.Dst, 0)
	if err != nil {
		return nil, err
	}
	c.dst = dst
	local, err := routeSource(o)
	if err != nil {
		return nil, err
	}
	if err := c.open(o); err != nil {
		_ = c.Close()
		return nil, err
	}
	c.makeBuffers(o.Size)
	return &PingSocket{PingConn: c, Local: local, ID: int(c.id), MTU: socketMTU(o, local)}, nil
}

// makeBuffers makes the buffers for the answers to requests with size bytes
// of data. The header of IP can have options, and an answer can have more
// data than its request.
func (c *unixPing) makeBuffers(size int) {
	c.buf = make([]byte, max(size, 1500)+ipv6Header+60+icmpHeader)
	c.oob = make([]byte, 512)
}

// unixPing is a socket of ICMP of a system of Unix.
type unixPing struct {
	fd int
	// wakeR and wakeW are the ends of the pipe that ends a wait.
	wakeR, wakeW int

	dst unix.Sockaddr
	v6  bool
	// raw is true for a raw socket. header is true when a message comes
	// after its header of IPv4.
	raw, header bool
	id          uint16
	// ttl is the time to live that the socket has now, or 0 for that of
	// the system, which is defaultTTL.
	ttl, defaultTTL int

	sent sentTimes
	// queue holds the answers that Send found.
	queue []PingAnswer
	// readNext reads one message in place of read, for a socket that sends
	// no requests of ICMP.
	readNext func() (PingAnswer, readResult, error)
	// out, buf and oob hold a request, an answer and its control messages.
	out, buf, oob []byte
}

// open opens the socket, sets its options and binds it.
func (c *unixPing) open(o PingOptions) error {
	family, proto := unix.AF_INET, unix.IPPROTO_ICMP
	if c.v6 {
		family, proto = unix.AF_INET6, unix.IPPROTO_ICMPV6
	}
	if err := c.openWaker(); err != nil {
		return err
	}
	var err error
	if c.fd, c.raw, err = pingSocket(family, proto); err != nil {
		return os.NewSyscallError("socket", err)
	}
	if err := c.options(o); err != nil {
		return err
	}
	c.id = uint16(o.ID)
	if c.id == 0 {
		// The kernel gives a socket of datagrams its own identifier on
		// Linux, and readID reads it.
		var b [2]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		c.id = binary.NativeEndian.Uint16(b[:]) | 1
	}
	return c.bind(o)
}

// options sets the options that every system of Unix has.
func (c *unixPing) options(o PingOptions) error {
	set := func(level, opt, v int) error {
		return os.NewSyscallError("setsockopt", unix.SetsockoptInt(c.fd, level, opt, v))
	}
	if o.Broadcast {
		if err := set(unix.SOL_SOCKET, unix.SO_BROADCAST, 1); err != nil {
			return err
		}
	}
	if n := o.Size + 1024; n > 8192 {
		// The kernel limits the size, so an error changes nothing.
		_ = set(unix.SOL_SOCKET, unix.SO_SNDBUF, n)
		_ = set(unix.SOL_SOCKET, unix.SO_RCVBUF, 4*n)
	}
	if c.v6 {
		if err := set(unix.IPPROTO_IPV6, unix.IPV6_RECVHOPLIMIT, 1); err != nil {
			return err
		}
		if o.TOS != 0 {
			if err := set(unix.IPPROTO_IPV6, unix.IPV6_TCLASS, o.TOS); err != nil {
				return err
			}
		}
		if o.NoLoop {
			if err := set(unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_LOOP, 0); err != nil {
				return err
			}
		}
		c.defaultTTL, _ = unix.GetsockoptInt(c.fd, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS)
	} else {
		if o.TOS != 0 {
			if err := set(unix.IPPROTO_IP, unix.IP_TOS, o.TOS); err != nil {
				return err
			}
		}
		if o.NoLoop {
			if err := os.NewSyscallError("setsockopt", unix.SetsockoptByte(c.fd, unix.IPPROTO_IP, unix.IP_MULTICAST_LOOP, 0)); err != nil {
				return err
			}
		}
		c.defaultTTL, _ = unix.GetsockoptInt(c.fd, unix.IPPROTO_IP, unix.IP_TTL)
	}
	if err := pingDevice(c.fd, o); err != nil {
		return err
	}
	return c.systemOptions(o)
}

// openWaker opens the pipe that ends a wait.
func (c *unixPing) openWaker() error {
	var p [2]int
	syscall.ForkLock.RLock()
	err := unix.Pipe(p[:])
	if err == nil {
		unix.CloseOnExec(p[0])
		unix.CloseOnExec(p[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return os.NewSyscallError("pipe", err)
	}
	c.wakeR, c.wakeW = p[0], p[1]
	for _, fd := range p {
		if err := unix.SetNonblock(fd, true); err != nil {
			return os.NewSyscallError("fcntl", err)
		}
	}
	return nil
}

// openSocket opens a socket that no child gets.
func openSocket(family, kind, proto int) (int, error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	fd, err := unix.Socket(family, kind, proto)
	if err != nil {
		return -1, err
	}
	unix.CloseOnExec(fd)
	return fd, nil
}

// pingSockaddr returns the address a with the port port for a system call.
// The zone of an address is the name or the number of an interface.
func pingSockaddr(a netip.Addr, port int) (unix.Sockaddr, error) {
	if a.Is4() {
		return &unix.SockaddrInet4{Port: port, Addr: a.As4()}, nil
	}
	sa := &unix.SockaddrInet6{Port: port, Addr: a.As16()}
	if z := a.Zone(); z != "" {
		n, err := strconv.ParseUint(z, 10, 32)
		if err != nil {
			i, err := interfaceIndex(z)
			if err != nil {
				return nil, err
			}
			n = uint64(i)
		}
		sa.ZoneId = uint32(n)
	}
	return sa, nil
}

// sockaddrIP returns the address of IP of sa, without a zone.
func sockaddrIP(sa unix.Sockaddr) netip.Addr {
	switch sa := sa.(type) {
	case *unix.SockaddrInet4:
		return netip.AddrFrom4(sa.Addr)
	case *unix.SockaddrInet6:
		return netip.AddrFrom16(sa.Addr)
	}
	return netip.Addr{}
}

// routeSource returns the address that a packet to o.Dst comes from. It
// connects a socket of UDP, which sends nothing, and so finds a destination
// that has no route.
func routeSource(o PingOptions) (netip.Addr, error) {
	family := unix.AF_INET
	if o.Dst.Is6() {
		family = unix.AF_INET6
	}
	fd, err := openSocket(family, unix.SOCK_DGRAM, 0)
	if err != nil {
		return netip.Addr{}, os.NewSyscallError("socket", err)
	}
	defer unix.Close(fd)
	if err := pingDevice(fd, o); err != nil {
		return netip.Addr{}, err
	}
	if o.Broadcast {
		if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_BROADCAST, 1); err != nil {
			return netip.Addr{}, os.NewSyscallError("setsockopt", err)
		}
	}
	if o.Source.IsValid() {
		sa, err := pingSockaddr(o.Source, 0)
		if err != nil {
			return netip.Addr{}, err
		}
		if err := unix.Bind(fd, sa); err != nil {
			return netip.Addr{}, os.NewSyscallError("bind", err)
		}
	}
	dst, err := pingSockaddr(o.Dst, probePort)
	if err != nil {
		return netip.Addr{}, err
	}
	if err := unix.Connect(fd, dst); err != nil {
		return netip.Addr{}, os.NewSyscallError("connect", err)
	}
	sa, err := unix.Getsockname(fd)
	if err != nil {
		return netip.Addr{}, os.NewSyscallError("getsockname", err)
	}
	return sockaddrIP(sa), nil
}

// setTTL gives the packets the time to live ttl, or that of the system when
// ttl is 0.
func (c *unixPing) setTTL(ttl int) error {
	if ttl == c.ttl {
		return nil
	}
	v := ttl
	if v == 0 {
		v = c.defaultTTL
	}
	var err error
	if c.v6 {
		err = unix.SetsockoptInt(c.fd, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, v)
		if err == nil {
			err = unix.SetsockoptInt(c.fd, unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_HOPS, v)
		}
	} else {
		err = unix.SetsockoptInt(c.fd, unix.IPPROTO_IP, unix.IP_TTL, v)
		if err == nil {
			err = unix.SetsockoptByte(c.fd, unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, byte(v))
		}
	}
	if err != nil {
		return os.NewSyscallError("setsockopt", err)
	}
	c.ttl = ttl
	return nil
}

// Send sends an echo request.
func (c *unixPing) Send(seq uint16, ttl int, data []byte) error {
	if err := c.setTTL(ttl); err != nil {
		return err
	}
	c.out = echoRequest(c.out, c.v6, c.id, seq, data)
	var err error
	// The first try can fail with the error of an earlier request, which
	// the socket held. Then no packet went out.
	for range 2 {
		c.sent[seq] = time.Now()
		err = c.sendto()
		if err == nil {
			return nil
		}
		if !c.drainErrors() {
			break
		}
	}
	return os.NewSyscallError("sendmsg", err)
}

// sendto sends the request in c.out.
func (c *unixPing) sendto() error {
	for {
		if err := unix.Sendto(c.fd, c.out, 0, c.dst); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

// Receive waits for the next answer.
func (c *unixPing) Receive(ctx context.Context, d time.Duration) (PingAnswer, bool, error) {
	var end time.Time
	if d >= 0 {
		end = time.Now().Add(d)
	}
	if a, ok := c.queued(); ok {
		return a, true, nil
	}
	woken := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(woken)
		_, _ = unix.Write(c.wakeW, []byte{0})
	})
	defer func() {
		if !stop() {
			<-woken
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return PingAnswer{}, false, err
		}
		a, got, err := c.read()
		if err != nil || got == readAnswer {
			return a, err == nil, err
		}
		wait := time.Duration(-1)
		if d >= 0 {
			if wait = time.Until(end); wait <= 0 {
				return PingAnswer{}, false, nil
			}
		}
		if got == readOther {
			continue
		}
		if err := c.poll(wait); err != nil {
			return PingAnswer{}, false, err
		}
	}
}

// queued returns an answer that Send found.
func (c *unixPing) queued() (PingAnswer, bool) {
	if len(c.queue) == 0 {
		return PingAnswer{}, false
	}
	a := c.queue[0]
	c.queue = c.queue[1:]
	return a, true
}

// poll waits until the socket has something to read, for at most wait, or
// without a limit when wait is negative.
func (c *unixPing) poll(wait time.Duration) error {
	ms := -1
	if wait >= 0 {
		ms = int(min((wait+time.Millisecond-1)/time.Millisecond, math.MaxInt32))
	}
	fds := []unix.PollFd{
		{Fd: int32(c.fd), Events: unix.POLLIN},
		{Fd: int32(c.wakeR), Events: unix.POLLIN},
	}
	if _, err := unix.Poll(fds, ms); err != nil && !errors.Is(err, unix.EINTR) {
		return os.NewSyscallError("poll", err)
	}
	if fds[1].Revents != 0 {
		var b [16]byte
		_, _ = unix.Read(c.wakeR, b[:])
	}
	return nil
}

// readResult says what a read of the socket found.
type readResult int

const (
	// readNothing says that the socket has nothing to read.
	readNothing readResult = iota
	// readOther says that the socket had a message that is no answer.
	readOther
	// readAnswer says that the read gave an answer.
	readAnswer
)

// read reads one message, and does not wait for it.
func (c *unixPing) read() (PingAnswer, readResult, error) {
	if c.readNext != nil {
		return c.readNext()
	}
	if a, got := c.readError(); got != readNothing {
		return a, got, nil
	}
	n, oobn, _, from, err := unix.Recvmsg(c.fd, c.buf, c.oob, unix.MSG_DONTWAIT)
	now := time.Now()
	switch {
	case errors.Is(err, unix.EAGAIN), errors.Is(err, unix.EWOULDBLOCK):
		return PingAnswer{}, readNothing, nil
	case errors.Is(err, unix.EINTR), softError(err):
		return PingAnswer{}, readOther, nil
	case err != nil:
		return PingAnswer{}, readNothing, os.NewSyscallError("recvmsg", err)
	}
	msg, addr, ttl := c.buf[:n], sockaddrIP(from), -1
	if c.header {
		var ok bool
		// Linux gives a raw socket a message with a wrong sum too. macOS and
		// the BSD systems check the sum first. macOS then changes the order
		// of the bytes of a length in the message, so its sum is wrong here.
		if msg, addr, ttl, ok = cutIPv4(msg); !ok || runtime.GOOS == "linux" && checksum(msg) != 0 {
			return PingAnswer{}, readOther, nil
		}
	}
	a, ok := readICMP(msg, c.v6, c.id)
	if !ok {
		return PingAnswer{}, readOther, nil
	}
	hops, kernel := c.control(c.oob[:oobn])
	if hops >= 0 {
		ttl = hops
	}
	a.From, a.TTL, a.RTT = addr, ttl, c.sent.rtt(a.Seq, now, kernel)
	return a, readAnswer, nil
}

// softError reports whether err is the error of an earlier request, which
// the socket gives once and then goes on.
func softError(err error) bool {
	for _, e := range []error{
		unix.ECONNREFUSED, unix.EHOSTUNREACH, unix.ENETUNREACH, unix.EHOSTDOWN,
		unix.EPROTO, unix.EMSGSIZE, unix.EOPNOTSUPP, unix.ENOPROTOOPT, unix.EACCES,
	} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// control reads the hop limit and the time of the kernel from the control
// messages b. The hop limit is -1 when they do not give it.
func (c *unixPing) control(b []byte) (hops int, kernel time.Time) {
	hops = -1
	msgs, err := unix.ParseSocketControlMessage(b)
	if err != nil {
		return hops, kernel
	}
	for _, m := range msgs {
		if c.v6 && m.Header.Level == unix.IPPROTO_IPV6 && m.Header.Type == unix.IPV6_HOPLIMIT && len(m.Data) >= 4 {
			hops = int(binary.NativeEndian.Uint32(m.Data))
			continue
		}
		if h, t := systemControl(m); h >= 0 {
			hops = h
		} else if !t.IsZero() {
			kernel = t
		}
	}
	return hops, kernel
}

// Close closes the socket.
func (c *unixPing) Close() error {
	for _, fd := range []*int{&c.wakeR, &c.wakeW} {
		if *fd >= 0 {
			_ = unix.Close(*fd)
			*fd = -1
		}
	}
	if c.fd < 0 {
		return nil
	}
	fd := c.fd
	c.fd = -1
	return os.NewSyscallError("close", unix.Close(fd))
}
