package applet

import (
	"context"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The functions that golang.org/x/sys/windows does not wrap.
var (
	procGetExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
	procGetExtendedUDPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedUdpTable")
)

// The classes of the tables that name the process of each socket.
const (
	tcpTableOwnerPIDAll = 5
	udpTableOwnerPID    = 1
)

// systemSocketTable returns the part SocketTable of the system.
func systemSocketTable() SocketTable {
	return windowsSockets{}
}

// windowsSockets is the part SocketTable of Windows, which reads the tables of
// the library iphlpapi. They hold the sockets of TCP and UDP, with their
// processes. Windows has no table of the other kinds, and no counts of the
// queues.
type windowsSockets struct{}

// ListMulticast lists the multicast groups of the links.
func (windowsSockets) ListMulticast() ([]GroupMember, error) {
	return listMulticast()
}

// ListSockets reads the tables of the kind of q.
func (windowsSockets) ListSockets(ctx context.Context, q SocketQuery) (*SocketList, error) {
	call, class := procGetExtendedTCPTable, uintptr(tcpTableOwnerPIDAll)
	switch q.Kind {
	case SocketTCP:
	case SocketUDP:
		call, class = procGetExtendedUDPTable, udpTableOwnerPID
	default:
		return nil, errSocketKind(q.Kind)
	}
	list := &SocketList{Has: SocketOwners}
	for _, family := range q.families() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		af := uintptr(windows.AF_INET)
		if family == 6 {
			af = windows.AF_INET6
		}
		b, err := windowsTable(call, af, class)
		if err != nil {
			return nil, err
		}
		sockets, err := decodeWindowsSockets(q.Kind, family, b)
		if err != nil {
			return nil, err
		}
		list.Sockets = append(list.Sockets, sockets...)
	}
	list.Sockets = pickSockets(list.Sockets, q)
	return list, nil
}

// windowsTable calls call for the table class of the family af. The function
// says how many bytes the table needs, and the table can grow before the next
// call.
func windowsTable(call *windows.LazyProc, af, class uintptr) ([]byte, error) {
	if err := call.Find(); err != nil {
		return nil, fmt.Errorf("%s: %w", call.Name, err)
	}
	size := uint32(16 << 10)
	for range 8 {
		buf := make([]byte, size)
		code, _, _ := call.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, af, class, 0)
		switch err := windows.Errno(code); {
		case err == windows.ERROR_SUCCESS:
			return buf[:min(int(size), len(buf))], nil
		case err != windows.ERROR_INSUFFICIENT_BUFFER:
			return nil, fmt.Errorf("%s: %w", call.Name, err)
		case size > maxSystemAnswer:
			return nil, fmt.Errorf("%s: a table of %d bytes: %w", call.Name, size, errLayout)
		}
		size += size / 4
	}
	return nil, fmt.Errorf("%s: %w", call.Name, windows.ERROR_INSUFFICIENT_BUFFER)
}
