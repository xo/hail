package applet

import "context"

// systemSocketTable returns the part SocketTable of the system.
func systemSocketTable() SocketTable {
	return macSockets{}
}

// macSockets is the part SocketTable of macOS, which reads the tables
// pcblist_n. The tables name the last process that used each socket, also to
// a normal user.
type macSockets struct{}

// macSocketTables are the tables of each kind of socket.
var macSocketTables = map[SocketKind][]string{
	SocketTCP:  {"net.inet.tcp.pcblist_n"},
	SocketUDP:  {"net.inet.udp.pcblist_n"},
	SocketRaw:  {"net.inet.raw.pcblist_n"},
	SocketUnix: {"net.local.stream.pcblist_n", "net.local.dgram.pcblist_n"},
}

// ListMulticast lists the multicast groups of the links.
func (macSockets) ListMulticast() ([]GroupMember, error) {
	return listMulticast()
}

// ListSockets reads the tables of the kind of q.
func (macSockets) ListSockets(ctx context.Context, q SocketQuery) (*SocketList, error) {
	names, ok := macSocketTables[q.Kind]
	if !ok {
		return nil, errSocketKind(q.Kind)
	}
	list := &SocketList{Has: SocketQueues | SocketUser | SocketOwners | SocketListen}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := sysctlTable(name)
		if err != nil {
			return nil, err
		}
		sockets, err := decodeMacSockets(q.Kind, b)
		if err != nil {
			return nil, err
		}
		list.Sockets = append(list.Sockets, sockets...)
	}
	list.Sockets = pickSockets(list.Sockets, q)
	return list, nil
}
