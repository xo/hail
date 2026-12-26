package applet

import (
	"context"
	"fmt"
)

// systemSocketTable returns the part SocketTable of the system.
func systemSocketTable() SocketTable {
	return openbsdSockets{}
}

// openbsdSockets is the part SocketTable of OpenBSD, which reads the table
// kern.file: once by file, for every socket, and once by process, for the
// owners.
type openbsdSockets struct{}

// The numbers of the table, from <sys/sysctl.h>.
const (
	obsdFile       = 73 // KERN_FILE
	obsdFileByFile = 1  // KERN_FILE_BYFILE
	obsdFileByPID  = 2  // KERN_FILE_BYPID
)

// ListSockets reads the table of the files of the system. OpenBSD has the
// kinds tcp, udp, raw and unix.
func (openbsdSockets) ListSockets(ctx context.Context, q SocketQuery) (*SocketList, error) {
	switch q.Kind {
	case SocketTCP, SocketUDP, SocketRaw, SocketUnix:
	default:
		return nil, errSocketKind(q.Kind)
	}
	files := func(op, arg int32) ([]Socket, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := readGrowing(func(buf []byte) (int, error) {
			mib := []int32{obsdKern, obsdFile, op, arg, obsdFileSize, int32(len(buf) / obsdFileSize)}
			return paramCall(mib, buf[:len(buf)/obsdFileSize*obsdFileSize], nil)
		}, isNoMemory)
		if err != nil {
			return nil, fmt.Errorf("sysctl kern.file: %w", err)
		}
		return decodeOpenBSDSockets(q.Kind, b)
	}
	sockets, err := files(obsdFileByFile, dtypeSocket)
	if err != nil {
		return nil, err
	}
	owned, err := files(obsdFileByPID, -1)
	if err != nil {
		return nil, err
	}
	joinOwners(sockets, owned)
	return &SocketList{Sockets: pickSockets(sockets, q), Has: SocketQueues | SocketUser | SocketOwners}, nil
}
