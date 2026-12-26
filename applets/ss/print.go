package ss

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sockets"
)

// columns returns the columns that the options ask for.
func (s *ss) columns() []column {
	var c []column
	if s.o.showNetid() {
		c = append(c, column{title: "Netid"})
	}
	if s.o.showState() {
		c = append(c, column{title: "State", delim: " "})
	}
	if !s.o.noQueues {
		c = append(c, column{title: "Recv-Q", delim: " "}, column{title: "Send-Q", delim: " "})
	}
	c = append(c,
		column{title: "Local Address", delim: " ", right: true}, column{title: ":Port", port: true},
		column{title: "Peer Address", delim: " ", right: true}, column{title: ":Port", port: true})
	if s.o.processes {
		c = append(c, column{title: "Process"})
	}
	c[0].delim = ""
	return c
}

// stateText are the names of the states in the column State.
var stateText = [...]string{
	"UNKNOWN", "ESTAB", "SYN-SENT", "SYN-RECV", "FIN-WAIT-1", "FIN-WAIT-2", "TIME-WAIT", "UNCONN", "CLOSE-WAIT",
	"LAST-ACK", "LISTEN", "CLOSING", "UNDEF", "UNDEF",
}

// sctpStates are the names of the states of an association of SCTP.
var sctpStates = [...]string{
	"CLOSED", "COOKIE_WAIT", "COOKIE_ECHOED", "ESTAB", "SHUTDOWN_PENDING", "SHUTDOWN_SENT", "SHUTDOWN_RECEIVED", "ACK_SENT",
}

// nameOf returns the entry i of names, or UNKNOWN.
func nameOf(names []string, i int) string {
	if i >= 0 && i < len(names) {
		return names[i]
	}
	return "UNKNOWN"
}

// ipprotoUDP is IPPROTO_UDP.
const ipprotoUDP = 17

// rawNetid holds the names of the kinds of raw sockets, by the protocol. The
// others have ???, as in the reference.
var rawNetid = map[byte]string{0: "raw", 6: "tcp", 17: "udp", 58: "icmp6", 132: "sctp"}

// The attributes that sock_diag gives for a socket with addresses of IP.
const (
	inetMemInfo   = 1
	inetInfo      = 2
	inetVegas     = 3
	inetCongest   = 4
	inetTOS       = 5
	inetTClass    = 6
	inetSkMem     = 7
	inetShutdown  = 8
	inetDCTCP     = 9
	inetProtocol  = 10
	inetV6Only    = 11
	inetLocals    = 12
	inetPeers     = 13
	inetMark      = 15
	inetBBR       = 16
	inetClassID   = 17
	inetMD5       = 18
	inetULP       = 19
	inetCgroupID  = 21
	inetSockOpt   = 22
	unixVFS       = 1
	unixIcons     = 3
	unixMemInfo   = 5
	unixShutdown  = 6
	packetInfo    = 0
	packetRxRing  = 2
	packetTxRing  = 3
	packetFanout  = 4
	packetMemInfo = 6
	netlinkMem    = 0
	netlinkGroups = 1
	xdpInfo       = 1
	xdpMemInfo    = 8
)

// row adds the row of the socket x. has holds the fields that the system
// gives.
func (s *ss) row(x *applet.Socket, has applet.SocketFields) {
	var cells []string
	netid, state := netid(x), nameOf(stateText[:], int(x.State))
	if x.Kind == applet.SocketSCTP && sctpAssociation(x) {
		netid, state = "", "`- "+nameOf(sctpStates[:], int(x.State))
	}
	if x.Kind == applet.SocketNetlink {
		// The state says only whether the socket has a peer.
		state = stateText[applet.SocketClosed]
	}
	if s.o.showNetid() {
		cells = append(cells, netid)
	}
	if s.o.showState() {
		cells = append(cells, state)
	}
	if !s.o.noQueues {
		recv, send := "-", "-"
		if has&applet.SocketQueues != 0 {
			recv, send = strconv.FormatUint(uint64(x.RecvQ), 10), strconv.FormatUint(uint64(s.sendQ(x)), 10)
		}
		cells = append(cells, fmt.Sprintf("%-6s", recv), fmt.Sprintf("%-6s", send))
	}
	local, lport, peer, pport := s.ends(x, has)
	cells = append(cells, local, lport, peer, pport)
	if s.o.processes {
		text := ""
		if x.Kind == applet.SocketNetlink {
			text = s.netlinkProcess(x)
		} else {
			text = s.users(x)
		}
		cells = append(cells, text)
	}
	s.table.rows = append(s.table.rows, append(cells, s.rest(x, has)))
}

