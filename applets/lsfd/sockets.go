package lsfd

import (
	"cmp"
	"context"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles"
)

// socket is a socket in a table of the system.
type socket struct {
	applet.Socket
	// peers says that the system gave the other end and the directions of a
	// socket of the kind unix.
	peers bool
	// iface is the name of the interface of a packet socket.
	iface string
}

// protocol describes the sockets whose protocol has one name in the kernel.
type protocol struct {
	kind   applet.SocketKind
	family int
	// column is the first of the four columns with the addresses and the
	// ports of the protocol, or 0.
	column int
}

// protocols gives the protocols that the tables of /proc/net hold.
var protocols = map[string]protocol{
	"TCP":         {applet.SocketTCP, 4, colTCPLocal},
	"TCPv6":       {applet.SocketTCP, 6, colTCPLocal},
	"UDP":         {applet.SocketUDP, 4, colUDPLocal},
	"UDPv6":       {applet.SocketUDP, 6, colUDPLocal},
	"UDP-Lite":    {applet.SocketUDPLite, 4, colUDPLiteLocal},
	"UDPLITEv6":   {applet.SocketUDPLite, 6, colUDPLiteLocal},
	"RAW":         {applet.SocketRaw, 4, 0},
	"RAWv6":       {applet.SocketRaw, 6, 0},
	"PING":        {applet.SocketICMP, 4, 0},
	"PINGv6":      {applet.SocketICMP, 6, 0},
	"UNIX":        {applet.SocketUnix, 0, 0},
	"UNIX-STREAM": {applet.SocketUnix, 0, 0},
	"NETLINK":     {applet.SocketNetlink, 0, 0},
	"PACKET":      {applet.SocketPacket, 0, 0},
	"AF_VSOCK":    {applet.SocketVsock, 0, 0},
}

// netProcs reads the files of /proc/net of a task, which shows the sockets of
// its network namespace.
type netProcs struct {
	applet.Procs
	of *task
}

// ReadFile reads the file name of the task.
func (p netProcs) ReadFile(_ int, name string) ([]byte, error) {
	return p.Procs.ReadFile(p.of.pid, openfiles.Folder(p.of.folder())+name)
}

// readSockets reads the tables that hold the sockets of the files.
func (g *gatherer) readSockets(ctx context.Context) {
	g.sockets = make(map[uint64]*socket)
	wanted := make(map[protocol]bool)
	for _, f := range g.files {
		if p, ok := protocols[f.protocol]; ok {
			wanted[protocol{kind: p.kind, family: p.family}] = true
		}
	}
	for _, t := range g.nets {
		table := applet.ProcSockets{Procs: netProcs{g.procs, t}}
		for p := range wanted {
			if p.kind == applet.SocketVsock {
				continue
			}
			list, err := table.ListSockets(ctx, applet.SocketQuery{Kind: p.kind, Family: p.family})
			if err != nil {
				continue
			}
			for i := range list.Sockets {
				s := &socket{Socket: list.Sockets[i]}
				if s.Kind == applet.SocketPacket && s.Interface != 0 {
					s.iface = g.interfaces(t)[s.Interface]
				}
				g.sockets[s.Inode] = s
			}
		}
	}
	g.readPeers(ctx, wanted)
}

// readPeers adds what only sock_diag says, about the network namespace of the
// applet: the other end of a socket of the kind unix, its whole name, and the
// sockets of the kind vsock.
func (g *gatherer) readPeers(ctx context.Context, wanted map[protocol]bool) {
	table := g.inv.Host.SocketTable
	if table == nil {
		return
	}
	if wanted[protocol{kind: applet.SocketUnix}] {
		list, err := table.ListSockets(ctx, applet.SocketQuery{Kind: applet.SocketUnix, Details: applet.SocketExtended})
		if err == nil && list.Has&applet.SocketPeers != 0 {
			for i := range list.Sockets {
				x := &list.Sockets[i]
				if s := g.sockets[x.Inode]; s != nil {
					s.PeerInode, s.Attrs, s.peers = x.PeerInode, x.Attrs, true
					s.Path = cmp.Or(x.Path, s.Path)
				}
			}
		}
	}
	if wanted[protocol{kind: applet.SocketVsock}] {
		list, err := table.ListSockets(ctx, applet.SocketQuery{Kind: applet.SocketVsock})
		if err == nil {
			for i := range list.Sockets {
				g.sockets[list.Sockets[i].Inode] = &socket{Socket: list.Sockets[i]}
			}
		}
	}
}

