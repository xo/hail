//go:build linux && !wasip2

package applet

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds the part Pinger of Linux. A user whose group is in the
// range of net.ipv4.ping_group_range gets a socket of datagrams for ICMP.
// The kernel then sets the identifier of each request, and gives the errors
// that a router sends in the queue of errors of the socket (IP_RECVERR).
// Where the kernel refuses that socket, a raw socket takes its place, which
// needs the capability CAP_NET_RAW.

// pingSocket opens the socket of datagrams, or else the raw socket.
func pingSocket(family, proto int) (fd int, raw bool, err error) {
	fd, err = openSocket(family, unix.SOCK_DGRAM, proto)
	if err == nil {
		return fd, false, nil
	}
	if !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EPERM) && !errors.Is(err, unix.EPROTONOSUPPORT) {
		return -1, false, err
	}
	fd, err = openSocket(family, unix.SOCK_RAW, proto)
	return fd, true, err
}

// pingSource does nothing: the kernel takes the name of an interface.
func pingSource(*PingOptions) error { return nil }

// pingDevice binds the socket fd to the interface of o.
func pingDevice(fd int, o PingOptions) error {
	if o.Interface == "" {
		return nil
	}
	return os.NewSyscallError("SO_BINDTODEVICE "+o.Interface, unix.BindToDevice(fd, o.Interface))
}

// interfaceIndex returns the number of the interface name.
func interfaceIndex(name string) (int, error) {
	fd, err := openSocket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		return 0, os.NewSyscallError("socket", err)
	}
	defer unix.Close(fd)
	r, err := unix.NewIfreq(name)
	if err != nil {
		return 0, os.NewSyscallError("interface "+name, unix.ENODEV)
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFINDEX, r); err != nil {
		return 0, os.NewSyscallError("interface "+name, err)
	}
	return int(r.Uint32()), nil
}

// systemOptions sets the options that only Linux has.
func (c *unixPing) systemOptions(o PingOptions) error {
	c.header = c.raw && !c.v6
	// Without the time of the kernel, the part takes its own.
	_ = unix.SetsockoptInt(c.fd, unix.SOL_SOCKET, unix.SO_TIMESTAMPNS, 1)
	level, recvErr, discover := unix.IPPROTO_IP, unix.IP_RECVERR, unix.IP_MTU_DISCOVER
	if c.v6 {
		level, recvErr, discover = unix.IPPROTO_IPV6, unix.IPV6_RECVERR, unix.IPV6_MTU_DISCOVER
	}
	if !c.raw {
		// A raw socket gets the messages of the routers as they are.
		if err := unix.SetsockoptInt(c.fd, level, recvErr, 1); err != nil {
			return os.NewSyscallError("setsockopt", err)
		}
	}
	if !c.v6 {
		if err := unix.SetsockoptInt(c.fd, level, unix.IP_RECVTTL, 1); err != nil {
			return os.NewSyscallError("setsockopt", err)
		}
	}
	mtu := -1
	switch o.PathMTU {
	case PathMTUDo:
		mtu = unix.IP_PMTUDISC_DO
	case PathMTUWant:
		mtu = unix.IP_PMTUDISC_WANT
	case PathMTUProbe, PathMTUTrace:
		mtu = unix.IP_PMTUDISC_PROBE
	case PathMTUDont:
		mtu = unix.IP_PMTUDISC_DONT
	}
	if mtu < 0 {
		return nil
	}
	return os.NewSyscallError("setsockopt", unix.SetsockoptInt(c.fd, level, discover, mtu))
}

// bind binds the socket to the source of o. The port of a socket of
// datagrams is the identifier of its requests.
func (c *unixPing) bind(o PingOptions) error {
	src := o.Source
	if !src.IsValid() {
		src = netip.IPv4Unspecified()
		if c.v6 {
			src = netip.IPv6Unspecified()
		}
	}
	port := 0
	if !c.raw {
		port = o.ID
	}
	sa, err := pingSockaddr(src, port)
	if err != nil {
		return err
	}
	if err := unix.Bind(c.fd, sa); err != nil {
		return os.NewSyscallError("bind", err)
	}
	if c.raw {
		return nil
	}
	sa, err = unix.Getsockname(c.fd)
	if err != nil {
		return os.NewSyscallError("getsockname", err)
	}
	switch sa := sa.(type) {
	case *unix.SockaddrInet4:
		c.id = uint16(sa.Port)
	case *unix.SockaddrInet6:
		c.id = uint16(sa.Port)
	}
	return nil
}