// sendQ returns the number of the column Send-Q. A packet socket and a
// socket of XDP have none.
func (s *ss) sendQ(x *applet.Socket) uint32 {
	if x.Kind == applet.SocketPacket || x.Kind == applet.SocketXDP {
		return 0
	}
	return x.SendQ
}

// sctpAssociation reports whether x is an association of SCTP, which comes
// after its end point.
func sctpAssociation(x *applet.Socket) bool {
	_, ok := x.Attr(inetPeers)
	return ok || len(x.Peers) > 0
}

// netid returns the text of the column Netid.
func netid(x *applet.Socket) string {
	switch x.Kind {
	case applet.SocketTCP:
		return "tcp"
	case applet.SocketMPTCP:
		return "mptcp"
	case applet.SocketUDP:
		return "udp"
	case applet.SocketRaw:
		if v, ok := x.Attr(inetProtocol); ok {
			if name, ok := rawNetid[words(v).octet(0)]; ok {
				return name
			}
		}
		return "???"
	case applet.SocketSCTP:
		return "sctp"
	case applet.SocketUnix:
		switch x.Type {
		case applet.SocketStream:
			return "u_str"
		case applet.SocketSeqpacket:
			return "u_seq"
		}
		return "u_dgr"
	case applet.SocketPacket:
		if x.Type == applet.SocketRawType {
			return "p_raw"
		}
		return "p_dgr"
	case applet.SocketNetlink:
		return "nl"
	case applet.SocketVsock:
		switch x.Type {
		case applet.SocketStream:
			return "v_str"
		case applet.SocketDgram:
			return "v_dgr"
		}
		return "???"
	case applet.SocketXDP:
		return "xdp"
	}
	return "???"
}

// ends returns the two addresses and the two ports of x. A port starts with
// what stands between it and its address: a colon, or a space for the kind
// unix. An end that has no address is a star in the place of the colon.
func (s *ss) ends(x *applet.Socket, has applet.SocketFields) (local, lport, peer, pport string) {
	switch x.Kind {
	case applet.SocketUnix:
		inode := func(n uint64, ok bool) string {
			if !ok {
				return " *"
			}
			return " " + strconv.FormatUint(n, 10)
		}
		name := x.Path
		if name == "" {
			name = "*"
		}
		name = s.clean(strings.ReplaceAll(name, "\x00", "@"))
		return name, inode(x.Inode, has&applet.SocketInode != 0), "*", inode(x.PeerInode, has&applet.SocketPeers != 0)
	case applet.SocketPacket:
		return s.packetProtocol(x.Protocol), ":" + s.link(x.Interface), "", "*"
	case applet.SocketXDP:
		if x.Interface == 0 {
			return "", "*", "", "*"
		}
		return s.names.Link(x.Interface), fmt.Sprintf(":q%d", x.LocalPort), "", "*"
	case applet.SocketNetlink:
		local, lport = s.netlinkEnd(x.Protocol, x.LocalID, x.Inode)
		if x.State != applet.SocketEstablished {
			return local, lport, "", "*"
		}
		return local, lport, strconv.FormatUint(uint64(x.PeerID), 10), ":" + strconv.FormatUint(uint64(x.PeerPort), 10)
	case applet.SocketVsock:
		number := func(n uint32) string {
			if n == anyVsock {
				return "*"
			}
			return strconv.FormatUint(uint64(n), 10)
		}
		return number(x.LocalID), ":" + number(x.LocalPort), number(x.PeerID), ":" + number(x.PeerPort)
	}
	local, lport = s.inetEnd(x, x.Local, x.Interface)
	peer, pport = s.inetEnd(x, x.Peer, 0)
	return local, lport, peer, pport
}

