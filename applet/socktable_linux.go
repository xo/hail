//go:build !wasip2

package applet

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// systemSocketTable returns the part SocketTable of the system.
func systemSocketTable() SocketTable {
	return linuxSockets{ProcSockets{Procs: systemProcs()}}
}

// linuxSockets is the part SocketTable of Linux. It asks the kernel through
// sock_diag, and reads /proc/net where that fails.
type linuxSockets struct {
	proc ProcSockets
}

// ListSockets asks sock_diag for the sockets of q. A kernel without the
// module for a kind of socket answers with ENOENT, and a sandbox can refuse
// the socket of netlink. Then /proc/net has the sockets with fewer fields.
// The kinds without a table there have no sockets, or cannot be listed.
func (l linuxSockets) ListSockets(ctx context.Context, q SocketQuery) (*SocketList, error) {
	if q.Proc {
		return l.proc.ListSockets(ctx, q)
	}
	list, err := diagSockets(ctx, q)
	if err == nil {
		return list, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	old, procErr := l.proc.ListSockets(ctx, q)
	if procErr != nil {
		if errors.Is(err, unix.ENOENT) && l.none(q.Kind) {
			return &SocketList{Has: diagFields(q)}, nil
		}
		return nil, errors.Join(err, procErr)
	}
	return old, nil
}

// protocolNames are the names of the kinds of sockets in /proc/net/protocols.
var protocolNames = map[SocketKind]string{
	SocketMPTCP: "MPTCP", SocketSCTP: "SCTP", SocketVsock: "AF_VSOCK", SocketXDP: "XDP", SocketPacket: "PACKET", SocketUnix: "UNIX",
}

// none reports whether the kernel has no socket of the kind k. Its module
// with sock_diag loads by itself for the root user only, so an answer of
// ENOENT alone does not say it. The file /proc/net/protocols holds each
// protocol of the kernel and the count of its sockets.
func (l linuxSockets) none(k SocketKind) bool {
	name, ok := protocolNames[k]
	if !ok || l.proc.Procs == nil {
		return false
	}
	b, err := l.proc.Procs.ReadFile(0, "net/protocols")
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(b)) {
		// SCTPv6 is a protocol of its own.
		if f := strings.Fields(line); len(f) > 2 && strings.TrimSuffix(f[0], "v6") == name && f[2] != "0" {
			return false
		}
	}
	return true
}

// diagSockets lists the sockets of q through sock_diag. The kernel applies the
// mask of the states. Do not apply it again: the kernel gives a socket of the
// state SocketBoundInactive as SocketClosed, and an association of SCTP has
// states with other numbers.
func diagSockets(ctx context.Context, q SocketQuery) (*SocketList, error) {
	reqs := diagRequests(q)
	if reqs == nil {
		return nil, errSocketKind(q.Kind)
	}
	s, err := openNetlinkProtocol(unix.NETLINK_SOCK_DIAG)
	if err != nil {
		return nil, err
	}
	defer s.close()
	list := &SocketList{Has: diagFields(q)}
	for _, body := range reqs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		msgs, err := s.request(sockDiagByFamily, unix.NLM_F_DUMP, body)
		if err != nil {
			return nil, err
		}
		list.Sockets = slices.Grow(list.Sockets, len(msgs))
		for _, m := range msgs {
			sock, ok := decodeDiag(q.Kind, m.body)
			if !ok {
				continue
			}
			sock.Raw = rawMessage(m)
			list.Sockets = append(list.Sockets, sock)
		}
	}
	return list, nil
}

// rawMessage returns the message m with a header of netlink, for ss -D.
func rawMessage(m netlinkMessage) []byte {
	size := nlHeaderSize + len(m.body)
	b := make([]byte, 0, align4(size))
	b = binary.NativeEndian.AppendUint32(b, uint32(size))
	b = binary.NativeEndian.AppendUint16(b, m.typ)
	b = binary.NativeEndian.AppendUint16(b, unix.NLM_F_MULTI)
	b = append(b, make([]byte, 8)...)
	b = append(b, m.body...)
	return b[:align4(size)]
}
