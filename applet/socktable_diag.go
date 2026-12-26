package applet

import (
	"encoding/binary"
	"fmt"
	"net/netip"
)

// This file holds the messages of sock_diag, the protocol of netlink that
// lists the sockets of Linux. It builds on every system, so that ss can read
// a file of such messages everywhere, and so that a test needs no kernel. The
// layouts come from the headers inet_diag.h, unix_diag.h, packet_diag.h,
// netlink_diag.h, vm_sockets_diag.h and xdp_diag.h of the kernel, which are
// under the Linux-syscall-note.

// The families of the kinds of sockets, AF_* of Linux.
const (
	diagUnix    = 1
	diagInet    = 2
	diagInet6   = 10
	diagNetlink = 16
	diagPacket  = 17
	diagVsock   = 40
	diagXDP     = 44
)

// The parts of a message of netlink.
const (
	nlHeaderSize = 16
	nlTypeDone   = 3
	nlTypeError  = 2
	// sockDiagByFamily is SOCK_DIAG_BY_FAMILY, the type of a request and of
	// each of its answers.
	sockDiagByFamily = 20
)

// The sizes of the fixed part of an answer.
const (
	inetDiagSize    = 72
	unixDiagSize    = 16
	packetDiagSize  = 16
	netlinkDiagSize = 28
	vsockDiagSize   = 32
	xdpDiagSize     = 16
)

// netlinkConnected is NETLINK_CONNECTED, the state of a socket of netlink
// that has a peer.
const netlinkConnected = 1

// The attributes of sock_diag that the reader itself uses. The others are for
// ss.
const (
	inetDiagInfo     = 2
	inetDiagProtocol = 10
	unixDiagName     = 0
	unixDiagPeer     = 2
	unixDiagRQLen    = 4
	unixDiagMemory   = 5
	unixDiagUID      = 7
	packetDiagInfo   = 0
	packetDiagUID    = 5
	packetDiagMemory = 6
	netlinkDiagMem   = 0
	xdpDiagInfo      = 1
	xdpDiagUID       = 2
	xdpDiagMemory    = 8
	inetReqBytecode  = 1
	inetReqProtocol  = 3
	inetTestAuto     = 6
)

// inetProtocols are the numbers of the protocols of the kinds with addresses
// of IP. A raw socket asks for the protocol IPPROTO_RAW, which lists the
// sockets of every protocol.
var inetProtocols = map[SocketKind]int{
	SocketTCP: 6, SocketUDP: 17, SocketUDPLite: 136, SocketSCTP: 132, SocketRaw: 255, SocketMPTCP: 262,
}

// allDiagStates is the mask of every state that ss names.
const allDiagStates = 1<<14 - 1

// diagRequests returns the bodies of the requests that ask for the sockets
// of q, one for each family. It returns nil for a kind that sock_diag does not
// have.
func diagRequests(q SocketQuery) [][]byte {
	states := q.States
	if states == 0 {
		states = allDiagStates
	}
	order := binary.NativeEndian
	switch q.Kind {
	case SocketUnix:
		// The name, the peer and the lengths of the queues.
		show := uint32(1 | 1<<2 | 1<<4)
		if q.Details&SocketExtended != 0 {
			show |= 1<<1 | 1<<3
		}
		if q.Details&SocketMemory != 0 {
			show |= 1 << 5
		}
		b := order.AppendUint32([]byte{diagUnix, 0, 0, 0}, states)
		b = order.AppendUint32(b, 0)
		b = order.AppendUint32(b, show)
		return [][]byte{append(b, make([]byte, 8)...)}
	case SocketPacket:
		// The information, the rings, the fan-out and the memory.
		return [][]byte{showRequest(diagPacket, 0, 1|1<<2|1<<3|1<<4)}
	case SocketNetlink:
		// The memory and the groups, of every protocol.
		return [][]byte{showRequest(diagNetlink, 255, 1|1<<1)}
	case SocketVsock:
		b := order.AppendUint32([]byte{diagVsock, 0, 0, 0}, states)
		return [][]byte{append(b, make([]byte, 16)...)}
	case SocketXDP:
		// The information, the rings, the memory of the user, the memory and
		// the counts.
		return [][]byte{showRequest(diagXDP, 0, 0x1f)}
	}
	proto, ok := inetProtocols[q.Kind]
	if !ok {
		return nil
	}
	var ext byte
	for _, d := range []struct {
		field SocketFields
		bits  byte
	}{
		{SocketMemory, 1<<0 | 1<<6},
		{SocketInfo, 1<<1 | 1<<2 | 1<<3},
		{SocketTOS, 1<<4 | 1<<5},
	} {
		if q.Details&d.field != 0 {
			ext |= d.bits
		}
	}
	var reqs [][]byte
	for _, family := range q.families() {
		af := byte(diagInet)
		if family == 6 {
			af = diagInet6
		}
		b := order.AppendUint32([]byte{af, byte(min(proto, 255)), ext, 0}, states)
		b = append(b, make([]byte, 48)...)
		if proto > 255 {
			// The byte of the protocol cannot hold the number.
			b = order.AppendUint16(b, 8)
			b = order.AppendUint16(b, inetReqProtocol)
			b = order.AppendUint32(b, uint32(proto))
		}
		if q.AutoPort {
			// A program of one test. The kernel jumps by 4 bytes when the
			// test holds, which is the end of the program, and by 8 when it
			// does not, which refuses the socket.
			b = order.AppendUint16(b, 8)
			b = order.AppendUint16(b, inetReqBytecode)
			b = append(b, inetTestAuto, 4)
			b = order.AppendUint16(b, 8)
		}
		reqs = append(reqs, b)
	}
	return reqs
}

