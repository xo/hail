package applet

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"strconv"
	"strings"
)

// ProcSockets is a [SocketTable] over the files of /proc/net that the part
// Procs of a host gives. Linux uses it where netlink does not answer, and for
// netstat. A test gives it a file system in memory.
type ProcSockets struct {
	Procs Procs
}

// unixAccept is the flag __SO_ACCEPTCON of /proc/net/unix: the socket
// listens.
const unixAccept = 0x10000

// procSocketFields are the fields that the tables of /proc/net have for the
// kinds with addresses of IP.
const procSocketFields = SocketQueues | SocketUser | SocketInode | SocketTimers

// ListSockets reads the files of /proc/net that hold the sockets of q. A
// family whose file is not there has no sockets. When neither file is there,
// the error wraps errors.ErrUnsupported.
func (p *ProcSockets) ListSockets(ctx context.Context, q SocketQuery) (*SocketList, error) {
	list := &SocketList{Has: procSocketFields}
	switch q.Kind {
	case SocketTCP, SocketUDP, SocketUDPLite, SocketRaw, SocketICMP:
		missing := 0
		families := q.families()
		for _, family := range families {
			name := "net/" + q.Kind.String()
			if family == 6 {
				name += "6"
			}
			err := p.table(ctx, list, name, 1, func(line string) (Socket, bool) {
				return parseInetSocket(q.Kind, family, line)
			}, q)
			if errors.Is(err, fs.ErrNotExist) {
				missing++
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		if missing == len(families) {
			return nil, errSocketKind(q.Kind)
		}
		return list, nil
	case SocketSCTP:
		return p.sctp(ctx, list, q)
	case SocketUnix:
		list.Has = SocketInode | SocketListen
		return p.one(ctx, list, "net/unix", parseUnixSocket, q)
	case SocketPacket:
		list.Has = SocketQueues | SocketUser | SocketInode
		return p.one(ctx, list, "net/packet", parsePacketSocket, q)
	case SocketNetlink:
		list.Has = SocketQueues | SocketInode
		return p.one(ctx, list, "net/netlink", parseNetlinkSocket, q)
	}
	return nil, errSocketKind(q.Kind)
}

// one reads the one table name, which has a line of titles.
func (p *ProcSockets) one(ctx context.Context, list *SocketList, name string, parse func(string) (Socket, bool), q SocketQuery) (*SocketList, error) {
	err := p.table(ctx, list, name, 1, parse, q)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errSocketKind(q.Kind)
	}
	if err != nil {
		return nil, err
	}
	return list, nil
}

// table reads the file name of /proc, skips titles lines, and adds the socket
// that parse finds in each other line to list, when q asks for it.
func (p *ProcSockets) table(ctx context.Context, list *SocketList, name string, titles int, parse func(string) (Socket, bool), q SocketQuery) error {
	if p.Procs == nil {
		return fmt.Errorf("/proc/%s: %w", name, unsupported)
	}
	buf, err := p.Procs.ReadFile(0, name)
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(bytes.NewReader(buf))
	sc.Buffer(nil, 1<<20)
	for n := 0; sc.Scan(); n++ {
		if n < titles {
			continue
		}
		if n%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		s, ok := parse(sc.Text())
		if !ok {
			list.Malformed++
			continue
		}
		s.Kind = q.Kind
		if q.match(s.State) {
			list.Sockets = append(list.Sockets, s)
		}
	}
	return sc.Err()
}

// hexPair reads two numbers in base 16 that a colon joins, such as an address
// and a port, or the bytes of two queues.
func hexPair(s string) (a string, b uint32, ok bool) {
	a, rest, found := strings.Cut(s, ":")
	v, err := strconv.ParseUint(rest, 16, 32)
	return a, uint32(v), found && err == nil
}

// procAddr reads an address of /proc/net: 8 or 32 digits in base 16, which
// hold words of 32 bits in the order of the host.
func procAddr(s string) (netip.Addr, bool) {
	var b [16]byte
	if len(s) != 8 && len(s) != 32 {
		return netip.Addr{}, false
	}
	for i := 0; i < len(s); i += 8 {
		v, err := strconv.ParseUint(s[i:i+8], 16, 32)
		if err != nil {
			return netip.Addr{}, false
		}
		binary.NativeEndian.PutUint32(b[i/2:], uint32(v))
	}
	return netip.AddrFromSlice(b[:len(s)/2])
}

// procAddrPort reads an address and a port of /proc/net for the family
// family.
func procAddrPort(s string, family int) (netip.AddrPort, bool) {
	text, port, ok := hexPair(s)
	a, good := procAddr(text)
	if !ok || !good || port > 0xffff || a.Is4() != (family == 4) {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(a, uint16(port)), true
}

// jiffy is the length of a clock tick that /proc counts in, in milliseconds.
const jiffy = 10

// parseInetSocket reads a line of /proc/net/tcp, or of the files of UDP and of
// raw sockets, which have the same fields. Fields after the inode are not
// read, and a line of a raw socket has its protocol as the local port.
func parseInetSocket(kind SocketKind, family int, line string) (Socket, bool) {
	f := strings.Fields(line)
	if len(f) < 9 {
		return Socket{}, false
	}
	s := Socket{Family: family, Type: SocketStream, Protocol: 6}
	switch kind {
	case SocketUDP:
		s.Type, s.Protocol = SocketDgram, 17
	case SocketUDPLite:
		s.Type, s.Protocol = SocketDgram, 136
	case SocketRaw:
		s.Type = SocketRawType
	case SocketICMP:
		s.Type, s.Protocol = SocketDgram, 1
	}
	var ok [6]bool
	s.Local, ok[0] = procAddrPort(f[1], family)
	s.Peer, ok[1] = procAddrPort(f[2], family)
	state, err := strconv.ParseUint(f[3], 16, 8)
	s.State = uint8(state)
	send, recv, good := hexPair(f[4])
	tx, err2 := strconv.ParseUint(send, 16, 32)
	s.SendQ, s.RecvQ = uint32(tx), recv
	timer, when, good2 := hexPair(f[5])
	kindOfTimer, err3 := strconv.ParseUint(timer, 16, 8)
	s.Timer = uint8(kindOfTimer)
	s.Expires = uint32(min(uint64(when)*jiffy, 1<<32-1))
	retrans, err4 := strconv.ParseUint(f[6], 16, 32)
	s.Retrans = uint32(retrans)
	uid, err5 := strconv.ParseUint(f[7], 10, 32)
	s.UID = int(uid)
	probes, err6 := strconv.ParseUint(f[8], 10, 32)
	s.Probes = uint32(probes)
	if len(f) > 9 {
		s.Inode, _ = strconv.ParseUint(f[9], 10, 64)
	}
	if kind == SocketRaw {
		s.Protocol = int(s.Local.Port())
	}
	return s, ok[0] && ok[1] && good && good2 && cmp.Or(err, err2, err3, err4, err5, err6) == nil
}

// parseUnixSocket reads a line of /proc/net/unix. The state of the kernel is
// one of SS_FREE, SS_UNCONNECTED, SS_CONNECTING, SS_CONNECTED and
// SS_DISCONNECTING. A name that no file has starts with an @, which stands
// for a NUL.
func parseUnixSocket(line string) (Socket, bool) {
	f := strings.Fields(line)
	if len(f) < 7 {
		return Socket{}, false
	}
	var v [5]uint64
	for i := range v {
		var err error
		if v[i], err = strconv.ParseUint(f[i+1], 16, 32); err != nil {
			return Socket{}, false
		}
	}
	inode, err := strconv.ParseUint(f[6], 10, 64)
	if err != nil {
		return Socket{}, false
	}
	s := Socket{Address: kernelAddress(strings.TrimSuffix(f[0], ":")), RefCount: uint32(v[0]), Protocol: int(v[1]), Flags: uint32(v[2]), Type: int(v[3]), Inode: inode}
	// The low bits keep the state of the kernel, for netstat.
	s.LocalPort = uint32(v[4])
	switch {
	case s.Flags&unixAccept != 0:
		s.State = SocketListening
	case v[4] == 2:
		s.State = SocketSynSent
	case v[4] == 3:
		s.State = SocketEstablished
	default:
		s.State = SocketClosed
	}
	if len(f) > 7 {
		// The name goes from its first byte to the end of the line, with the
		// spaces that it has. The inode ends one space before it.
		_, rest, _ := strings.Cut(line, " "+f[5]+" ")
		_, name, _ := strings.Cut(strings.TrimLeft(rest, " "), " ")
		s.Path = name
		if strings.HasPrefix(name, "@") {
			s.Path = "\x00" + strings.ReplaceAll(name[1:], "@", "\x00")
		}
	}
	return s, true
}

// parsePacketSocket reads a line of /proc/net/packet: the pointer, the count
// of users, the type, the protocol, the interface, whether it runs, the
// memory, the user and the inode.
func parsePacketSocket(line string) (Socket, bool) {
	f := strings.Fields(line)
	if len(f) < 9 {
		return Socket{}, false
	}
	typ, err1 := strconv.Atoi(f[2])
	proto, err2 := strconv.ParseUint(f[3], 16, 16)
	dev, err3 := strconv.Atoi(f[4])
	mem, err4 := strconv.ParseUint(f[6], 10, 32)
	uid, err5 := strconv.ParseUint(f[7], 10, 32)
	inode, err6 := strconv.ParseUint(f[8], 10, 64)
	s := Socket{Type: typ, Protocol: int(proto), Interface: dev, RecvQ: uint32(mem), UID: int(uid), Inode: inode, State: SocketClosed}
	return s, cmp.Or(err1, err2, err3, err4, err5, err6) == nil
}

// parseNetlinkSocket reads a line of /proc/net/netlink: the pointer, the
// protocol, the port, the groups, the memory of the two queues, whether a
// dump runs, the locks, the drops and the inode.
func parseNetlinkSocket(line string) (Socket, bool) {
	f := strings.Fields(line)
	if len(f) < 10 {
		return Socket{}, false
	}
	proto, err1 := strconv.Atoi(f[1])
	port, err2 := strconv.ParseInt(f[2], 10, 64)
	groups, err6 := strconv.ParseUint(f[3], 16, 32)
	rmem, err3 := strconv.ParseUint(f[4], 10, 32)
	wmem, err4 := strconv.ParseUint(f[5], 10, 32)
	inode, err5 := strconv.ParseUint(f[9], 10, 64)
	s := Socket{Type: SocketRawType, Protocol: proto, LocalID: uint32(port), Groups: uint32(groups), RecvQ: uint32(rmem), SendQ: uint32(wmem), Inode: inode, State: SocketClosed}
	return s, cmp.Or(err1, err2, err3, err4, err5, err6) == nil
}

// sctp reads the end points and the associations of SCTP. The state of an
// association is the state of its socket, as the file gives it.
func (p *ProcSockets) sctp(ctx context.Context, list *SocketList, q SocketQuery) (*SocketList, error) {
	list.Has = SocketQueues | SocketUser | SocketInode
	want := func(s Socket) bool { return q.Family == 0 || s.Family == q.Family }
	for i, parse := range []func(string) (Socket, bool){parseSCTPEndpoint, parseSCTPAssociation} {
		name := [...]string{"net/sctp/eps", "net/sctp/assocs"}[i]
		err := p.table(ctx, list, name, 1, parse, q)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errSocketKind(q.Kind)
		}
		if err != nil {
			return nil, err
		}
	}
	kept := list.Sockets[:0]
	for _, s := range list.Sockets {
		if want(s) {
			kept = append(kept, s)
		}
	}
	list.Sockets = kept
	return list, nil
}

// parseSCTPEndpoint reads a line of /proc/net/sctp/eps: the pointers of the
// end point and the socket, the style, the state of the socket, the bucket,
// the port, the user, the inode and the addresses.
func parseSCTPEndpoint(line string) (Socket, bool) {
	f := strings.Fields(line)
	if len(f) < 8 {
		return Socket{}, false
	}
	state, err1 := strconv.ParseUint(f[3], 10, 8)
	port, err2 := strconv.ParseUint(f[5], 10, 16)
	uid, err3 := strconv.ParseUint(f[6], 10, 32)
	inode, err4 := strconv.ParseUint(f[7], 10, 64)
	s := Socket{Type: SocketStream, Protocol: 132, State: uint8(state), UID: int(uid), Inode: inode, Address: kernelAddress(f[0])}
	s.Locals = sctpAddrs(f[8:])
	s.Local = netip.AddrPortFrom(firstAddr(s.Locals), uint16(port))
	s.Family = addrFamily(s.Local.Addr())
	return s, cmp.Or(err1, err2, err3, err4) == nil
}

// parseSCTPAssociation reads a line of /proc/net/sctp/assocs. The fields up
// to the port of the peer are fixed. The addresses follow, with <-> between
// those of the two ends.
func parseSCTPAssociation(line string) (Socket, bool) {
	f := strings.Fields(line)
	if len(f) < 13 {
		return Socket{}, false
	}
	state, err1 := strconv.ParseUint(f[3], 10, 8)
	tx, err2 := strconv.ParseUint(f[7], 10, 32)
	rx, err3 := strconv.ParseUint(f[8], 10, 32)
	uid, err4 := strconv.ParseUint(f[9], 10, 32)
	inode, err5 := strconv.ParseUint(f[10], 10, 64)
	lport, err6 := strconv.ParseUint(f[11], 10, 16)
	rport, err7 := strconv.ParseUint(f[12], 10, 16)
	id, err8 := strconv.ParseUint(f[6], 10, 32)
	s := Socket{Type: SocketStream, Protocol: 132, State: uint8(state), SendQ: uint32(tx), RecvQ: uint32(rx), UID: int(uid), Inode: inode, Address: kernelAddress(f[0]), ID: uint32(id)}
	rest := f[13:]
	split := len(rest)
	for i, w := range rest {
		if w == "<->" {
			split = i
			break
		}
	}
	s.Locals = sctpAddrs(rest[:split])
	s.Peers = sctpAddrs(rest[min(split+1, len(rest)):])
	s.Local = netip.AddrPortFrom(firstAddr(s.Locals), uint16(lport))
	s.Peer = netip.AddrPortFrom(firstAddr(s.Peers), uint16(rport))
	s.Family = addrFamily(s.Local.Addr())
	return s, len(s.Peers) > 0 && cmp.Or(err1, err2, err3, err4, err5, err6, err7, err8) == nil
}

// kernelAddress reads an address of the kernel, or returns 0.
func kernelAddress(s string) uint64 {
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0
	}
	return v
}

// sctpAddrs reads the addresses at the start of words. The kernel marks the
// main address of a peer with a *.
func sctpAddrs(words []string) []netip.Addr {
	var addrs []netip.Addr
	for _, w := range words {
		a, err := netip.ParseAddr(strings.TrimPrefix(w, "*"))
		if err != nil {
			break
		}
		addrs = append(addrs, a)
	}
	return addrs
}

// firstAddr returns the first address of addrs, or the zero address of IPv4.
func firstAddr(addrs []netip.Addr) netip.Addr {
	if len(addrs) > 0 {
		return addrs[0]
	}
	return netip.IPv4Unspecified()
}

// addrFamily returns 4 or 6 for the address a.
func addrFamily(a netip.Addr) int {
	if a.Is4() {
		return 4
	}
	return 6
}
