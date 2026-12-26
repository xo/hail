package lsof

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// tcpStates are the names of the states of TCP, by their numbers on Linux.
var tcpStates = [...]string{
	applet.SocketEstablished: "ESTABLISHED", applet.SocketSynSent: "SYN_SENT", applet.SocketSynRecv: "SYN_RECV",
	applet.SocketFinWait1: "FIN_WAIT1", applet.SocketFinWait2: "FIN_WAIT2", applet.SocketTimeWait: "TIME_WAIT",
	applet.SocketClosed: "CLOSED", applet.SocketCloseWait: "CLOSE_WAIT", applet.SocketLastAck: "LAST_ACK",
	applet.SocketListening: "LISTEN", applet.SocketClosing: "CLOSING",
}

// socketTypes are the names of the types of a socket.
var socketTypes = map[int]string{
	applet.SocketStream: "STREAM", applet.SocketDgram: "DGRAM", applet.SocketRawType: "RAW", applet.SocketRDM: "RDM",
	applet.SocketSeqpacket: "SEQPACKET", 6: "DCCP", 10: "PACKET",
}

// netlinkNames are the names of the protocols of netlink, as linux/netlink.h
// has them after NETLINK_.
var netlinkNames = map[int]string{
	0: "ROUTE", 1: "UNUSED", 2: "USERSOCK", 3: "FIREWALL", 4: "INET_DIAG", 5: "NFLOG", 6: "XFRM", 7: "SELINUX", 8: "ISCSI", 9: "AUDIT",
	10: "FIB_LOOKUP", 11: "CONNECTOR", 12: "NETFILTER", 13: "IP6_FW", 14: "DNRTMSG", 15: "KOBJECT_UEVENT", 16: "GENERIC",
	18: "SCSITRANSPORT", 19: "ECRYPTFS", 20: "RDMA", 21: "CRYPTO", 22: "SMC",
}

// packetNames are the names of the protocols of a packet socket. They follow
// the names that linux/if_ether.h has after ETH_P_.
var packetNames = map[int]string{
	0x0001: "802.3", 0x0002: "AX25", 0x0003: "ALL", 0x0004: "802.2", 0x0005: "SNAP", 0x0006: "DDCMP", 0x0007: "WAN_PPP",
	0x0008: "PPP MP", 0x0009: "LCLTALK", 0x000c: "CAN", 0x000d: "CANFD", 0x0010: "PPPTALK", 0x0011: "802.2", 0x0015: "MOBITEX",
	0x0016: "CONTROL", 0x0017: "IRDA", 0x0018: "ECONET", 0x0019: "HDLC", 0x001a: "ARCNET", 0x001b: "DSA", 0x001c: "TRAILER",
	0x0060: "LOOP", 0x00f5: "PHONET", 0x00f6: "802154", 0x00f7: "CAIF", 0x00f8: "XDSA", 0x00f9: "MAP", 0x0200: "PUP",
	0x0201: "PUPAT", 0x0800: "IP", 0x0805: "X25", 0x0806: "ARP", 0x08ff: "BPQ", 0x0a00: "I3EPUP", 0x0a01: "I3EPUPA",
	0x22eb: "ERSPAN2", 0x22f0: "TSN", 0x4305: "BATMAN", 0x6000: "DEC", 0x6001: "DNA_DL", 0x6002: "DNA_RC", 0x6003: "DNA_RT",
	0x6004: "LAT", 0x6005: "DIAG", 0x6006: "CUST", 0x6007: "SCA", 0x6558: "TEB", 0x8035: "RARP", 0x809b: "ATALK",
	0x80f3: "AARP", 0x8100: "8021Q", 0x8137: "IPX", 0x86dd: "IPV6", 0x8808: "PAUSE", 0x8809: "SLOW", 0x883e: "WCCP",
	0x8847: "MPLS_UC", 0x8848: "MPLS_MC", 0x884c: "ATMMPOA", 0x8863: "PPP_DIS", 0x8864: "PPP_SES", 0x886c: "LINKCTL",
	0x8884: "ATMFATE", 0x888e: "PAE", 0x88a2: "AOE", 0x88a8: "8021AD", 0x88b5: "802_EX1", 0x88be: "ERSPAN", 0x88c7: "PREAUTH",
	0x88ca: "TIPC", 0x88cc: "LLDP", 0x88e3: "MRP", 0x88e5: "MACSEC", 0x88e7: "8021AH", 0x88f5: "MVRP", 0x88f7: "1588",
	0x88f8: "NCSI", 0x88fb: "PRP", 0x8906: "FCOE", 0x890d: "TDLS", 0x8914: "FIP", 0x8915: "IBOE", 0x8917: "802.21",
	0x892f: "HSR", 0x894f: "NSH", 0x9000: "LOOPBAC", 0x9100: "QINQ1", 0x9200: "QINQ2", 0x9300: "QINQ3", 0xdada: "EDSA",
	0xdadb: "DSAD1Q", 0xed3e: "IFE", 0xfbfb: "AF_IUCV",
}