// showRequest returns a request of the families packet, netlink and XDP,
// which have one layout.
func showRequest(family, proto byte, show uint32) []byte {
	b := append([]byte{family, proto}, make([]byte, 6)...)
	b = binary.NativeEndian.AppendUint32(b, show)
	return append(b, make([]byte, 8)...)
}

// diagFields returns the fields that the answers to q have.
func diagFields(q SocketQuery) SocketFields {
	has := SocketQueues | SocketCookie | SocketInode
	switch q.Kind {
	case SocketUnix:
		return has | SocketListen | SocketPeers | SocketMemory | SocketExtended
	case SocketPacket, SocketXDP:
		return has | SocketUser | SocketMemory | SocketExtended | SocketInfo
	case SocketNetlink:
		return has | SocketMemory | SocketExtended
	case SocketVsock:
		// The kernel gives no queues of vsock. ss shows 0 for them.
		return SocketQueues | SocketInode | SocketCookie
	}
	has |= SocketUser | SocketTimers | SocketMemory | SocketInfo | SocketTOS | SocketExtended
	if q.AutoPort {
		has |= SocketAutoPort
	}
	return has
}

// DecodeSocketDump returns the sockets of the kind kind in b, the messages of
// sock_diag one after another with their headers, as the kernel sends them
// and as ss -D writes them. It stops at the message that ends a dump, and
// done says that b has one. It fails with an error of the text errDump for a
// message whose length does not fit.
func DecodeSocketDump(kind SocketKind, b []byte) (sockets []Socket, done bool, err error) {
	for len(b) >= nlHeaderSize {
		size := int(binary.NativeEndian.Uint32(b))
		typ := binary.NativeEndian.Uint16(b[4:])
		if size < nlHeaderSize || size > len(b) {
			return sockets, false, fmt.Errorf("a message of %d bytes in %d: %w", size, len(b), errLayout)
		}
		if typ == nlTypeDone || typ == nlTypeError {
			return sockets, true, nil
		}
		if typ == sockDiagByFamily {
			if s, ok := decodeDiag(kind, b[nlHeaderSize:size]); ok {
				s.Raw = b[:size]
				sockets = append(sockets, s)
			}
		}
		b = b[min(align4(size), len(b)):]
	}
	if len(b) > 0 {
		return sockets, false, fmt.Errorf("%d bytes at the end: %w", len(b), errLayout)
	}
	return sockets, false, nil
}

// decodeDiag reads the body b of an answer for a socket of the kind kind.
func decodeDiag(kind SocketKind, b []byte) (Socket, bool) {
	r := record(b)
	s := Socket{Kind: kind, State: SocketClosed}
	if len(b) < 4 {
		return Socket{}, false
	}
	switch b[0] {
	case diagInet, diagInet6:
		if len(b) < inetDiagSize || !kind.Inet() {
			return Socket{}, false
		}
		decodeInetDiag(&s, r)
	case diagUnix:
		if len(b) < unixDiagSize || kind != SocketUnix {
			return Socket{}, false
		}
		s.Type, s.State = int(b[1]), b[2]
		s.Inode, s.Cookie = uint64(r.u32(4)), diagCookie(r, 8)
		s.Attrs = socketAttrs(b[unixDiagSize:])
		if v, ok := s.Attr(unixDiagName); ok {
			s.Path = unixName(v)
		}
		peer, _ := s.Attr(unixDiagPeer)
		s.PeerInode = uint64(record(peer).u32(0))
		queues, _ := s.Attr(unixDiagRQLen)
		s.RecvQ, s.SendQ = record(queues).u32(0), record(queues).u32(4)
		uid, _ := s.Attr(unixDiagUID)
		s.UID = record(uid).id(0)
	case diagPacket:
		if len(b) < packetDiagSize || kind != SocketPacket {
			return Socket{}, false
		}
		s.Type, s.Protocol = int(b[1]), int(r.u16(2))
		s.Inode, s.Cookie = uint64(r.u32(4)), diagCookie(r, 8)
		s.Attrs = socketAttrs(b[packetDiagSize:])
		info, _ := s.Attr(packetDiagInfo)
		s.Interface = record(info).i32(0)
		s.queueOf(packetDiagMemory)
		uid, _ := s.Attr(packetDiagUID)
		s.UID = record(uid).id(0)
	case diagNetlink:
		if len(b) < netlinkDiagSize || kind != SocketNetlink {
			return Socket{}, false
		}
		s.Type, s.Protocol = int(b[1]), int(b[2])
		if b[3] == netlinkConnected {
			s.State = SocketEstablished
		}
		s.LocalID, s.PeerID, s.PeerPort = r.u32(4), r.u32(8), r.u32(12)
		s.Inode, s.Cookie = uint64(r.u32(16)), diagCookie(r, 20)
		s.Attrs = socketAttrs(b[netlinkDiagSize:])
		s.queueOf(netlinkDiagMem)
	case diagVsock:
		if len(b) < vsockDiagSize || kind != SocketVsock {
			return Socket{}, false
		}
		s.Type, s.State = int(b[1]), b[2]
		s.LocalID, s.LocalPort, s.PeerID, s.PeerPort = r.u32(4), r.u32(8), r.u32(12), r.u32(16)
		s.Inode, s.Cookie = uint64(r.u32(20)), diagCookie(r, 24)
	case diagXDP:
		if len(b) < xdpDiagSize || kind != SocketXDP {
			return Socket{}, false
		}
		s.Type = int(b[1])
		s.Inode, s.Cookie = uint64(r.u32(4)), diagCookie(r, 8)
		s.Attrs = socketAttrs(b[xdpDiagSize:])
		info, _ := s.Attr(xdpDiagInfo)
		s.Interface, s.LocalPort = record(info).i32(0), record(info).u32(4)
		s.queueOf(xdpDiagMemory)
		uid, _ := s.Attr(xdpDiagUID)
		s.UID = record(uid).id(0)
	default:
		return Socket{}, false
	}
	return s, true
}

