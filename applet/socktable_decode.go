package applet

import (
	"encoding/binary"
	"fmt"
	"net/netip"
)

// This file reads the tables of sockets of macOS, FreeBSD, NetBSD, OpenBSD
// and Windows. It builds on every system, so that a test on Linux checks the
// layouts. The offsets are those of the 64-bit systems, amd64 and arm64,
// which have the same layouts. The headers of each system give them.

// The values that the systems share.
const (
	bsdAcceptConn  = 0x2 // SO_ACCEPTCONN
	bsdIsConnected = 0x2 // SS_ISCONNECTED
	bsdVflag4      = 0x1 // INP_IPV4
	bsdVflag6      = 0x2 // INP_IPV6
	dtypeSocket    = 2   // DTYPE_SOCKET
	afInet         = 2
	bsdInet6       = 24 // AF_INET6 of NetBSD and OpenBSD
)

// inetDiagV6Only is the attribute INET_DIAG_SKV6ONLY. The readers of the
// other systems add it, so that ss can tell a socket that takes IPv4 also.
const inetDiagV6Only = 11

// bsdTCPStates are the states of <netinet/tcp_fsm.h>, which macOS and the BSD
// systems share, as states of Linux.
var bsdTCPStates = [...]uint8{
	SocketClosed, SocketListening, SocketSynSent, SocketSynRecv, SocketEstablished, SocketCloseWait,
	SocketFinWait1, SocketClosing, SocketLastAck, SocketFinWait2, SocketTimeWait,
}

// windowsTCPStates are the states MIB_TCP_STATE_* of Windows, from 1, as
// states of Linux.
var windowsTCPStates = [...]uint8{
	SocketClosed, SocketClosed, SocketListening, SocketSynSent, SocketSynRecv, SocketEstablished, SocketFinWait1,
	SocketFinWait2, SocketCloseWait, SocketClosing, SocketLastAck, SocketTimeWait, SocketClosed,
}

// stateOf returns the entry n of table, or SocketClosed.
func stateOf(table []uint8, n uint32) uint8 {
	if uint64(n) < uint64(len(table)) {
		return table[n]
	}
	return SocketClosed
}

// peerState returns the state of a socket without a protocol state: connected
// says that it has a peer.
func peerState(connected bool) uint8 {
	if connected {
		return SocketEstablished
	}
	return SocketClosed
}

// inetTypes sets the type and the protocol of s from its kind.
func (s *Socket) inetTypes() {
	s.Type, s.Protocol = SocketStream, inetProtocols[s.Kind]
	switch s.Kind {
	case SocketUDP:
		s.Type = SocketDgram
	case SocketRaw:
		s.Type = SocketRawType
	}
}

// addrPair sets the addresses of s from the 16 bytes of each that a structure
// of inpcb holds, and the ports in network order. vflag says which families
// the socket takes. An address of IPv4 is in the last 4 bytes.
func (s *Socket) addrPair(local, peer []byte, lport, fport []byte, vflag uint8) {
	s.Family = 4
	if vflag&bsdVflag6 != 0 {
		s.Family = 6
		only := byte(1)
		if vflag&bsdVflag4 != 0 {
			only = 0
		}
		s.Attrs = append(s.Attrs, SocketAttr{Type: inetDiagV6Only, Value: []byte{only}})
	} else if len(local) == 16 && len(peer) == 16 {
		local, peer = local[12:], peer[12:]
	}
	s.Local, s.Peer = netAddrPort(local, lport), netAddrPort(peer, fport)
}

