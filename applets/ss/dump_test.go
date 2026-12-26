package ss

import (
	"encoding/binary"
	"math/rand/v2"
)

// dumps holds the messages of sock_diag of a test, by the family and the
// protocol of the request.
type dumps map[[2]int][]byte

// message returns a message of sock_diag with the body body.
func message(body []byte) []byte {
	b := binary.NativeEndian.AppendUint32(nil, uint32(16+len(body)))
	b = binary.NativeEndian.AppendUint16(b, 20)
	b = binary.NativeEndian.AppendUint16(b, 2)
	b = append(b, make([]byte, 8)...)
	b = append(b, body...)
	return append(b, make([]byte, -len(b)&3)...)
}

// attr returns an attribute of netlink.
func attr(typ int, value []byte) []byte {
	b := binary.NativeEndian.AppendUint16(nil, uint16(4+len(value)))
	b = binary.NativeEndian.AppendUint16(b, uint16(typ))
	b = append(b, value...)
	return append(b, make([]byte, -len(b)&3)...)
}

// u32 returns the numbers v as words of 32 bits.
func u32(v ...uint32) []byte {
	var b []byte
	for _, n := range v {
		b = binary.NativeEndian.AppendUint32(b, n)
	}
	return b
}

// u64 returns the numbers v as words of 64 bits.
func u64(v ...uint64) []byte {
	var b []byte
	for _, n := range v {
		b = binary.NativeEndian.AppendUint64(b, n)
	}
	return b
}

// inetSock is a socket of the family inet or inet6 in a message.
type inetSock struct {
	family, state, timer, retrans byte
	sport, dport                  uint16
	src, dst                      []byte
	link                          uint32
	expires, rq, wq, uid, inode   uint32
	attrs                         []byte
}

// bytes returns the message of the socket.
func (s inetSock) bytes() []byte {
	b := []byte{s.family, s.state, s.timer, s.retrans}
	b = binary.BigEndian.AppendUint16(b, s.sport)
	b = binary.BigEndian.AppendUint16(b, s.dport)
	b = append(append(b, s.src...), make([]byte, 16-len(s.src))...)
	b = append(append(b, s.dst...), make([]byte, 16-len(s.dst))...)
	b = append(b, u32(s.link, s.inode*3, 0, s.expires, s.rq, s.wq, s.uid, s.inode)...)
	return message(append(b, s.attrs...))
}

// unixSock returns the message of a socket of the kind unix.
func unixSock(typ, state byte, inode uint32, attrs ...[]byte) []byte {
	return message(join([]byte{1, typ, state, 0}, u32(inode, inode*3, 0), attrs))
}

// packetSock returns the message of a packet socket.
func packetSock(typ byte, protocol uint16, inode uint32, attrs ...[]byte) []byte {
	return message(join(append([]byte{17, typ}, binary.NativeEndian.AppendUint16(nil, protocol)...), u32(inode, inode*3, 0), attrs))
}

// netlinkSock returns the message of a socket of netlink.
func netlinkSock(protocol byte, port, peer, group, inode uint32, attrs ...[]byte) []byte {
	return message(join([]byte{16, 3, protocol, 0}, u32(port, peer, group, inode, inode*3, 0), attrs))
}

// vsockSock returns the message of a socket of vsock.
func vsockSock(typ, state byte, cid, port, peer, peerPort, inode uint32) []byte {
	return message(join([]byte{40, typ, state, 0}, u32(cid, port, peer, peerPort, inode, inode*3, 0), nil))
}

// xdpSock returns the message of a socket of XDP.
func xdpSock(inode uint32, attrs ...[]byte) []byte {
	return message(join([]byte{44, 3, 0, 0}, u32(inode, inode*3, 0), attrs))
}

// join returns the bytes of a, b and list.
func join(a, b []byte, list [][]byte) []byte {
	out := append(append([]byte(nil), a...), b...)
	for _, x := range list {
		out = append(out, x...)
	}
	return out
}

// memory returns the memory of a socket, nine numbers.
func memory(n uint32) []byte { return u32(n, 212992, n*2, 87040, n+1, n+2, 0, n+4, n+5) }

// The sizes of the information of TCP and of SCTP of Linux 6.
const (
	tcpInfoSize  = 280
	sctpInfoSize = 224
)

