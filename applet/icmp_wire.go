package applet

import (
	"encoding/binary"
	"net/netip"
	"time"
)

// This file reads and writes the messages of ICMP (RFC 792) and ICMPv6 (RFC
// 4443) that the part Pinger uses. It makes no system call, so that every
// system tests it.

// The types of the messages of ICMP.
const (
	icmp4Reply       = 0
	icmp4Unreachable = 3
	icmp4Quench      = 4
	icmp4Redirect    = 5
	icmp4Echo        = 8
	icmp4Exceeded    = 11
	icmp4Parameter   = 12
)

// The types of the messages of ICMPv6.
const (
	icmp6Unreachable = 1
	icmp6TooBig      = 2
	icmp6Exceeded    = 3
	icmp6Parameter   = 4
	icmp6Echo        = 128
	icmp6Reply       = 129
)

// The numbers of the protocols ICMP and ICMPv6 in a header of IP.
const (
	protoICMP   = 1
	protoICMPv6 = 58
)

const (
	// icmpHeader is the size of the header of an echo request.
	icmpHeader = 8
	// ipv4Header and ipv6Header are the sizes of the headers of IP without
	// options.
	ipv4Header = 20
	ipv6Header = 40
)

// echoRequest writes an echo request with the identifier id, the number seq
// and the data data into buf, and returns it. The kernel computes the sum of
// a message of ICMPv6, which covers the addresses.
func echoRequest(buf []byte, v6 bool, id, seq uint16, data []byte) []byte {
	buf = append(buf[:0], icmp4Echo, 0, 0, 0)
	if v6 {
		buf[0] = icmp6Echo
	}
	buf = binary.BigEndian.AppendUint16(buf, id)
	buf = binary.BigEndian.AppendUint16(buf, seq)
	buf = append(buf, data...)
	if !v6 {
		binary.BigEndian.PutUint16(buf[2:], checksum(buf))
	}
	return buf
}

// checksum returns the sum of the Internet of b (RFC 1071). It is 0 for a
// message that holds its own right sum.
func checksum(b []byte) uint16 {
	var sum uint32
	for ; len(b) >= 2; b = b[2:] {
		sum += uint32(b[0])<<8 | uint32(b[1])
		sum = sum&0xffff + sum>>16
	}
	if len(b) == 1 {
		sum += uint32(b[0]) << 8
		sum = sum&0xffff + sum>>16
	}
	return ^uint16(sum)
}

// cutIPv4 splits a packet of IPv4 into its message, the address that it
// comes from and its time to live.
func cutIPv4(b []byte) (msg []byte, from netip.Addr, ttl int, ok bool) {
	if len(b) < ipv4Header || b[0]>>4 != 4 {
		return nil, netip.Addr{}, 0, false
	}
	n := int(b[0]&0xf) * 4
	if n < ipv4Header || len(b) < n || b[9] != protoICMP {
		return nil, netip.Addr{}, 0, false
	}
	return b[n:], netip.AddrFrom4([4]byte(b[12:16])), int(b[8]), true
}

// readICMP reads the message msg of ICMP, or of ICMPv6 when v6 is true, as
// an answer to a request with the identifier id. ok is false for any other
// message, such as an answer to the request of another program. The caller
// sets From, TTL and RTT.
func readICMP(msg []byte, v6 bool, id uint16) (a PingAnswer, ok bool) {
	if len(msg) < icmpHeader {
		return PingAnswer{}, false
	}
	a = PingAnswer{Type: int(msg[0]), Code: int(msg[1]), TTL: -1, RTT: -1}
	a.Kind = icmpKind(v6, a.Type)
	switch a.Kind {
	case 0:
		return PingAnswer{}, false
	case PingReply:
		a.Seq, a.Data = binary.BigEndian.Uint16(msg[6:]), msg[icmpHeader:]
		return a, binary.BigEndian.Uint16(msg[4:]) == id
	}
	// The message holds the start of the packet that it is about.
	req, ok := cutRequest(msg[icmpHeader:], v6)
	if !ok || binary.BigEndian.Uint16(req[4:]) != id {
		return PingAnswer{}, false
	}
	a.Seq = binary.BigEndian.Uint16(req[6:])
	switch {
	case v6:
		a.Info = binary.BigEndian.Uint32(msg[4:])
	case a.Type == icmp4Unreachable:
		a.Info = uint32(binary.BigEndian.Uint16(msg[6:]))
	case a.Type == icmp4Parameter:
		a.Info = uint32(msg[4])
	case a.Type == icmp4Redirect:
		a.NextHop = netip.AddrFrom4([4]byte(msg[4:8]))
	}
	return a, true
}

// icmpKind returns the kind of the answer of the type t, or 0 for a message
// that is not about an echo request.
func icmpKind(v6 bool, t int) PingKind {
	if v6 {
		switch t {
		case icmp6Reply:
			return PingReply
		case icmp6Exceeded:
			return PingExceeded
		case icmp6Unreachable, icmp6TooBig:
			return PingUnreachable
		case icmp6Parameter:
			return PingOther
		}
		return 0
	}
	switch t {
	case icmp4Reply:
		return PingReply
	case icmp4Exceeded:
		return PingExceeded
	case icmp4Unreachable:
		return PingUnreachable
	case icmp4Quench, icmp4Redirect, icmp4Parameter:
		return PingOther
	}
	return 0
}

// cutRequest returns the header of the echo request in b, the start of a
// packet that a message of an error holds.
func cutRequest(b []byte, v6 bool) ([]byte, bool) {
	kind := byte(icmp4Echo)
	if v6 {
		if len(b) < ipv6Header || b[0]>>4 != 6 || b[6] != protoICMPv6 {
			return nil, false
		}
		b, kind = b[ipv6Header:], icmp6Echo
	} else {
		var ok bool
		if b, _, _, ok = cutIPv4(b); !ok {
			return nil, false
		}
	}
	if len(b) < icmpHeader || b[0] != kind {
		return nil, false
	}
	return b[:icmpHeader], true
}

// sentTimes holds the time of each request, by its number. The number has 16
// bits, so the map holds at most 65536 times.
type sentTimes map[uint16]time.Time

// rtt returns the time from the request seq to now, or -1 for a request that
// s does not hold. kernel is the time on the wall clock when the kernel got
// the answer, or the zero Time. It leaves out the time that the answer
// waited for the program. rtt does not use it when the clock of the system
// changed between the two.
func (s sentTimes) rtt(seq uint16, now, kernel time.Time) time.Duration {
	at, ok := s[seq]
	if !ok {
		return -1
	}
	d := max(now.Sub(at), 0)
	if !kernel.IsZero() {
		if k := kernel.Sub(at); k >= 0 && k <= d {
			return k
		}
	}
	return d
}