// anyVsock is VMADDR_CID_ANY, and also VMADDR_PORT_ANY.
const anyVsock = 1<<32 - 1

// link returns the name of the link with the index index, or * for none.
func (s *ss) link(index int) string {
	if index == 0 {
		return "*"
	}
	return s.names.Link(index)
}

// inetEnd returns the address and the port of an end of the socket x. link is
// the index of the link that the socket is bound to, or 0.
func (s *ss) inetEnd(x *applet.Socket, end netip.AddrPort, link int) (host, port string) {
	a := end.Addr()
	host = "[" + sockets.AddrText(a) + "]"
	if a.Is4() {
		host = sockets.AddrText(a)
	}
	if a.IsUnspecified() {
		// A socket of IPv6 that also takes IPv4 has every address.
		only, ok := x.Attr(inetV6Only)
		if a.Is6() && (!ok || len(only) > 0 && only[0] == 0) {
			host = "*"
		}
	} else if s.o.resolve {
		if name, ok := s.names.Host(s.ctx, a); ok {
			host = name
		}
	}
	if link != 0 {
		host += "%" + s.names.Link(link)
	}
	return host, ":" + s.port(x, int(end.Port()))
}

// port returns the text for the port port of the socket x.
func (s *ss) port(x *applet.Socket, port int) string {
	if port == 0 {
		return "*"
	}
	if x.Kind == applet.SocketRaw {
		if s.o.numeric {
			return strconv.Itoa(port)
		}
		if name, ok := s.names.Protocol(port); ok {
			return name
		}
		return "ipproto-" + strconv.Itoa(port)
	}
	if low, high := s.names.LocalPorts(); !s.o.numeric && (port < low || port > high) {
		if name, ok := s.names.Service(port, serviceProtocol(x.Kind)); ok {
			return name
		}
	}
	return strconv.Itoa(port)
}

// serviceProtocol returns the protocol of /etc/services for the kind k, or ""
// for the first line of a port.
func serviceProtocol(k applet.SocketKind) string {
	switch k {
	case applet.SocketUDP, applet.SocketUDPLite:
		return "udp"
	case applet.SocketSCTP:
		// Most ports of SCTP have the name of another protocol.
		return ""
	}
	return "tcp"
}

// etherNames are the names that ss shows for the protocols of a packet
// socket: the words of the constants ETH_P_* of linux/if_ether.h.
var etherNames = map[int]string{
	0x0001: "802_3", 0x0002: "ax25", 0x0004: "802_2", 0x0005: "snap", 0x0006: "ddcmp", 0x0007: "wan_ppp",
	0x0008: "ppp_mp", 0x0009: "localtalk", 0x000c: "can", 0x0010: "ppptalk", 0x0011: "tr_802_2", 0x0015: "mobitex",
	0x0016: "control", 0x0017: "irda", 0x0018: "econet", 0x0060: "loop", 0x0200: "pup", 0x0201: "pupat",
	0x0800: "ip", 0x0805: "x25", 0x0806: "arp", 0x08ff: "bpq", 0x0a00: "ieeepup", 0x0a01: "ieeepupat",
	0x6000: "dec", 0x6001: "dna_dl", 0x6002: "dna_rc", 0x6003: "dna_rt", 0x6004: "lat", 0x6005: "diag",
	0x6006: "cust", 0x6007: "sca", 0x6558: "teb", 0x8035: "rarp", 0x809b: "atalk", 0x80f3: "aarp",
	0x8100: "802.1Q", 0x8137: "ipx", 0x86dd: "ipv6", 0x8847: "mpls_uc", 0x8848: "mpls_mc", 0x884c: "atmmpoa",
	0x8863: "ppp_disc", 0x8864: "ppp_ses", 0x8884: "atmfate", 0x8892: "profinet", 0x88a2: "aoe", 0x88a4: "ethercat",
	0x88a8: "802.1ad", 0x88ca: "tipc", 0x88cc: "LLDP", 0x8902: "cfm",
}