// socketIndex holds the sockets of the system.
type socketIndex struct {
	byInode map[uint64][]*applet.Socket
	byPID   map[int][]*applet.Socket
	// missing holds the kinds that the system does not list.
	missing []string
}

// indexKinds are the kinds of sockets to read, in the order in which a socket
// takes its description.
var indexKinds = []applet.SocketKind{
	applet.SocketTCP, applet.SocketUDP, applet.SocketUDPLite, applet.SocketUnix, applet.SocketRaw, applet.SocketICMP,
	applet.SocketSCTP, applet.SocketPacket, applet.SocketNetlink,
}

// sockets reads the tables of the sockets, one time for each listing.
func (g *gatherer) sockets(ctx context.Context) *socketIndex {
	if g.table != nil {
		return g.table
	}
	g.table = &socketIndex{byInode: make(map[uint64][]*applet.Socket), byPID: make(map[int][]*applet.Socket)}
	for _, k := range indexKinds {
		if g.o.noInet && k <= applet.SocketUDPLite {
			continue
		}
		q := applet.SocketQuery{Kind: k, Proc: true}
		if k == applet.SocketICMP || k == applet.SocketRaw && g.o.noInet {
			q.Family = 4
		}
		list, err := g.inv.SocketTableOf().ListSockets(ctx, q)
		if err != nil {
			if k == applet.SocketTCP || k == applet.SocketUDP || k == applet.SocketUnix {
				g.table.missing = append(g.table.missing, strings.ToUpper(k.String()))
			}
			continue
		}
		for i := range list.Sockets {
			s := &list.Sockets[i]
			if s.Inode != 0 {
				g.table.byInode[s.Inode] = append(g.table.byInode[s.Inode], s)
			}
			for _, w := range s.Owners {
				g.table.byPID[w.PID] = append(g.table.byPID[w.PID], s)
			}
		}
	}
	return g.table
}

// setSocket sets the details of the open file f, a socket of Linux.
func (g *gatherer) setSocket(ctx context.Context, p *process, f *file) {
	f.kind, f.hasNlink, f.nlink = "sock", false, 0
	list := g.sockets(ctx).byInode[f.inode]
	if len(list) > 0 {
		g.socketInfo(f, list)
		return
	}
	switch name := g.files.SocketProtocol(p.pid, p.tid, f.fd); {
	case g.o.noInet:
		f.path = "can't identify protocol (-X specified)"
	case name == "":
		f.path = "can't identify protocol"
	default:
		f.path = "protocol: " + name
	}
}

