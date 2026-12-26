package applet

import (
	"context"
	"errors"
	"math"

	"golang.org/x/sys/unix"
)

// systemSocketTable returns the part SocketTable of the system.
func systemSocketTable() SocketTable {
	return netbsdSockets{}
}

// netbsdSockets is the part SocketTable of NetBSD, which reads the tables
// pcblist, and kern.file2 for the processes. The kernel gives the address of
// a socket, which leads to its processes, to root only.
type netbsdSockets struct{}

// netbsdSocketTables are the tables of each kind of socket. A table of IPv6
// has its own name.
var netbsdSocketTables = map[SocketKind][]string{
	SocketTCP:  {"net.inet.tcp.pcblist", "net.inet6.tcp6.pcblist"},
	SocketUDP:  {"net.inet.udp.pcblist", "net.inet6.udp6.pcblist"},
	SocketRaw:  {"net.inet.raw.pcblist", "net.inet6.raw6.pcblist"},
	SocketUnix: {"net.local.stream.pcblist", "net.local.dgram.pcblist", "net.local.seqpacket.pcblist"},
}

// nbsdFileByPID is KERN_FILE_BYPID.
const nbsdFileByPID = 2

// ListSockets reads the tables of the kind of q.
func (netbsdSockets) ListSockets(ctx context.Context, q SocketQuery) (*SocketList, error) {
	names, ok := netbsdSocketTables[q.Kind]
	if !ok {
		return nil, errSocketKind(q.Kind)
	}
	list := &SocketList{Has: SocketQueues}
	missing := 0
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := sysctlTable(name, 0, 0, nbsdPCBSize, math.MaxInt32)
		if errors.Is(err, unix.ENOENT) {
			missing++
			continue
		}
		if err != nil {
			return nil, err
		}
		sockets, err := decodeNetBSDSockets(q.Kind, b)
		if err != nil {
			return nil, err
		}
		list.Sockets = append(list.Sockets, sockets...)
	}
	if missing == len(names) {
		return nil, errSocketKind(q.Kind)
	}
	known := false
	for _, s := range list.Sockets {
		known = known || s.Cookie != 0
	}
	list.Sockets = pickSockets(list.Sockets, q)
	if !known {
		return list, nil
	}
	b, err := sysctlTable("kern.file2", nbsdFileByPID, -1, nbsdFileSize, math.MaxInt32)
	if err != nil {
		return nil, err
	}
	owners, err := decodeNetBSDSocketFiles(b)
	if err != nil {
		return nil, err
	}
	addOwners(list.Sockets, owners)
	list.Has |= SocketOwners
	return list, nil
}