// scene returns the sockets of the cases of the golden file: some of each
// kind, with what a kernel gives about them.
func scene() dumps {
	lo4, lo6 := []byte{127, 0, 0, 1}, append(make([]byte, 15), 1)
	any4, any6 := make([]byte, 4), make([]byte, 16)
	global := []byte{0x20, 1, 0xd, 0xb8, 0, 1, 0, 2, 0, 3, 0, 4, 0, 5, 0, 6}
	mapped := append(append(make([]byte, 10), 0xff, 0xff), 10, 0, 0, 7)
	info := make([]byte, tcpInfoSize)
	copy(info, []byte{1, 0, 0, 0, 0, 7, 0x7a})
	for i, v := range map[int]uint32{
		8: 204000, 12: 40000, 16: 1448, 20: 536, 24: 2, 60: 1500, 64: 64088, 68: 4125, 72: 2000, 76: 0x7fffffff, 80: 10,
		84: 1448, 88: 3, 96: 14480, 136: 5, 140: 7, 148: 3000, 152: 3, 156: 4, 192: 3,
	} {
		binary.NativeEndian.PutUint32(info[i:], v)
	}
	binary.NativeEndian.PutUint64(info[104:], 28000000)
	binary.NativeEndian.PutUint64(info[120:], 4001)
	binary.NativeEndian.PutUint64(info[128:], 5000)
	d := dumps{}
	add := func(family, protocol int, list ...[]byte) {
		for _, b := range list {
			d[[2]int{family, protocol}] = append(d[[2]int{family, protocol}], b...)
		}
	}
	tcp := func(s inetSock) {
		if s.family == 0 {
			s.family = 2
		}
		s.attrs = append(attr(7, memory(uint32(s.inode))), s.attrs...)
		add(int(s.family), 6, s.bytes())
	}
	tcp(inetSock{state: 10, sport: 22, src: any4, dst: any4, wq: 128, inode: 101, attrs: attr(21, u64(77<<40))})
	tcp(inetSock{state: 10, sport: 631, src: lo4, dst: any4, wq: 4096, inode: 102, link: 1})
	tcp(inetSock{
		state: 1, timer: 2, sport: 22, dport: 40001, src: lo4, dst: lo4, expires: 7200000, uid: 1000, inode: 103,
		attrs: join(attr(2, info), attr(4, []byte("cubic\x00")), [][]byte{attr(5, []byte{16}), attr(17, u32(4))}),
	})
	tcp(inetSock{state: 1, timer: 1, retrans: 3, sport: 40001, dport: 22, src: lo4, dst: lo4, expires: 200, wq: 36, inode: 104, attrs: attr(15, u32(51))})
	tcp(inetSock{state: 6, timer: 3, sport: 80, dport: 40005, src: lo4, dst: lo4, expires: 59000})
	tcp(inetSock{state: 2, timer: 1, sport: 40009, dport: 443, src: []byte{192, 0, 2, 7}, dst: []byte{198, 51, 100, 9}, wq: 1, expires: 1010, inode: 105})
	tcp(inetSock{state: 7, sport: 40010, src: any4, dst: any4, inode: 106})
	tcp(inetSock{family: 10, state: 10, sport: 22, src: any6, dst: any6, wq: 128, inode: 107, attrs: attr(11, []byte{1})})
	tcp(inetSock{family: 10, state: 10, sport: 8080, src: any6, dst: any6, wq: 5, inode: 108, attrs: attr(11, []byte{0})})
	tcp(inetSock{family: 10, state: 1, sport: 8080, dport: 50000, src: global, dst: lo6, inode: 109, link: 1})
	tcp(inetSock{family: 10, state: 8, sport: 8080, dport: 443, src: mapped, dst: mapped, rq: 1, inode: 110})
	add(2, 17,
		inetSock{family: 2, state: 7, sport: 53, src: lo4, dst: any4, inode: 201, attrs: attr(7, memory(1))}.bytes(),
		inetSock{family: 2, state: 1, sport: 40100, dport: 53, src: lo4, dst: lo4, inode: 202, uid: 1000}.bytes())
	add(10, 17, inetSock{family: 10, state: 7, sport: 5353, src: any6, dst: any6, inode: 203, attrs: attr(11, []byte{1})}.bytes())
	add(2, 255, inetSock{family: 2, state: 7, sport: 1, src: any4, dst: any4, inode: 301, attrs: attr(10, []byte{1})}.bytes())
	add(10, 255, inetSock{family: 10, state: 7, sport: 58, src: any6, dst: any6, inode: 302, attrs: attr(10, []byte{58})}.bytes())
	add(2, 262, inetSock{family: 2, state: 1, sport: 6000, dport: 40200, src: lo4, dst: lo4, inode: 401}.bytes())
	add(2, 132,
		inetSock{family: 2, state: 10, sport: 7000, src: lo4, dst: any4, wq: 4, inode: 501}.bytes(),
		inetSock{family: 2, state: 3, sport: 7000, dport: 40300, src: lo4, dst: lo4, inode: 501}.bytes())
	add(1, 0,
		unixSock(1, 10, 601, attr(0, []byte("/run/a.sock")), attr(1, u32(33, 43)), attr(4, u32(0, 128)), attr(5, memory(3))),
		unixSock(1, 1, 602, attr(0, []byte("/run/a.sock")), attr(2, u32(603)), attr(4, u32(5, 0))),
		unixSock(1, 1, 603, attr(2, u32(602)), attr(4, u32(0, 768))),
		unixSock(2, 7, 604, attr(0, []byte("\x00abc de")), attr(4, u32(0, 0))),
		unixSock(5, 7, 605, attr(0, []byte("/tmp/\x1b[31mred\n")), attr(4, u32(0, 0))))
	add(17, 0,
		packetSock(3, 0x0300, 701, attr(0, u32(0, 0, 0, 0, 0, 0)), attr(6, memory(7))),
		packetSock(2, 0x0008, 702, attr(0, u32(1, 2, 0, 128, 0, 1))))
	add(16, 255,
		netlinkSock(0, 0, 0, 0, 801, attr(0, memory(0)), attr(1, u32(1))),
		netlinkSock(0, 2400, 0, 0, 802, attr(0, memory(2)), attr(1, u32(0x11))),
		netlinkSock(4, 4294963200, 0, 0, 803))
	add(40, 0, vsockSock(1, 10, 0xffffffff, 1024, 0xffffffff, 0xffffffff, 901), vsockSock(1, 1, 3, 1024, 2, 4000, 902))
	add(44, 0, xdpSock(911, attr(1, u32(1, 3))), xdpSock(912))
	return d
}