// ownedSockets returns the sockets that the tables of the system give to the
// process p, on a system whose descriptors do not lead to them. They are in the
// order of their descriptors, and those without a known descriptor come last.
func (g *gatherer) ownedSockets(ctx context.Context, p *process) []*file {
	if g.files.Links() || p.tid != 0 {
		return nil
	}
	var files []*file
	have := make(map[int]bool)
	for _, s := range g.sockets(ctx).byPID[p.pid] {
		for _, w := range s.Owners {
			if w.PID != p.pid || w.FD >= 0 && have[w.FD] {
				continue
			}
			f := &file{fd: w.FD, access: 'u', inode: s.Inode, hasInode: s.Inode != 0}
			if w.FD < 0 {
				f.fdName, f.unknownFD = "?", true
			} else {
				have[w.FD] = true
			}
			g.socketInfo(f, []*applet.Socket{s})
			files = append(files, f)
		}
	}
	slices.SortStableFunc(files, func(a, b *file) int { return cmp.Compare(uint(a.fd), uint(b.fd)) })
	return files
}

// socketInfo sets what the tables say about the socket f. list holds its
// entries: more than one for the kind sctp only.
func (g *gatherer) socketInfo(f *file, list []*applet.Socket) {
	s := list[0]
	inode := ""
	if s.Inode != 0 {
		inode = strconv.FormatUint(s.Inode, 10)
	}
	f.socketDev, f.hasFileDev, f.device = true, false, ""
	switch s.Kind {
	case applet.SocketTCP, applet.SocketUDP, applet.SocketUDPLite:
		f.kind = "IPv" + strconv.Itoa(s.Family)
		f.socket, f.device, f.proto = s, inode, strings.ToUpper(s.Kind.String())
		if s.Kind == applet.SocketTCP && int(s.State) < len(tcpStates) {
			f.state = tcpStates[s.State]
		} else if s.Kind != applet.SocketTCP && s.State == applet.SocketEstablished {
			f.state = "ESTABLISHED"
		}
	case applet.SocketUnix:
		f.kind = "unix"
		if s.Address != 0 {
			f.device = fmt.Sprintf("0x%016x", s.Address)
		}
		f.socketPath = strings.ReplaceAll(s.Path, "\x00", "@")
		f.path = "type=" + socketType(s.Type)
		if f.socketPath != "" {
			f.path = f.socketPath + " " + f.path
		}
		f.state = "UNCONNECTED"
		switch s.State {
		case applet.SocketListening:
			f.state = "LISTEN"
		case applet.SocketEstablished:
			f.state = "CONNECTED"
		case applet.SocketSynSent:
			f.state = "CONNECTING"
		}
	case applet.SocketRaw, applet.SocketICMP:
		f.kind = s.Kind.String()
		local, state := s.Local, ""
		if s.Kind == applet.SocketRaw {
			state = fmt.Sprintf(" st=%02X", s.State)
			local = netip.AddrPortFrom(local.Addr(), uint16(s.Protocol))
			if s.Family == 6 {
				f.kind = "raw6"
			}
		}
		f.path = kernelEnd(local) + "->" + kernelEnd(s.Peer) + state
	case applet.SocketSCTP:
		f.device, f.proto, f.path = inode, "SCTP", sctpName(list)
	case applet.SocketPacket:
		f.kind, f.device, f.path = "pack", inode, "type=SOCK_"+socketType(s.Type)
		f.proto = packetNames[s.Protocol]
		if f.proto == "" {
			f.proto = strconv.Itoa(s.Protocol)
		}
	case applet.SocketNetlink:
		f.kind, f.path = "netlink", netlinkNames[s.Protocol]
		if f.path == "" {
			f.path = "PROTOCOL=" + strconv.Itoa(s.Protocol)
		}
	}
}

// socketType returns the name of the type typ of a socket.
func socketType(typ int) string {
	if s := socketTypes[typ]; s != "" {
		return s
	}
	return strconv.Itoa(typ)
}

// kernelEnd returns an address and a port as /proc/net writes them.
func kernelEnd(a netip.AddrPort) string {
	var b strings.Builder
	raw := a.Addr().AsSlice()
	for i := 0; i+4 <= len(raw); i += 4 {
		fmt.Fprintf(&b, "%08X", nativeWord(raw[i:]))
	}
	fmt.Fprintf(&b, ":%04X", a.Port())
	return b.String()
}