// packetProtocol returns the text for the protocol of a packet socket.
func (s *ss) packetProtocol(p int) string {
	if p == allPackets {
		return "*"
	}
	if name, ok := etherNames[p]; ok && !s.o.numeric {
		return name
	}
	return "[" + strconv.Itoa(p) + "]"
}

// allPackets is ETH_P_ALL.
const allPackets = 3

// netlinkNames are the names of the protocols of netlink.
var netlinkNames = map[int]string{
	0: "rtnl", 1: "unused", 2: "usersock", 3: "fw", 4: "tcpdiag", 5: "nflog", 6: "xfrm", 7: "selinux", 8: "iscsi",
	9: "audit", 10: "fiblookup", 11: "connector", 12: "nft", 13: "ip6fw", 14: "dec-rt", 15: "uevent", 16: "genl",
	18: "scsi-trans", 19: "ecryptfs", 20: "rdma", 21: "crypto",
}

// netlinkEnd returns the protocol, and the port after its colon, of a socket of
// netlink. A port is most often the ID of the process that opened the socket.
func (s *ss) netlinkEnd(protocol int, port uint32, inode uint64) (string, string) {
	name, ok := netlinkNames[protocol]
	if !ok || s.o.numeric {
		name = strconv.Itoa(protocol)
	}
	id := int32(port)
	switch {
	case s.o.numeric:
		return name, ":" + strconv.Itoa(int(id))
	case id == 0:
		return name, ":kernel"
	case id > 0:
		// A program often takes its own ID as the port.
		if command, ok := sockets.Owns(s.inv, int(id), inode); ok {
			return name, fmt.Sprintf(":%s/%d", s.clean(command), id)
		}
	}
	return name, ":" + strconv.Itoa(int(id))
}

// clean returns text without a character that changes a terminal, and without
// a quote, which stands around the names of programs.
func (s *ss) clean(text string) string {
	return strings.ReplaceAll(sockets.Clean(text, s.utf8), "\"", "?")
}

// users returns the text of the column Process: every process that has the
// socket, the last one first.
func (s *ss) users(x *applet.Socket) string {
	owners := s.own.Of(x)
	if len(owners) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(" users:(")
	for i := len(owners) - 1; i >= 0; i-- {
		o := owners[i]
		fmt.Fprintf(&b, "(\"%s\",pid=%d", s.clean(o.Command), o.PID)
		if s.o.threads {
			fmt.Fprintf(&b, ",tid=%d", max(o.TID, 0)+boolInt(o.TID == 0)*o.PID)
		}
		if o.FD >= 0 {
			fmt.Fprintf(&b, ",fd=%d", o.FD)
		}
		b.WriteByte(')')
		if i > 0 {
			b.WriteByte(',')
		}
	}
	b.WriteByte(')')
	return b.String()
}

// boolInt returns 1 for true.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// netlinkProcess returns what the column Process has for a socket of
// netlink with -e.
func (s *ss) netlinkProcess(x *applet.Socket) string {
	var b strings.Builder
	if s.o.extended {
		// The kernel does not give the two pointers any more.
		groups, _ := x.Attr(netlinkGroups)
		fmt.Fprintf(&b, " sk=0 cb=0 groups=0x%08x", words(groups).at(0))
	}
	if s.o.memory {
		b.WriteByte('\t')
		if m, ok := x.Attr(netlinkMem); ok {
			b.WriteString(skmem(m))
		}
	}
	return b.String()
}

