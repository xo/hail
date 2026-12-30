//go:build linux && !wasip2

package applet

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net/netip"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds the part PathPinger of Linux. A socket of UDP with the
// option IP_RECVERR has a queue of errors, which holds the messages of ICMP
// about its packets, and what the kernel itself says about a packet that is
// too large. No other system gives these messages to a socket of UDP.

// OpenPath opens a socket of UDP.
func (systemPinger) OpenPath(_ context.Context, o PingOptions, port int) (*PingSocket, error) {
	o.Dst, o.PathMTU = o.Dst.Unmap(), PathMTUTrace
	dst, err := pingSockaddr(o.Dst, port)
	if err != nil {
		return nil, err
	}
	p := &pathConn{
		unixPing: &unixPing{v6: o.Dst.Is6(), dst: dst, sent: make(sentTimes), fd: -1, wakeR: -1, wakeW: -1},
		to:       o.Dst, port: port,
	}
	if err := p.open(o); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.makeBuffers(o.Size)
	p.readNext = p.readPath
	return &PingSocket{PingConn: p}, nil
}

// pathConn is a socket of UDP that finds a path.
type pathConn struct {
	*unixPing
	to netip.Addr
	// port is the port of the packet 0. The packet seq goes to the port
	// port+seq, so the port in an error names its packet.
	port int
}

// open opens the socket, sets its options and binds it.
func (p *pathConn) open(o PingOptions) error {
	if err := p.openWaker(); err != nil {
		return err
	}
	family := unix.AF_INET
	if p.v6 {
		family = unix.AF_INET6
	}
	var err error
	if p.fd, err = openSocket(family, unix.SOCK_DGRAM, 0); err != nil {
		return os.NewSyscallError("socket", err)
	}
	if err := p.options(o); err != nil {
		return err
	}
	return p.bind(PingOptions{Source: o.Source})
}

// Send sends the packet seq.
func (p *pathConn) Send(seq uint16, ttl int, data []byte) error {
	port := p.port + int(seq)
	if port > math.MaxUint16 {
		return os.NewSyscallError("sendto", unix.EINVAL)
	}
	if err := p.setTTL(ttl); err != nil {
		return err
	}
	switch sa := p.dst.(type) {
	case *unix.SockaddrInet4:
		sa.Port = port
	case *unix.SockaddrInet6:
		sa.Port = port
	}
	p.out = data
	var err error
	// The first try can fail with the error of an earlier packet, which the
	// socket held. Then no packet went out.
	for range 2 {
		p.sent[seq] = time.Now()
		if err = p.sendto(); err == nil {
			return nil
		}
		if !p.drainPath() || errors.Is(err, unix.EMSGSIZE) {
			break
		}
	}
	return os.NewSyscallError("sendto", err)
}

// drainPath moves the errors of the socket to the queue of answers. It
// reports whether there was one.
func (p *pathConn) drainPath() bool {
	found := false
	// The bound holds even when the errors come faster than the reads.
	for range 1024 {
		a, got := p.readPathError()
		if got == readNothing {
			break
		}
		if got == readAnswer {
			p.queue = append(p.queue, a)
			found = true
		}
	}
	return found
}

// readPath reads one message, and does not wait for it.
func (p *pathConn) readPath() (PingAnswer, readResult, error) {
	if a, got := p.readPathError(); got != readNothing {
		return a, got, nil
	}
	n, oobn, _, from, err := unix.Recvmsg(p.fd, p.buf, p.oob, unix.MSG_DONTWAIT)
	now := time.Now()
	switch {
	case errors.Is(err, unix.EAGAIN), errors.Is(err, unix.EWOULDBLOCK):
		return PingAnswer{}, readNothing, nil
	case errors.Is(err, unix.EINTR), softError(err):
		return PingAnswer{}, readOther, nil
	case err != nil:
		return PingAnswer{}, readNothing, os.NewSyscallError("recvmsg", err)
	}
	seq, ok := p.seqOf(from)
	if !ok || sockaddrIP(from) != p.to.WithZone("") {
		// Any host can send a packet to the port of the socket.
		return PingAnswer{}, readOther, nil
	}
	ttl, kernel := p.control(p.oob[:oobn])
	return PingAnswer{
		Kind: PingReply, From: sockaddrIP(from), Seq: seq, TTL: ttl, Data: p.buf[:n], RTT: p.sent.rtt(seq, now, kernel),
	}, readAnswer, nil
}

// seqOf returns the number of the packet that went to the port of sa. ok is
// false for a port that no packet went to.
func (p *pathConn) seqOf(sa unix.Sockaddr) (seq uint16, ok bool) {
	port := -1
	switch sa := sa.(type) {
	case *unix.SockaddrInet4:
		port = sa.Port
	case *unix.SockaddrInet6:
		port = sa.Port
	}
	if port < p.port {
		return 0, false
	}
	_, ok = p.sent[uint16(port-p.port)]
	return uint16(port - p.port), ok
}

// readPathError reads one error from the queue of errors of the socket. The
// address of the message is the one that the packet went to.
func (p *pathConn) readPathError() (PingAnswer, readResult) {
	_, oobn, _, to, err := unix.Recvmsg(p.fd, p.buf, p.oob, unix.MSG_ERRQUEUE|unix.MSG_DONTWAIT)
	now := time.Now()
	if errors.Is(err, unix.EINTR) {
		return PingAnswer{}, readOther
	}
	if err != nil {
		return PingAnswer{}, readNothing
	}
	msgs, err := unix.ParseSocketControlMessage(p.oob[:oobn])
	if err != nil {
		return PingAnswer{}, readOther
	}
	a, found := PingAnswer{}, false
	for _, m := range msgs {
		v4 := m.Header.Level == unix.IPPROTO_IP && m.Header.Type == unix.IP_RECVERR
		v6 := m.Header.Level == unix.IPPROTO_IPV6 && m.Header.Type == unix.IPV6_RECVERR
		if !v4 && !v6 {
			continue
		}
		if a, found = localMTU(m.Data); !found {
			a, found = queueError(m.Data, v6)
		}
	}
	if !found {
		return PingAnswer{}, readOther
	}
	seq, ok := p.seqOf(to)
	if a.From.IsValid() && !ok {
		return PingAnswer{}, readOther
	}
	ttl, kernel := p.control(p.oob[:oobn])
	a.Seq, a.TTL, a.RTT = seq, ttl, -1
	if ok {
		a.RTT = p.sent.rtt(seq, now, kernel)
	}
	return a, readAnswer
}

// originLocal is the origin of an error that this host made itself.
const originLocal = 1

// localMTU reads a struct sock_extended_err in which the kernel says that a
// packet is larger than the MTU of the link. ok is false for any other
// error.
func localMTU(b []byte) (a PingAnswer, ok bool) {
	if len(b) < extendedErr || b[4] != originLocal || unix.Errno(binary.NativeEndian.Uint32(b)) != unix.EMSGSIZE {
		return PingAnswer{}, false
	}
	return PingAnswer{Kind: PingUnreachable, TTL: -1, Info: binary.NativeEndian.Uint32(b[8:])}, true
}