// sctpName returns the name of a socket of SCTP: its associations, or its end
// point when it has none.
func sctpName(list []*applet.Socket) string {
	var point *applet.Socket
	for _, s := range list {
		if len(s.Peers) == 0 {
			point = s
		}
	}
	var names []string
	for _, s := range list {
		if s == point {
			continue
		}
		kind, addrs := "ASSOC", fmt.Sprintf("%016x", s.Address)
		if point != nil {
			kind, addrs = "ASSOC+ENDPT", addrs+fmt.Sprintf(",%016x", point.Address)
		}
		names = append(names, fmt.Sprintf("%s: %s,%d %s[%d]<->%s[%d]", kind, addrs, s.ID, joinAddrs(s.Locals), s.Local.Port(), joinAddrs(s.Peers), s.Peer.Port()))
	}
	if names == nil && point != nil {
		names = append(names, fmt.Sprintf("ENDPT: %016x %s[%d]", point.Address, joinAddrs(point.Locals), point.Local.Port()))
	}
	return strings.Join(names, " ")
}

// joinAddrs returns the addresses addrs with commas.
func joinAddrs(addrs []netip.Addr) string {
	texts := make([]string, len(addrs))
	for i, a := range addrs {
		texts[i] = a.String()
	}
	return strings.Join(texts, ",")
}

// hasPeer reports whether the socket s has an address at the other end.
func hasPeer(s *applet.Socket) bool {
	return s.Peer.Port() != 0 || s.Peer.IsValid() && !s.Peer.Addr().IsUnspecified()
}

// fileName returns the name of f for the column NAME, without what -T adds.
func (g *gatherer) fileName(ctx context.Context, f *file) string {
	if s := f.socket; s != nil {
		name := g.end(ctx, s, s.Local)
		if hasPeer(s) {
			name += "->" + g.end(ctx, s, s.Peer)
		}
		return name
	}
	return f.path
}

// end returns the name of one end of the socket s.
func (g *gatherer) end(ctx context.Context, s *applet.Socket, e netip.AddrPort) string {
	a := e.Addr().Unmap()
	host := "*"
	if a.IsValid() && !a.IsUnspecified() {
		host = a.String()
		if a.Is6() {
			host = "[" + host + "]"
		}
		if !g.o.noHosts {
			if name, ok := g.names.Host(ctx, a); ok {
				host = name
			}
		}
	}
	port := "*"
	if e.Port() != 0 {
		port = strconv.Itoa(int(e.Port()))
		if !g.o.noPorts {
			proto := "udp"
			if s.Kind == applet.SocketTCP {
				proto = "tcp"
			}
			if name, ok := g.names.Service(int(e.Port()), proto); ok {
				port = name
			}
		}
	}
	return host + ":" + port
}

// reportMissing writes what the system did not give, one time.
func (g *gatherer) reportMissing() {
	if g.noFilesSeen || !g.o.warn {
		return
	}
	if g.table != nil && len(g.table.missing) > 0 {
		g.inv.Errorf("WARNING: this system does not list the sockets of %s.", strings.Join(g.table.missing, ", "))
	}
	g.noFilesSeen = true
	o := g.o
	narrow := len(o.inet) > 0 || o.unix || len(o.names)+len(o.folders) > 0
	wide := o.pids.selects() || o.pgids.selects() || o.uids.selects() || len(o.commands) > 0
	if g.files.Links() || narrow && (o.and || !wide) {
		// The options ask for nothing that the system hides.
		return
	}
	if g.noFiles {
		g.inv.Errorf("WARNING: this system does not list the open files of a process. Only the working folder, the program, the maps and the sockets that it gives are here.")
	} else {
		g.inv.Errorf("WARNING: this system gives only the open files with a path, and the sockets. Pipes and other files without a path are not here.")
	}
}