// lineBreak returns what starts a new line of a socket: a newline and a tab,
// or a space with -O.
func (s *ss) lineBreak() string {
	if s.o.oneline {
		return " "
	}
	return "\n\t"
}

// words reads numbers of 32 bits, in the order of the host, from the value of
// an attribute.
type words []byte

// at returns the number i, or 0.
func (w words) at(i int) uint32 {
	if 4*i+4 > len(w) {
		return 0
	}
	return binary.NativeEndian.Uint32(w[4*i:])
}

// long returns the number of 64 bits at the offset off in bytes, or 0.
func (w words) long(off int) uint64 {
	if off+8 > len(w) {
		return 0
	}
	return binary.NativeEndian.Uint64(w[off:])
}

// short returns the number of 16 bits at the offset off in bytes, or 0.
func (w words) short(off int) uint16 {
	if off+2 > len(w) {
		return 0
	}
	return binary.NativeEndian.Uint16(w[off:])
}

// octet returns the byte at the offset off, or 0.
func (w words) octet(off int) uint8 {
	if off >= len(w) {
		return 0
	}
	return w[off]
}

// skmem returns the text of the memory of a socket, from the attribute
// SK_MEMINFO.
func skmem(b []byte) string {
	w := words(b)
	text := fmt.Sprintf(" skmem:(r%d,rb%d,t%d,tb%d,f%d,w%d,o%d", w.at(0), w.at(1), w.at(2), w.at(3), w.at(4), w.at(5), w.at(6))
	if len(w) >= 32 {
		text += fmt.Sprintf(",bl%d", w.at(7))
	}
	if len(w) >= 36 {
		text += fmt.Sprintf(",d%d", w.at(8))
	}
	return text + ")"
}

// arrow returns the sign for the attribute of the shutdown of a socket.
func arrow(b []byte) string {
	var mask uint8
	if len(b) > 0 {
		mask = b[0]
	}
	return [...]string{" <->", " -->", " <--", " ---"}[mask&3]
}

// rest returns what comes after the columns of the socket x.
func (s *ss) rest(x *applet.Socket, has applet.SocketFields) string {
	var b strings.Builder
	switch x.Kind {
	case applet.SocketUnix:
		s.unixRest(&b, x, has)
	case applet.SocketPacket:
		s.packetRest(&b, x)
	case applet.SocketXDP:
		s.xdpRest(&b, x)
	case applet.SocketNetlink, applet.SocketVsock:
	default:
		s.inetRest(&b, x, has)
	}
	return b.String()
}

// identity writes the user, the inode and the cookie of x.
func (s *ss) identity(b *strings.Builder, x *applet.Socket, has applet.SocketFields) {
	if has&applet.SocketUser != 0 && x.UID > 0 {
		fmt.Fprintf(b, " uid:%d", x.UID)
	}
	if has&applet.SocketInode != 0 {
		fmt.Fprintf(b, " ino:%d", x.Inode)
	}
	if has&applet.SocketCookie != 0 {
		fmt.Fprintf(b, " sk:%x", x.Cookie)
	}
}

// unixRest writes the rest of a socket of the kind unix.
func (s *ss) unixRest(b *strings.Builder, x *applet.Socket, has applet.SocketFields) {
	if s.o.memory {
		if m, ok := x.Attr(unixMemInfo); ok {
			b.WriteString(skmem(m))
		}
	}
	if !s.o.extended {
		return
	}
	if has&applet.SocketUser != 0 && x.UID > 0 {
		fmt.Fprintf(b, " uid:%d", x.UID)
	}
	if v, ok := x.Attr(unixShutdown); ok {
		b.WriteString(arrow(v))
	}
	if v, ok := x.Attr(unixVFS); ok {
		w := words(v)
		dev := w.at(1)
		fmt.Fprintf(b, " ino:%d dev:%d/%d", w.at(0), dev>>20, dev&0xfffff)
	}
	if v, ok := x.Attr(unixIcons); ok {
		b.WriteString(" peers:")
		for i := range len(v) / 4 {
			fmt.Fprintf(b, " %d", words(v).at(i))
		}
	}
}

