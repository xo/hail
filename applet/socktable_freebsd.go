package applet

import (
	"context"
	"errors"

	"golang.org/x/sys/unix"
)

// systemSocketTable returns the part SocketTable of the system.
func systemSocketTable() SocketTable {
	return freebsdSockets{}
}

// freebsdSockets is the part SocketTable of FreeBSD, which reads the tables
// pcblist, and kern.file for the processes.
type freebsdSockets struct{}

// freebsdSocketTables are the tables of each kind of socket.
var freebsdSocketTables = map[SocketKind][]string{
	SocketTCP:     {"net.inet.tcp.pcblist"},
	SocketUDP:     {"net.inet.udp.pcblist"},
	SocketUDPLite: {"net.inet.udplite.pcblist"},
	SocketRaw:     {"net.inet.raw.pcblist"},
	SocketUnix:    {"net.local.stream.pcblist", "net.local.dgram.pcblist", "net.local.seqpacket.pcblist"},
}

// ListMulticast lists the multicast groups of the links.
func (freebsdSockets) ListMulticast() ([]GroupMember, error) {
	return listMulticast()
}

// ListSockets reads the tables of the kind of q.
func (freebsdSockets) ListSockets(ctx context.Context, q SocketQuery) (*SocketList, error) {
	names, ok := freebsdSocketTables[q.Kind]
	if !ok {
		return nil, errSocketKind(q.Kind)
	}
	list := &SocketList{Has: SocketQueues | SocketUser | SocketOwners | SocketListen}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := sysctlTable(name)
		if errors.Is(err, unix.ENOENT) && q.Kind == SocketUDPLite {
			return nil, errSocketKind(q.Kind)
		}
		if err != nil {
			return nil, err
		}
		sockets, err := decodeFreeBSDSockets(q.Kind, b)
		if err != nil {
			return nil, err
		}
		list.Sockets = append(list.Sockets, sockets...)
	}
	list.Sockets = pickSockets(list.Sockets, q)
	b, err := sysctlTable("kern.file")
	if err != nil {
		return nil, err
	}
	owners, err := decodeFreeBSDSocketFiles(b)
	if err != nil {
		return nil, err
	}
	addOwners(list.Sockets, owners)
	return list, nil
}