// netAddrPort returns the address addr with the port of 2 bytes in network
// order. macOS and the BSD systems can hold the interface of a link-local
// address in its bytes 2 and 3. It becomes the zone.
func netAddrPort(addr, port []byte) netip.AddrPort {
	a, ok := netip.AddrFromSlice(addr)
	if !ok || len(port) < 2 {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(a, binary.BigEndian.Uint16(port))
}

// clearEmbeddedZone takes the index of the interface out of the bytes 2 and 3
// of the link-local addresses of s, where the BSD kernels keep it, and puts
// it in Interface.
func (s *Socket) clearEmbeddedZone() {
	for _, p := range []*netip.AddrPort{&s.Local, &s.Peer} {
		a := p.Addr()
		if !a.IsLinkLocalUnicast() || !a.Is6() {
			continue
		}
		b := a.As16()
		if zone := int(b[2])<<8 | int(b[3]); zone != 0 {
			s.Interface = zone
			b[2], b[3] = 0, 0
			*p = netip.AddrPortFrom(netip.AddrFrom16(b), p.Port())
		}
	}
}

// sockaddrUnix returns the path of the struct sockaddr_un b, whose first byte
// is its length.
func sockaddrUnix(b []byte) string {
	if len(b) < 2 || b[0] < 2 {
		return ""
	}
	return cText(b[2:max(2, min(int(b[0]), len(b)))])
}

// The kinds of the items of a table pcblist_n of macOS, and their least
// sizes.
const (
	macItemSocket  = 0x001 // XSO_SOCKET
	macItemRecvBuf = 0x002 // XSO_RCVBUF
	macItemSendBuf = 0x004 // XSO_SNDBUF
	macItemInet    = 0x010 // XSO_INPCB
	macItemTCP     = 0x020 // XSO_TCPCB
	macItemUnix    = 0x200 // XSO_UNPCB

	macGenSize    = 24
	macSocketSize = 72
	macBufSize    = 16
	macInetSize   = 80
	macTCPSize    = 44
	macUnixSize   = 588
)

// decodeMacSockets reads a table pcblist_n of macOS for the kind kind. The
// table starts with a struct xinpgen. Items follow, each with its length and
// its kind, and each at a multiple of 8 bytes. A socket is an item of the
// protocol and the items after it. A struct xinpgen ends the table.
func decodeMacSockets(kind SocketKind, b []byte) ([]Socket, error) {
	r := record(b)
	if len(b) == 0 {
		return nil, nil
	}
	head := int(r.u32(0))
	if head < macGenSize || head > len(b) {
		return nil, fmt.Errorf("xinpgen of %d bytes: %w", head, errLayout)
	}
	first := uint32(macItemInet)
	if kind == SocketUnix {
		first = macItemUnix
	}
	var out []Socket
	for off := align8(head); off+8 <= len(b); {
		size, item := int(r.u32(off)), r.u32(off+4)
		if size == head && size == macGenSize {
			break
		}
		if size < 8 || size > len(b)-off {
			return nil, fmt.Errorf("an item of %d bytes: %w", size, errLayout)
		}
		it := record(b[off : off+size])
		off += align8(size)
		if item == first {
			s := Socket{Kind: kind, State: SocketClosed}
			switch {
			case item == macItemInet && size >= macInetSize:
				s.inetTypes()
				s.addrPair(it.at(64, 16), it.at(48, 16), it.at(18, 2), it.at(16, 2), it.u8(44))
				if kind == SocketRaw {
					s.Protocol = int(it.u8(46))
				}
				s.clearEmbeddedZone()
				if kind != SocketTCP {
					s.State = peerState(!s.Peer.Addr().IsUnspecified())
				}
			case item == macItemUnix && size >= macUnixSize:
				s.Cookie = it.u64(8)
				s.Path = sockaddrUnix(it.at(76, 256))
				s.State = peerState(it.u64(32) != 0)
			default:
				return nil, fmt.Errorf("a pcb of %d bytes: %w", size, errLayout)
			}
			out = append(out, s)
			continue
		}
		if len(out) == 0 {
			continue
		}
		s := &out[len(out)-1]
		switch item {
		case macItemSocket:
			if size < macSocketSize {
				return nil, fmt.Errorf("xsocket_n of %d bytes: %w", size, errLayout)
			}
			if kind == SocketUnix {
				s.Type = int(it.u16(16))
			}
			s.UID = it.id(64)
			if pid := it.i32(68); pid > 0 {
				s.Owners = []SocketOwner{{PID: pid, FD: -1}}
			}
			if it.u32(20)&bsdAcceptConn != 0 {
				// The queues of a socket that listens hold connections.
				s.State = SocketListening
				s.RecvQ, s.SendQ = uint32(it.u16(44)), uint32(it.u16(48))
			}
		case macItemRecvBuf:
			if size >= macBufSize && s.State != SocketListening {
				s.RecvQ = it.u32(8)
			}
		case macItemSendBuf:
			if size >= macBufSize && s.State != SocketListening {
				s.SendQ = it.u32(8)
			}
		case macItemTCP:
			if size >= macTCPSize {
				s.State = stateOf(bsdTCPStates[:], it.u32(36))
			}
		}
	}
	return out, nil
}

// align8 rounds n up to a multiple of 8.
func align8(n int) int {
	return (n + 7) &^ 7
}

// The layouts of FreeBSD 13, 14 and 15.
const (
	fbsdSocketSize = 240 // struct xsocket
	fbsdInetSize   = 400 // struct xinpcb
	fbsdTCPSize    = 744 // struct xtcpcb
	fbsdUnixSize   = 904 // struct xunpcb
	fbsdFileSize   = 128 // struct xfile
)

// decodeFreeBSDSockets reads a table pcblist of FreeBSD for the kind kind. A
// record is a struct xtcpcb for TCP, a struct xunpcb for the kind unix, and a
// struct xinpcb for the others. Each starts with its length. The table starts
// and ends with a struct xinpgen or xunpgen, which is smaller.
func decodeFreeBSDSockets(kind SocketKind, b []byte) ([]Socket, error) {
	r := record(b)
	if len(b) == 0 {
		return nil, nil
	}
	want, inp, sock := fbsdInetSize, 0, 8
	switch kind {
	case SocketTCP:
		want, inp, sock = fbsdTCPSize, 8, 16
	case SocketUnix:
		want, sock = fbsdUnixSize, 664
	}
	head := r.u64(0)
	if head < 32 || head > uint64(len(b)) {
		return nil, fmt.Errorf("xinpgen of %d bytes: %w", head, errLayout)
	}
	var out []Socket
	for off := int(head); off < len(b); off += want {
		size := r.u64(off)
		if size == head {
			break
		}
		if size != uint64(want) || want > len(b)-off {
			return nil, fmt.Errorf("a pcb of %d bytes: %w", size, errLayout)
		}
		rec := record(b[off : off+want])
		so := record(rec[sock : sock+fbsdSocketSize])
		s := Socket{Kind: kind, State: SocketClosed}
		if kind == SocketUnix {
			s.Path = sockaddrUnix(rec.at(152, 256))
			s.State = peerState(rec.u64(24) != 0)
			s.Type = int(so.u16(156))
		} else {
			p := rec[inp:]
			s.inetTypes()
			s.addrPair(p.at(272, 16), p.at(256, 16), p.at(254, 2), p.at(252, 2), p.u8(392))
			s.clearEmbeddedZone()
			switch kind {
			case SocketTCP:
				s.State = stateOf(bsdTCPStates[:], rec.u32(568))
			case SocketRaw:
				s.Protocol = int(p.u8(394))
				fallthrough
			default:
				s.State = peerState(!s.Peer.Addr().IsUnspecified())
			}
		}
		s.Cookie = so.u64(8)
		s.UID = so.id(120)
		s.RecvQ, s.SendQ = so.u32(168), so.u32(204)
		if so.u16(158)&bsdAcceptConn != 0 {
			s.State = SocketListening
			s.RecvQ, s.SendQ = so.u32(104), so.u32(112)
		}
		out = append(out, s)
	}
	return out, nil
}

// decodeFreeBSDSocketFiles returns the processes that have each socket, by the
// address of the socket, from the table kern.file.
func decodeFreeBSDSocketFiles(b []byte) (map[uint64][]SocketOwner, error) {
	r := record(b)
	owners := make(map[uint64][]SocketOwner)
	for off := 0; off < len(b); off += fbsdFileSize {
		if size := r.u64(off); size != fbsdFileSize || fbsdFileSize > len(b)-off {
			return nil, fmt.Errorf("xfile of %d bytes: %w", size, errLayout)
		}
		if data := r.u64(off + 56); r.u16(off+32) == dtypeSocket && data != 0 {
			owners[data] = append(owners[data], SocketOwner{PID: r.i32(off + 8), FD: r.i32(off + 16)})
		}
	}
	return owners, nil
}

// addOwners gives each socket the processes that owners has for its cookie,
// the address of the socket in the kernel. A kernel that hides the addresses
// from a user gives 0 for each.
func addOwners(sockets []Socket, owners map[uint64][]SocketOwner) {
	for i := range sockets {
		if c := sockets[i].Cookie; c != 0 {
			sockets[i].Owners = owners[c]
		}
	}
}

// The layouts of NetBSD.
const (
	nbsdPCBSize  = 640 // struct kinfo_pcb
	nbsdFileSize = 120 // struct kinfo_file
	// nbsdConnected is INP_CONNECTED. Below it, the address of the peer is
	// not set.
	nbsdConnected = 2
)

// decodeNetBSDSockets reads the array of struct kinfo_pcb of a table pcblist
// of NetBSD. The structure does not say who owns a socket, and not whether a
// socket of the kind unix listens.
func decodeNetBSDSockets(kind SocketKind, b []byte) ([]Socket, error) {
	if len(b)%nbsdPCBSize != 0 {
		return nil, fmt.Errorf("a table of %d bytes of kinfo_pcb: %w", len(b), errLayout)
	}
	out := make([]Socket, 0, len(b)/nbsdPCBSize)
	for ; len(b) > 0; b = b[nbsdPCBSize:] {
		r := record(b[:nbsdPCBSize])
		s := Socket{Kind: kind, State: SocketClosed, Cookie: r.u64(16)}
		s.RecvQ, s.SendQ = uint32(r.u64(56)), uint32(r.u64(64))
		if kind == SocketUnix {
			s.Type = r.i32(28)
			s.Path = sockaddrUnix(r.at(72, 264))
			s.State = peerState(r.u32(40)&bsdIsConnected != 0)
			out = append(out, s)
			continue
		}
		s.inetTypes()
		if kind == SocketRaw {
			s.Protocol = r.i32(32)
		}
		s.Local = sockaddrInet(r.at(72, 28))
		s.Family = 4
		if r.u32(24) == bsdInet6 {
			s.Family = 6
		}
		s.Peer = zeroPeer(s.Family)
		if r.u32(44) >= nbsdConnected {
			if p := sockaddrInet(r.at(336, 28)); p.IsValid() {
				s.Peer = p
			}
		}
		if !s.Local.IsValid() {
			s.Local = zeroPeer(s.Family)
		}
		s.clearEmbeddedZone()
		if kind == SocketTCP {
			s.State = stateOf(bsdTCPStates[:], r.u32(48))
		} else {
			s.State = peerState(!s.Peer.Addr().IsUnspecified())
		}
		out = append(out, s)
	}
	return out, nil
}

// sockaddrInet returns the address in b, a struct sockaddr_in or sockaddr_in6
// of a BSD system.
func sockaddrInet(b []byte) netip.AddrPort {
	if len(b) < 24 {
		return netip.AddrPort{}
	}
	switch b[1] {
	case afInet:
		return netAddrPort(b[4:8], b[2:4])
	case bsdInet6:
		return netAddrPort(b[8:24], b[2:4])
	}
	return netip.AddrPort{}
}

// zeroPeer returns the address and the port 0 of the family family.
func zeroPeer(family int) netip.AddrPort {
	if family == 6 {
		return netip.AddrPortFrom(netip.IPv6Unspecified(), 0)
	}
	return netip.AddrPortFrom(netip.IPv4Unspecified(), 0)
}

// decodeNetBSDSocketFiles returns the processes that have each socket, by the
// address of the socket, from the table kern.file2 by process.
func decodeNetBSDSocketFiles(b []byte) (map[uint64][]SocketOwner, error) {
	if len(b)%nbsdFileSize != 0 {
		return nil, fmt.Errorf("a table of %d bytes of kinfo_file: %w", len(b), errLayout)
	}
	owners := make(map[uint64][]SocketOwner)
	for ; len(b) > 0; b = b[nbsdFileSize:] {
		r := record(b[:nbsdFileSize])
		if data := r.u64(64); r.u32(16) == dtypeSocket && data != 0 {
			owners[data] = append(owners[data], SocketOwner{PID: r.i32(104), FD: r.i32(108)})
		}
	}
	return owners, nil
}

// obsdFileSize is the part of struct kinfo_file of OpenBSD up to its field
// t_state, which hail asks for. The kernel cuts the structure at the size of
// the caller, so a field that a release adds at the end does not matter.
const obsdFileSize = 600

// decodeOpenBSDSockets reads the array of struct kinfo_file of kern.file, and
// returns its sockets of the kind kind. The kernel does not say whether a
// socket of the kind unix listens. A table by process names the process.
func decodeOpenBSDSockets(kind SocketKind, b []byte) ([]Socket, error) {
	if len(b)%obsdFileSize != 0 {
		return nil, fmt.Errorf("a table of %d bytes of kinfo_file: %w", len(b), errLayout)
	}
	var out []Socket
	for ; len(b) > 0; b = b[obsdFileSize:] {
		r := record(b[:obsdFileSize])
		family, typ, proto := r.u32(292), r.u16(272), r.u32(288)
		s := Socket{Kind: kind, State: SocketClosed, UID: -1, Cookie: r.u64(280)}
		s.RecvQ, s.SendQ = uint32(r.u64(448)), uint32(r.u64(456))
		if s.Cookie == 1<<64-1 {
			// The kernel hides the address of the socket from this user.
			s.Cookie = 0
		}
		if r.u32(16) != dtypeSocket {
			continue
		}
		switch {
		case kind == SocketUnix:
			if family != diagUnix {
				continue
			}
			s.Type, s.Path = int(typ), r.text(488, 104)
			s.State = peerState(r.u32(276)&bsdIsConnected != 0)
		case family != afInet && family != bsdInet6,
			kind == SocketTCP && proto != 6,
			kind == SocketUDP && (typ != SocketDgram || proto != 17),
			kind == SocketRaw && typ != SocketRawType:
			continue
		default:
			s.inetTypes()
			s.Family = 4
			size := 4
			if family == bsdInet6 {
				s.Family, size = 6, 16
			}
			// The kernel puts the ports into fields of 32 bits, as they
			// stand in the pcb, in network order.
			lport := binary.NativeEndian.AppendUint16(nil, uint16(r.u32(304)))
			fport := binary.NativeEndian.AppendUint16(nil, uint16(r.u32(324)))
			s.Local, s.Peer = netAddrPort(r.at(308, size), lport), netAddrPort(r.at(328, size), fport)
			s.clearEmbeddedZone()
			switch kind {
			case SocketTCP:
				s.State = stateOf(bsdTCPStates[:], r.u32(596))
			case SocketRaw:
				s.Protocol = int(r.u32(592))
				s.State = peerState(!s.Peer.Addr().IsUnspecified())
			default:
				s.State = peerState(!s.Peer.Addr().IsUnspecified())
			}
		}
		// The kernel leaves out the user in the table by file.
		if pid := r.i32(376); pid > 0 {
			s.UID = r.id(40)
			s.Owners = []SocketOwner{{PID: pid, FD: r.i32(380), Command: r.text(400, 24)}}
		}
		out = append(out, s)
	}
	return out, nil
}

// joinOwners gives each socket the user and the processes of the same socket
// in owned, a table by process. The addresses in the kernel name a socket. Where the
// kernel hides them, the two ends of a socket with addresses of IP name it,
// unless more than one socket has them.
func joinOwners(sockets, owned []Socket) {
	type key struct {
		cookie      uint64
		local, peer netip.AddrPort
	}
	keyOf := func(s *Socket) (key, bool) {
		if s.Cookie != 0 {
			return key{cookie: s.Cookie}, true
		}
		return key{local: s.Local, peer: s.Peer}, s.Kind.Inet()
	}
	owners, users := make(map[key][]SocketOwner), make(map[key]int)
	for i := range owned {
		if k, ok := keyOf(&owned[i]); ok {
			owners[k] = append(owners[k], owned[i].Owners...)
			users[k] = owned[i].UID
		}
	}
	count := make(map[key]int)
	for i := range sockets {
		k, _ := keyOf(&sockets[i])
		count[k]++
	}
	for i := range sockets {
		if k, ok := keyOf(&sockets[i]); ok && count[k] == 1 {
			sockets[i].Owners = owners[k]
			if uid, ok := users[k]; ok {
				sockets[i].UID = uid
			}
		}
	}
}

// decodeWindowsSockets reads a table MIB_TCPTABLE_OWNER_PID,
// MIB_TCP6TABLE_OWNER_PID, MIB_UDPTABLE_OWNER_PID or MIB_UDP6TABLE_OWNER_PID:
// a count, and the rows. A row of UDP has no peer. Each number has 32 bits,
// and a port has its two bytes in network order at the start.
func decodeWindowsSockets(kind SocketKind, family int, b []byte) ([]Socket, error) {
	if len(b) < 4 {
		return nil, fmt.Errorf("a table of %d bytes: %w", len(b), errLayout)
	}
	// The offsets of the local address, the local port, the peer, its port,
	// the state and the process, and the size of a row.
	var laddr, lport, scope, raddr, rport, state, pid, size int
	tcp := kind == SocketTCP
	switch {
	case tcp && family == 4:
		state, laddr, lport, raddr, rport, pid, size = 0, 4, 8, 12, 16, 20, 24
	case tcp:
		laddr, scope, lport, raddr, rport, state, pid, size = 0, 16, 20, 24, 44, 48, 52, 56
	case family == 4:
		laddr, lport, pid, size = 0, 4, 8, 12
	default:
		laddr, scope, lport, pid, size = 0, 16, 20, 24, 28
	}
	n := int(record(b).u32(0))
	if n > (len(b)-4)/size {
		return nil, fmt.Errorf("%d rows in %d bytes: %w", n, len(b), errLayout)
	}
	out := make([]Socket, 0, n)
	addrSize := 4
	if family == 6 {
		addrSize = 16
	}
	for i := range n {
		r := record(b[4+i*size : 4+(i+1)*size])
		s := Socket{Kind: kind, Family: family, State: SocketClosed, Peer: zeroPeer(family)}
		s.inetTypes()
		s.Local = netAddrPort(r.at(laddr, addrSize), r.at(lport, 2))
		if tcp {
			s.Peer = netAddrPort(r.at(raddr, addrSize), r.at(rport, 2))
			s.State = stateOf(windowsTCPStates[:], r.u32(state))
			if s.State == SocketListening {
				// Windows leaves a value in the port of the peer.
				s.Peer = zeroPeer(family)
			}
		}
		if family == 6 && s.Local.Addr().IsLinkLocalUnicast() {
			s.Interface = r.i32(scope)
		}
		if p := r.i32(pid); p > 0 {
			s.Owners = []SocketOwner{{PID: p, FD: -1}}
		}
		out = append(out, s)
	}
	return out, nil
}

// pickSockets returns the sockets that q asks for.
func pickSockets(sockets []Socket, q SocketQuery) []Socket {
	kept := sockets[:0]
	for _, s := range sockets {
		if q.match(s.State) && (q.Family == 0 || !q.Kind.Inet() || s.Family == q.Family) {
			kept = append(kept, s)
		}
	}
	return kept
}