// The origins of an error in the queue of errors of a socket.
const (
	originICMP   = 2
	originICMPv6 = 3
)

// extendedErr is the size of the struct sock_extended_err, which comes
// before the address of the host that sent the error.
const extendedErr = 16

// readError reads one error from the queue of errors of the socket.
func (c *unixPing) readError() (PingAnswer, readResult) {
	if c.raw {
		return PingAnswer{}, readNothing
	}
	n, oobn, _, _, err := unix.Recvmsg(c.fd, c.buf, c.oob, unix.MSG_ERRQUEUE|unix.MSG_DONTWAIT)
	now := time.Now()
	if errors.Is(err, unix.EINTR) {
		return PingAnswer{}, readOther
	}
	if err != nil {
		return PingAnswer{}, readNothing
	}
	msgs, err := unix.ParseSocketControlMessage(c.oob[:oobn])
	if err != nil || n < icmpHeader {
		return PingAnswer{}, readOther
	}
	// The message is the request that the error is about.
	seq := binary.BigEndian.Uint16(c.buf[6:])
	a, found := PingAnswer{}, false
	var kernel time.Time
	for _, m := range msgs {
		v4 := m.Header.Level == unix.IPPROTO_IP && m.Header.Type == unix.IP_RECVERR
		v6 := m.Header.Level == unix.IPPROTO_IPV6 && m.Header.Type == unix.IPV6_RECVERR
		if v4 || v6 {
			a, found = queueError(m.Data, v6)
			continue
		}
		if _, t := systemControl(m); !t.IsZero() {
			kernel = t
		}
	}
	if !found {
		return PingAnswer{}, readOther
	}
	a.Seq, a.RTT = seq, c.sent.rtt(seq, now, kernel)
	return a, readAnswer
}

// queueError reads a struct sock_extended_err and the address after it. ok
// is false for an error that this host made itself, which Send returns.
func queueError(b []byte, v6 bool) (a PingAnswer, ok bool) {
	if len(b) < extendedErr {
		return PingAnswer{}, false
	}
	if origin := b[4]; origin != originICMP && origin != originICMPv6 {
		return PingAnswer{}, false
	}
	a = PingAnswer{Type: int(b[5]), Code: int(b[6]), TTL: -1, Info: binary.NativeEndian.Uint32(b[8:])}
	if a.Kind = icmpKind(v6, a.Type); a.Kind == 0 || a.Kind == PingReply {
		return PingAnswer{}, false
	}
	if !v6 && a.Type == icmp4Redirect {
		var hop [4]byte
		binary.BigEndian.PutUint32(hop[:], a.Info)
		a.NextHop = netip.AddrFrom4(hop)
	}
	from := b[extendedErr:]
	switch {
	case !v6 && len(from) >= 8:
		a.From = netip.AddrFrom4([4]byte(from[4:8]))
	case v6 && len(from) >= 24:
		a.From = netip.AddrFrom16([16]byte(from[8:24]))
	}
	return a, true
}

// drainErrors moves the errors of earlier requests from the socket to the
// queue of answers. It reports whether there was one.
func (c *unixPing) drainErrors() bool {
	found := false
	// The bound holds even when the errors come faster than the reads.
	for range 1024 {
		a, got := c.readError()
		if got == readNothing {
			break
		}
		if got == readAnswer {
			c.queue = append(c.queue, a)
			found = true
		}
	}
	return found
}

// systemControl reads the time to live or the time of the kernel from the
// control message m. The time to live is -1 when m does not give it.
func systemControl(m unix.SocketControlMessage) (ttl int, kernel time.Time) {
	switch {
	case m.Header.Level == unix.IPPROTO_IP && m.Header.Type == unix.IP_TTL && len(m.Data) >= 4:
		return int(binary.NativeEndian.Uint32(m.Data)), kernel
	case m.Header.Level == unix.SOL_SOCKET && m.Header.Type == unix.SO_TIMESTAMPNS:
		switch len(m.Data) {
		case 16:
			return -1, time.Unix(int64(binary.NativeEndian.Uint64(m.Data)), int64(binary.NativeEndian.Uint64(m.Data[8:])))
		case 8:
			return -1, time.Unix(int64(int32(binary.NativeEndian.Uint32(m.Data))), int64(binary.NativeEndian.Uint32(m.Data[4:])))
		}
	}
	return -1, kernel
}

// socketMTU returns 0: the part PathPinger finds the MTU of the link.
func socketMTU(PingOptions, netip.Addr) int { return 0 }