// interfaces returns the names of the interfaces in the network namespace of
// t by their numbers. The file igmp has a line for each of them.
func (g *gatherer) interfaces(t *task) map[int]string {
	names := make(map[int]string)
	b, err := netProcs{g.procs, t}.ReadFile(0, "net/igmp")
	if err != nil {
		return names
	}
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 2 || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		if n, err := strconv.Atoi(f[0]); err == nil {
			names[n] = strings.TrimSuffix(f[1], ":")
		}
	}
	return names
}

// socketOf returns the socket of f in the tables, or nil.
func (g *gatherer) socketOf(f *file) *socket {
	if f.class != classSocket {
		return nil
	}
	p, ok := protocols[f.protocol]
	if s := g.sockets[f.stat.Ino]; ok && s != nil && s.Kind == p.kind {
		return s
	}
	return nil
}

// socketNamespace returns the number of the network namespace of the socket or
// the TUN device f, or 0.
func (g *gatherer) socketNamespace(f *file) uint64 {
	id, ok := g.netns[f]
	if !ok {
		if part := g.inv.Host.Namespaces; part != nil {
			if n, err := part.SocketNamespace(f.pid, f.fd); err == nil {
				id = n.ID
			}
		}
		g.netns[f] = id
	}
	return id
}

// The states of a socket of the kind unix in /proc/net/unix.
var unixStates = [...]string{"free", "unconnected", "connecting", "connected", "disconnecting"}

// unixUnconnected is the number of the state "unconnected".
const unixUnconnected = 1

// inetStates holds the names of the states of a socket with addresses of IP.
var inetStates = [...]string{
	applet.SocketEstablished: "established", applet.SocketSynSent: "syn-sent", applet.SocketSynRecv: "syn-recv", applet.SocketFinWait1: "fin-wait1",
	applet.SocketFinWait2: "fin-wait2", applet.SocketTimeWait: "time-wait", applet.SocketClosed: "close", applet.SocketCloseWait: "close-wait",
	applet.SocketLastAck: "last-ack", applet.SocketListening: "listen", applet.SocketClosing: "closing", applet.SocketNewSynRecv: "new-syn-recv",
	applet.SocketBoundInactive: "bound-inactive",
}

// socketTypes holds the names of the types of sockets.
var socketTypes = [...]string{
	applet.SocketStream: "stream", applet.SocketDgram: "dgram", applet.SocketRawType: "raw", applet.SocketRDM: "rdm", applet.SocketSeqpacket: "seqpacket",
	6: "dccp", 10: "packet",
}

// nameOf returns the name with the number n in names, or text for a number
// without one.
func nameOf(names []string, n int, text string) string {
	if n >= 0 && n < len(names) && names[n] != "" {
		return names[n]
	}
	return text
}

// unknown returns the text for the number n of a protocol without a name.
func unknown(n int) string {
	return "unknown(" + strconv.Itoa(n) + ")"
}

// state returns the name of the state of s.
func (s *socket) state() string {
	if s.Kind == applet.SocketUnix {
		if s.State == applet.SocketListening {
			return "listen"
		}
		return nameOf(unixStates[:], int(s.LocalPort), "unknown")
	}
	return nameOf(inetStates[:], int(s.State), "unknown")
}

// unixShutdown is UNIX_DIAG_SHUTDOWN, the attribute with the directions that
// are closed: 1 for reading and 2 for writing.
const unixShutdown = 6

