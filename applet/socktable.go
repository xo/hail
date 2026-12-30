package applet

import (
	"context"
	"fmt"
	"net/netip"
)

// SocketTable lists the sockets of the system, for ss and netstat. On Linux
// it asks the kernel through netlink, and reads /proc/net where netlink does
// not answer. macOS and the BSD systems give their tables through sysctl,
// and Windows gives them through its library iphlpapi. A test gives a fake.
type SocketTable interface {
	// ListSockets returns the sockets that q asks for. A kind that the
	// system does not have, or does not list, fails with an error that wraps
	// errors.ErrUnsupported.
	ListSockets(ctx context.Context, q SocketQuery) (*SocketList, error)
}

// SocketKind is a kind of socket of a [SocketTable].
type SocketKind int

// The kinds of sockets.
const (
	SocketTCP SocketKind = iota
	SocketMPTCP
	SocketUDP
	SocketUDPLite
	SocketRaw
	SocketSCTP
	SocketUnix
	SocketPacket
	SocketNetlink
	SocketVsock
	SocketXDP
	// SocketICMP is a socket of datagrams that sends echo requests, as ping
	// opens it.
	SocketICMP
)

// socketKindNames are the names of the kinds, for a message.
var socketKindNames = [...]string{
	SocketTCP: "tcp", SocketMPTCP: "mptcp", SocketUDP: "udp", SocketUDPLite: "udplite", SocketRaw: "raw",
	SocketSCTP: "sctp", SocketUnix: "unix", SocketPacket: "packet", SocketNetlink: "netlink",
	SocketVsock: "vsock", SocketXDP: "xdp", SocketICMP: "icmp",
}

// String returns the name of k.
func (k SocketKind) String() string {
	if k >= 0 && int(k) < len(socketKindNames) {
		return socketKindNames[k]
	}
	return fmt.Sprintf("socket kind %d", int(k))
}

// Inet reports whether the sockets of the kind k have addresses of IP.
func (k SocketKind) Inet() bool {
	return k <= SocketSCTP || k == SocketICMP
}

// SocketQuery says which sockets [SocketTable.ListSockets] returns.
type SocketQuery struct {
	Kind SocketKind
	// Family is 4 for the sockets of IPv4, 6 for those of IPv6, or 0 for
	// both. Another kind of socket ignores it.
	Family int
	// States is a mask of the states, where the bit n is the state n of
	// [Socket.State]. 0 is every state. The kernel of Linux applies the mask
	// itself, and can return another socket for a kind without states, such
	// as SocketRaw.
	States uint32
	// Details says what to ask the kernel for besides the row of a socket.
	// A system that does not have a detail leaves it out, and
	// [SocketList.Has] says so.
	Details SocketFields
	// Proc asks for the tables of /proc/net on Linux, in their order and
	// with the counts that only they have, as netstat of net-tools reads
	// them. Another system ignores it.
	Proc bool
	// AutoPort asks for the sockets whose port the system chose, and not the
	// others. Only Linux knows this of a socket, through netlink.
	// [SocketList.Has] has SocketAutoPort when the list follows it.
	AutoPort bool
}

// match reports whether q asks for the state state.
func (q SocketQuery) match(state uint8) bool {
	return q.States == 0 || state < 32 && q.States&(1<<state) != 0
}

// families returns the families of IP that q asks for, IPv4 first.
func (q SocketQuery) families() []int {
	if q.Family != 0 {
		return []int{q.Family}
	}
	return []int{4, 6}
}

// SocketFields is a set of the fields of a [Socket] that not every system
// has.
type SocketFields uint32

// The fields of a socket that not every system has.
const (
	// SocketQueues is RecvQ and SendQ.
	SocketQueues SocketFields = 1 << iota
	// SocketUser is UID.
	SocketUser
	// SocketInode is Inode, which leads to the processes through /proc.
	SocketInode
	// SocketCookie is Cookie.
	SocketCookie
	// SocketTimers is Timer, Expires, Retrans and Probes.
	SocketTimers
	// SocketOwners is Owners.
	SocketOwners
	// SocketListen says that State tells a socket of the kind unix that
	// listens from one that does not.
	SocketListen
	// SocketPeers is PeerInode of a socket of the kind unix.
	SocketPeers
	// SocketMemory is the memory of the socket, in Attrs.
	SocketMemory
	// SocketInfo is what the protocol says about itself, in Attrs.
	SocketInfo
	// SocketTOS is the type of service and the class of traffic, in Attrs.
	SocketTOS
	// SocketExtended is what ss -e asks for: the shutdown of a socket and
	// the device of a path, in Attrs.
	SocketExtended
	// SocketAutoPort says that the list holds only the sockets that
	// [SocketQuery.AutoPort] asks for.
	SocketAutoPort
)

// SocketList is what [SocketTable.ListSockets] returns.
type SocketList struct {
	Sockets []Socket
	// Has holds the fields that the system gives for these sockets.
	Has SocketFields
	// Malformed counts the lines of a table of /proc/net that did not
	// parse, such as the second line of a path with a newline.
	Malformed int
}