// randomDumps returns random sockets of each kind, with random attributes.
func randomDumps(r *rand.Rand) dumps {
	d := dumps{}
	inode := uint32(100)
	small := func() uint32 {
		switch r.IntN(4) {
		case 0:
			return 0
		case 1:
			return r.Uint32N(20)
		case 2:
			return r.Uint32N(100000)
		}
		// The reference writes many numbers of 32 bits with a sign.
		return r.Uint32() >> 1
	}
	random := func(n int) []byte {
		b := make([]byte, 0, n+8)
		for len(b) < n {
			b = append(b, u32(small())...)
		}
		return b[:n]
	}
	some := func(typ int, value func() []byte) []byte {
		if r.IntN(3) > 0 {
			return nil
		}
		return attr(typ, value())
	}
	sizes := func(n int) func() []byte { return func() []byte { return random(n) } }
	port := func() uint16 {
		return []uint16{0, 1, 6, 17, 22, 58, 80, 443, 1024, 8080, 33000, 40001, 60999, 61000, uint16(r.Uint32())}[r.IntN(15)]
	}
	addr := func(n int) []byte {
		b := make([]byte, n)
		switch r.IntN(4) {
		case 0:
		case 1:
			b[n-1] = 1
			if n == 4 {
				b[0] = 127
			}
		default:
			for i := range b {
				if r.IntN(3) > 0 {
					b[i] = byte(r.Uint32())
				}
			}
		}
		return b
	}
	for _, protocol := range []int{6, 17, 255, 132, 262} {
		for _, family := range []int{2, 10} {
			for range r.IntN(4) {
				inode++
				s := inetSock{
					family: byte(family), state: byte(r.IntN(14)), timer: byte(r.IntN(6)), retrans: byte(r.IntN(3)), sport: port(), dport: port(),
					link: []uint32{0, 1, 200}[r.IntN(3)], expires: small(), rq: r.Uint32N(5000), wq: r.Uint32N(5000), uid: small(), inode: inode,
				}
				n := 4
				if family == 10 {
					n = 16
				}
				s.src, s.dst = addr(n), addr(n)
				s.attrs = join(nil, nil, [][]byte{
					some(1, sizes(16)), some(4, func() []byte { return []byte([]string{"cubic\x00", "bbr\x00", "dctcp\x00"}[r.IntN(3)]) }),
					some(5, sizes(1)), some(6, sizes(1)), some(7, sizes(36)), some(8, sizes(1)), some(11, func() []byte { return []byte{byte(r.IntN(2))} }),
					some(15, sizes(4)), some(17, sizes(4)), some(21, func() []byte { return u64(uint64(small()) << 40) }), some(22, sizes(2)),
				})
				if r.IntN(2) == 0 {
					switch protocol {
					case 6:
						s.attrs = append(s.attrs, attr(2, random(tcpInfoSize))...)
						s.attrs = append(s.attrs, some(3, sizes(16))...)
						s.attrs = append(s.attrs, some(9, sizes(16))...)
						s.attrs = append(s.attrs, some(16, sizes(20))...)
					case 255:
						s.attrs = append(s.attrs, attr(10, []byte{[]byte{0, 1, 6, 17, 58, 132, 200}[r.IntN(7)]})...)
					case 132:
						s.attrs = append(s.attrs, attr(2, random(sctpInfoSize))...)
					}
				}
				d[[2]int{family, protocol}] = append(d[[2]int{family, protocol}], s.bytes()...)
			}
		}
	}
	names := []string{"/run/x", "/tmp/a b", "\x00abstract", "\x000001f", "relative", "/a\x00b", "/run/d\xffx"}
	for range r.IntN(5) {
		inode++
		d[[2]int{1, 0}] = append(d[[2]int{1, 0}], unixSock([]byte{1, 2, 5}[r.IntN(3)], []byte{1, 7, 10}[r.IntN(3)], inode,
			some(0, func() []byte { return []byte(names[r.IntN(len(names))]) }), some(1, func() []byte { return u32(small(), r.Uint32N(256)) }),
			some(2, func() []byte { return u32(100 + r.Uint32N(40)) }), some(3, func() []byte { return u32(101, 102) }),
			some(4, func() []byte { return u32(r.Uint32N(5000), r.Uint32N(5000)) }), some(5, sizes(36)), some(6, sizes(1)))...)
	}
	for range r.IntN(3) {
		inode++
		d[[2]int{17, 0}] = append(d[[2]int{17, 0}], packetSock([]byte{2, 3}[r.IntN(2)], []uint16{0x0300, 8, 0x0608, 0xdd86, 0xcc88, 0x1234, 0}[r.IntN(7)], inode,
			some(0, func() []byte { return u32([]uint32{0, 1, 200}[r.IntN(3)], r.Uint32N(3), 0, 64, 0, r.Uint32N(64)) }), some(2, func() []byte { return memory(r.Uint32N(9000)) }), some(3, func() []byte { return memory(r.Uint32N(9000)) }),
			some(4, func() []byte { return u32(r.Uint32N(9)<<16 | r.Uint32N(9)) }), some(5, sizes(4)), some(6, func() []byte { return memory(r.Uint32N(9000)) }))...)
	}
	for range r.IntN(3) {
		inode++
		d[[2]int{16, 255}] = append(d[[2]int{16, 255}], netlinkSock(byte(r.IntN(24)), []uint32{0, 2400, 3100, 77, 4294963200}[r.IntN(5)], r.Uint32N(2)*5, r.Uint32N(2), inode,
			some(0, func() []byte { return memory(r.Uint32N(9000)) }), some(1, sizes(4)))...)
	}
	for range r.IntN(3) {
		inode++
		d[[2]int{40, 0}] = append(d[[2]int{40, 0}], vsockSock([]byte{1, 2, 5}[r.IntN(3)], []byte{1, 7, 10}[r.IntN(3)], []uint32{0xffffffff, 2, 3}[r.IntN(3)], r.Uint32N(3000),
			[]uint32{0xffffffff, 1}[r.IntN(2)], []uint32{0xffffffff, 1}[r.IntN(2)], inode)...)
	}
	for range r.IntN(3) {
		inode++
		d[[2]int{44, 0}] = append(d[[2]int{44, 0}], xdpSock(inode, some(1, func() []byte { return u32([]uint32{0, 1, 200}[r.IntN(3)], r.Uint32N(9)) }), some(2, sizes(4)),
			some(3, sizes(4)), some(4, sizes(4)), some(5, sizes(40)), some(6, sizes(4)), some(7, sizes(4)), some(8, func() []byte { return memory(r.Uint32N(9000)) }), some(9, sizes(48)))...)
	}
	return d
}