// decodeInetDiag reads a struct inet_diag_msg and its attributes into s.
func decodeInetDiag(s *Socket, r record) {
	s.Family, s.Type = 4, SocketStream
	size := 4
	if r[0] == diagInet6 {
		s.Family, size = 6, 16
	}
	s.State, s.Timer, s.Retrans = r[1], r[2], uint32(r[3])
	local, _ := netip.AddrFromSlice(r[8 : 8+size])
	peer, _ := netip.AddrFromSlice(r[24 : 24+size])
	s.Local = netip.AddrPortFrom(local, binary.BigEndian.Uint16(r[4:]))
	s.Peer = netip.AddrPortFrom(peer, binary.BigEndian.Uint16(r[6:]))
	s.Interface, s.Cookie = r.i32(40), diagCookie(r, 44)
	s.Expires, s.RecvQ, s.SendQ = r.u32(52), r.u32(56), r.u32(60)
	s.UID, s.Inode = r.id(64), uint64(r.u32(68))
	s.Attrs = socketAttrs(r[inetDiagSize:])
	s.Protocol = inetProtocols[s.Kind]
	switch s.Kind {
	case SocketUDP, SocketUDPLite:
		s.Type = SocketDgram
	case SocketRaw:
		// The kernel gives the protocol of a raw socket as its port, and in
		// an attribute.
		s.Type, s.Protocol = SocketRawType, int(s.Local.Port())
		if v, ok := s.Attr(inetDiagProtocol); ok && len(v) > 0 {
			s.Protocol = int(v[0])
		}
	}
}

// queueOf sets the queues of s from the attribute typ, which holds the memory
// of the socket: the bytes to read are the word 0, and the bytes to send the
// word 2.
func (s *Socket) queueOf(typ uint16) {
	v, _ := s.Attr(typ)
	s.RecvQ, s.SendQ = record(v).u32(0), record(v).u32(8)
}

// diagCookie returns the cookie of a socket, two words of 32 bits at the
// offset off, with the low word first.
func diagCookie(r record, off int) uint64 {
	return uint64(r.u32(off)) | uint64(r.u32(off+4))<<32
}

// unixName returns the name of a socket of the kind unix. A name that no file
// has starts with a NUL, and the NULs in it count. The path of a file ends at
// its first NUL.
func unixName(v []byte) string {
	if len(v) > 0 && v[0] == 0 {
		return string(v)
	}
	return cText(v)
}

// socketAttrs splits b into its attributes.
func socketAttrs(b []byte) []SocketAttr {
	var out []SocketAttr
	for len(b) >= 4 {
		size := int(binary.NativeEndian.Uint16(b))
		typ := binary.NativeEndian.Uint16(b[2:]) & 0x3fff
		if size < 4 || size > len(b) {
			break
		}
		out = append(out, SocketAttr{Type: typ, Value: b[4:size:size]})
		b = b[min(align4(size), len(b)):]
	}
	return out
}

// SocketAttrs splits b, the value of an attribute that holds attributes, such
// as INET_DIAG_ULP_INFO, into them.
func SocketAttrs(b []byte) []SocketAttr {
	return socketAttrs(b)
}

// align4 rounds n up to a multiple of 4.
func align4(n int) int {
	return (n + 3) &^ 3
}