// The states of a socket, with the numbers of Linux.
const (
	SocketEstablished   = 1
	SocketSynSent       = 2
	SocketSynRecv       = 3
	SocketFinWait1      = 4
	SocketFinWait2      = 5
	SocketTimeWait      = 6
	SocketClosed        = 7
	SocketCloseWait     = 8
	SocketLastAck       = 9
	SocketListening     = 10
	SocketClosing       = 11
	SocketNewSynRecv    = 12
	SocketBoundInactive = 13
)

// The types of a socket, with the numbers of Linux.
const (
	SocketStream    = 1
	SocketDgram     = 2
	SocketRawType   = 3
	SocketRDM       = 4
	SocketSeqpacket = 5
)

// Socket is one socket of the system.
type Socket struct {
	Kind SocketKind
	// Family is 4 or 6 for a kind with addresses of IP, and 0 for another.
	Family int
	// State is the state, with the numbers of TCP on Linux. A socket of
	// another kind has SocketEstablished when it has a peer,
	// SocketListening when it listens, and SocketClosed when it does
	// neither.
	State uint8
	// Type is the type SOCK_* with the numbers of Linux, and Protocol the
	// number of the protocol. Protocol of a packet socket is in the order of
	// the host.
	Type, Protocol int

	// RecvQ and SendQ are the bytes that wait. For a socket that listens,
	// they can be the connections that wait and their limit.
	RecvQ, SendQ uint32

	// Local and Peer are the addresses of a kind with addresses of IP. An
	// address that is not known is the zero address of its family.
	Local, Peer netip.AddrPort
	// Interface is the index of the interface that the socket is bound to,
	// or 0.
	Interface int

	// Path is the name of a socket of the kind unix. A name that no file has
	// starts with a NUL.
	Path string
	// PeerInode is the inode of the peer of a socket of the kind unix, or 0.
	PeerInode uint64

	// LocalID, PeerID, LocalPort and PeerPort are the addresses of the kinds
	// netlink and vsock. For vsock they are the context and the port. For
	// netlink, LocalID and PeerID are the ports, and PeerPort the group.
	LocalID, PeerID     uint32
	LocalPort, PeerPort uint32
	// Groups holds the bits of the groups of a socket of the kind netlink, from
	// /proc/net/netlink.
	Groups uint32

	// UID is the user, or -1 for a socket whose user the system does not name.
	UID    int
	Inode  uint64
	Cookie uint64

	// Timer is the kind of the timer that runs: 0 for none, 1 for a
	// retransmission, 2 for keepalive, 3 for the end of the state
	// SocketTimeWait, 4 for a probe of a window, and 5 for a delayed
	// acknowledgment. Expires is the time that is left, in milliseconds.
	Timer   uint8
	Expires uint32
	// Retrans counts the retransmissions, and Probes the probes that got no
	// answer.
	Retrans, Probes uint32

	// Address is the address in the kernel of a socket of the kind unix, or of
	// an end point or an association of the kind sctp, from /proc/net. A user
	// without rights sees a hash in its place, which is the same in each
	// table. ID is the number of an association of the kind sctp.
	Address uint64
	ID      uint32

	// RefCount and Flags are the count of users and the flags of a socket of
	// the kind unix in /proc/net/unix.
	RefCount uint32
	Flags    uint32

	// Locals and Peers hold every address of a socket of the kind sctp from
	// /proc/net/sctp.
	Locals, Peers []netip.Addr

	// Owners holds the processes that have the socket, where the table of
	// the system names them.
	Owners []SocketOwner

	// Attrs holds the attributes that netlink gave, and Raw the whole
	// message, for ss -D.
	Attrs []SocketAttr
	Raw   []byte
}

// SocketOwner is a process that has a socket.
type SocketOwner struct {
	PID int
	// Command is the name of the program, or "" when the table does not name
	// it.
	Command string
	// FD is the number of the descriptor, or -1 when it is not known.
	FD int
}

// SocketAttr is an attribute of a message of sock_diag. The meaning of Type
// depends on the kind of the socket.
type SocketAttr struct {
	Type  uint16
	Value []byte
}

// Attr returns the value of the attribute typ of s. A later attribute wins
// over an earlier one of the same type.
func (s *Socket) Attr(typ uint16) ([]byte, bool) {
	for i := len(s.Attrs) - 1; i >= 0; i-- {
		if s.Attrs[i].Type == typ {
			return s.Attrs[i].Value, true
		}
	}
	return nil, false
}

// SocketTableOf returns the part SocketTable of the host of inv, or a part
// that fails with an error that wraps errors.ErrUnsupported when the host has
// none.
func (inv *Invocation) SocketTableOf() SocketTable {
	if inv.Host.SocketTable != nil {
		return inv.Host.SocketTable
	}
	return noSocketTable{}
}

// noSocketTable is the part SocketTable of a platform that lacks it.
type noSocketTable struct{}

// ListSockets fails.
func (noSocketTable) ListSockets(_ context.Context, q SocketQuery) (*SocketList, error) {
	return nil, errSocketKind(q.Kind)
}

// errSocketKind is the error for a kind of socket that a system does not list.
func errSocketKind(k SocketKind) error {
	return fmt.Errorf("the sockets of the kind %v: %w", k, unsupported)
}