// access returns the directions of s that are open, as r and w.
func (s *socket) access() string {
	v, ok := s.Attr(unixShutdown)
	if !s.peers || !ok || len(v) == 0 {
		return "??"
	}
	b := []byte("rw")
	for i := range b {
		if v[0]>>i&1 != 0 {
			b[i] = '-'
		}
	}
	return string(b)
}

// path returns the name of a socket of the kind unix. A name that no file has
// starts with an @ and ends at the next NUL.
func (s *socket) path() string {
	if rest, ok := strings.CutPrefix(s.Path, "\x00"); ok {
		rest, _, _ = strings.Cut(rest, "\x00")
		return "@" + rest
	}
	return s.Path
}

// anyID is VMADDR_CID_ANY and VMADDR_PORT_ANY.
const anyID = 1<<32 - 1

// vsockIDs holds the names of the contexts of vsock.
var vsockIDs = [...]string{"hypervisor", "local", "host"}

// vsockAddr returns the address of the context id and port.
func vsockAddr(id, port uint32) string {
	one := func(n uint32) string {
		if n == anyID {
			return "*"
		}
		return strconv.FormatUint(uint64(n), 10)
	}
	name := one(id)
	if id != anyID {
		name = nameOf(vsockIDs[:], int(id), name)
	}
	return name + ":" + one(port)
}

// socketCell returns the value of the column id, one of those of a socket.
func (g *gatherer) socketCell(f *file, id int) string {
	switch id {
	case colSockProto:
		return f.protocol
	case colSockNetNS:
		if f.class == classSocket {
			return formatID(g.socketNamespace(f))
		}
		return ""
	}
	s := g.socketOf(f)
	if s == nil {
		// A socket that is not in the tables does not listen, and nothing is
		// known about its directions.
		if _, ok := protocols[f.protocol]; ok && id == colSockListening {
			return "0"
		} else if ok && id == colSockShutdown {
			return "??"
		}
		return ""
	}
	switch id {
	case colSockListening:
		return strconv.Itoa(pick(s.listens()))
	case colSockShutdown:
		return s.access()
	case colSockState:
		if s.Kind == applet.SocketNetlink || s.Kind == applet.SocketPacket {
			return ""
		}
		return s.state()
	case colSockType:
		return nameOf(socketTypes[:], s.Type, "unknown")
	}
	switch s.Kind {
	case applet.SocketUnix:
		return s.unixCell(id)
	case applet.SocketNetlink, applet.SocketPacket:
		return s.linkCell(id)
	case applet.SocketVsock:
		return s.vsockCell(id)
	}
	return s.inetCell(id, protocols[f.protocol].column)
}

// listens reports whether s takes connections.
func (s *socket) listens() bool {
	return s.State == applet.SocketListening && (s.Kind == applet.SocketUnix || s.Kind == applet.SocketTCP || s.Kind == applet.SocketVsock)
}

// unixCell returns the value of the column id of a socket of the kind unix.
func (s *socket) unixCell(id int) string {
	switch id {
	case colUnixPath:
		return s.path()
	case colUnixPeer:
		// A socket without a name and a peer was never connected.
		if s.peers && (s.PeerInode != 0 || s.Path != "" || s.LocalPort != unixUnconnected) {
			return strconv.FormatUint(s.PeerInode, 10)
		}
	}
	return ""
}

// linkCell returns the value of the column id of a socket of the kinds
// netlink and packet.
func (s *socket) linkCell(id int) string {
	if s.Kind == applet.SocketNetlink {
		switch id {
		case colNetlinkGroups:
			return strconv.FormatUint(uint64(s.Groups), 10)
		case colNetlinkLocalPort:
			return strconv.FormatUint(uint64(s.LocalID), 10)
		case colNetlinkProtocol:
			return nameOf(netlinkNames[:], s.Protocol, unknown(s.Protocol))
		}
		return ""
	}
	switch id {
	case colPacketIface:
		return s.iface
	case colPacketProtocol:
		if name := etherNames[s.Protocol]; name != "" {
			return name
		}
		return unknown(s.Protocol)
	case colPacketProtocolRaw:
		return strconv.Itoa(s.Protocol)
	}
	return ""
}