// packetFlags are the flags of a packet socket, from the bit 0.
var packetFlags = [...]string{"running", "auxdata", "origdev", "vnethdr", "loss"}

// fanoutTypes are the types of a group of packet sockets that share the
// packets.
var fanoutTypes = [...]string{"hash", "lb", "cpu", "roll", "random", "qm"}

// packetRest writes the rest of a packet socket.
func (s *ss) packetRest(b *strings.Builder, x *applet.Socket) {
	line := s.lineBreak()
	if s.o.extended {
		s.identity(b, x, applet.SocketUser|applet.SocketInode|applet.SocketCookie)
		if v, ok := x.Attr(packetInfo); ok {
			w := words(v)
			fmt.Fprintf(b, "%sver:%d cpy_thresh:%d flags( ", line, w.at(1), w.at(3))
			flags := w.at(5)
			if flags == 0 {
				b.WriteString("0")
			}
			for i, name := range packetFlags {
				if flags&(1<<i) == 0 {
					continue
				}
				if i > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(name)
			}
			b.WriteString(" )")
		}
		for _, ring := range []struct {
			attr uint16
			name string
		}{{packetRxRing, "ring_rx"}, {packetTxRing, "ring_tx"}} {
			if v, ok := x.Attr(ring.attr); ok {
				w := words(v)
				fmt.Fprintf(b, "%s%s(blk_size:%d,blk_nr:%d,frm_size:%d,frm_nr:%d,tmo:%d,features:0x%x)",
					line, ring.name, w.at(0), w.at(1), w.at(2), w.at(3), w.at(4), w.at(6))
			}
		}
		if v, ok := x.Attr(packetFanout); ok {
			f := words(v).at(0)
			typ := fmt.Sprintf("0x%x", f>>16)
			if int(f>>16) < len(fanoutTypes) {
				typ = fanoutTypes[f>>16]
			}
			fmt.Fprintf(b, "%sfanout(id:%d,type:%s)", line, f&0xffff, typ)
		}
	}
	if s.o.memory {
		if m, ok := x.Attr(packetMemInfo); ok {
			b.WriteString(skmem(m))
		}
	}
}

// xdpRest writes the rest of a socket of XDP.
func (s *ss) xdpRest(b *strings.Builder, x *applet.Socket) {
	if s.o.extended {
		s.identity(b, x, applet.SocketUser|applet.SocketInode|applet.SocketCookie)
		line := s.lineBreak()
		entries := func(attr uint16, format string) {
			if v, ok := x.Attr(attr); ok {
				fmt.Fprintf(b, line+format, words(v).at(0))
			}
		}
		entries(3, "rx(entries:%d)")
		entries(4, "tx(entries:%d)")
		if v, ok := x.Attr(5); ok {
			w := words(v)
			fmt.Fprintf(b, "%sumem(id:%d,size:%d,num_pages:%d,chunk_size:%d,headroom:%d,ifindex:%d,qid:%d,zc:%d,refs:%d)",
				line, w.at(2), w.long(0), w.at(3), w.at(4), w.at(5), w.at(6), w.at(7), w.at(8)&1, w.at(9))
			entries(6, "fr(entries:%d)")
			entries(7, "cr(entries:%d)")
		}
		if v, ok := x.Attr(9); ok {
			w := words(v)
			fmt.Fprintf(b, "%sstats(rx dropped:%d,rx invalid:%d,rx queue full:%d,rx fill ring empty:%d,tx invalid:%d,tx ring empty:%d)",
				line, w.long(0), w.long(8), w.long(16), w.long(24), w.long(32), w.long(40))
		}
	}
	if s.o.memory {
		if m, ok := x.Attr(xdpMemInfo); ok {
			b.WriteString(skmem(m))
		}
	}
}