// vsockCell returns the value of the column id of a socket of the kind vsock.
func (s *socket) vsockCell(id int) string {
	number := func(n uint32) string { return strconv.FormatUint(uint64(n), 10) }
	switch id {
	case colVsockLocal:
		return vsockAddr(s.LocalID, s.LocalPort)
	case colVsockRemote:
		return vsockAddr(s.PeerID, s.PeerPort)
	case colVsockLocalID:
		return number(s.LocalID)
	case colVsockRemoteID:
		return number(s.PeerID)
	case colVsockLocalPort:
		return number(s.LocalPort)
	case colVsockRemotePort:
		return number(s.PeerPort)
	}
	return ""
}

// inetCell returns the value of the column id of a socket with addresses of
// IP. first is the first of the columns of its protocol.
func (s *socket) inetCell(id, first int) string {
	port := func(a netip.AddrPort) string { return strconv.Itoa(int(a.Port())) }
	ends := [...]int{colInetLocal, colInetRemote}
	if s.Family == 6 {
		ends = [...]int{colInet6Local, colInet6Remote}
	}
	switch {
	case id == ends[0]:
		return s.Local.Addr().String()
	case id == ends[1]:
		return s.Peer.Addr().String()
	case first != 0 && id == first:
		return s.Local.String()
	case first != 0 && id == first+1:
		return s.Peer.String()
	case first != 0 && id == first+2:
		return port(s.Local)
	case first != 0 && id == first+3:
		return port(s.Peer)
	case s.Kind == applet.SocketICMP && id == colPingID:
		return port(s.Local)
	case s.Kind == applet.SocketRaw && id == colRawProtocolRaw:
		return strconv.Itoa(s.Protocol)
	case s.Kind == applet.SocketRaw && id == colRawProtocol:
		return nameOf(ipNames, s.Protocol, strconv.Itoa(s.Protocol))
	}
	return ""
}

// name returns what the column NAME shows for s.
func (s *socket) name(f *file) string {
	b := "state=" + s.state()
	add := func(name, value string) {
		if value != "" {
			b += " " + name + "=" + value
		}
	}
	switch s.Kind {
	case applet.SocketUnix:
		add("path", s.path())
		if f.protocol != "UNIX-STREAM" {
			add("type", nameOf(socketTypes[:], s.Type, "unknown"))
		}
	case applet.SocketNetlink:
		b = "protocol=" + s.linkCell(colNetlinkProtocol)
		if s.LocalID != 0 {
			add("lport", s.linkCell(colNetlinkLocalPort))
			if s.Groups != 0 {
				add("groups", s.linkCell(colNetlinkGroups))
			}
		}
	case applet.SocketPacket:
		b = "type=" + nameOf(socketTypes[:], s.Type, "unknown")
		if s.Protocol != 0 {
			add("protocol", s.linkCell(colPacketProtocol))
		}
		add("iface", s.iface)
	case applet.SocketVsock:
		add("type", nameOf(socketTypes[:], s.Type, "unknown"))
		add("laddr", s.vsockCell(colVsockLocal))
		if !s.listens() {
			add("raddr", s.vsockCell(colVsockRemote))
		}
	case applet.SocketTCP, applet.SocketUDP, applet.SocketUDPLite:
		add("laddr", s.Local.String())
		if !s.listens() && (s.Kind == applet.SocketTCP || !s.Peer.Addr().IsUnspecified() || s.Peer.Port() != 0) {
			add("raddr", s.Peer.String())
		}
	default:
		if s.Kind == applet.SocketRaw {
			add("protocol", nameOf(ipNames, s.Protocol, unknown(s.Protocol)))
		} else {
			add("id", s.inetCell(colPingID, 0))
		}
		add("laddr", s.Local.Addr().String())
		if !s.Peer.Addr().IsUnspecified() {
			add("raddr", s.Peer.Addr().String())
		}
	}
	return b
}
