package netstat

import (
	"fmt"
	"strconv"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sockets"
)

// The flags of /proc/net/unix that the list shows.
const (
	flagAccept   = 0x10000
	flagWaitData = 0x20000
	flagNoSpace  = 0x40000
)

// unixTypes are the names of the types of a socket.
var unixTypes = map[int]string{
	applet.SocketStream: "STREAM", applet.SocketDgram: "DGRAM", applet.SocketRawType: "RAW", applet.SocketRDM: "RDM",
	applet.SocketSeqpacket: "SEQPACKET",
}

// unixStates are the states SS_* of a socket in /proc/net/unix.
var unixStates = [...]string{"FREE", "", "CONNECTING", "CONNECTED", "DISCONNECTING"}

// unixSockets lists the sockets of the domain unix.
func (n *netstat) unixSockets() error {
	o := &n.o
	fmt.Fprintf(n.out, "Active UNIX domain sockets (%s)\n", o.title())
	_, _ = n.out.WriteString("Proto RefCnt Flags       Type       State         I-Node   ")
	if o.programs {
		fmt.Fprintf(n.out, "%-20s ", "PID/Program name")
	}
	_, _ = n.out.WriteString("Path\n")
	list, _, err := n.list(n.ctx, applet.SocketQuery{Kind: applet.SocketUnix}, o.unix, "AF UNIX")
	if err != nil || list == nil {
		return err
	}
	for range list.Malformed {
		n.warn("warning, got bogus unix line.")
	}
	for i := range list.Sockets {
		s := &list.Sockets[i]
		row := procUnixRow(s)
		if list.Has&applet.SocketInode == 0 {
			row = unixRow(s, list.Has)
		}
		if !o.wants(row.server) {
			continue
		}
		fmt.Fprintf(n.out, "unix  %-6s %-11s %-10s %-13s %-8s ", row.refs, row.flags, unixType(s.Type), row.state, row.inode)
		if o.programs {
			fmt.Fprintf(n.out, "%-20s ", n.program(s))
		}
		path := s.Path
		if path != "" && path[0] == 0 {
			path = "@" + path[1:]
		}
		_, _ = n.out.WriteString(sockets.Clean(path, n.utf8) + "\n")
	}
	return nil
}

// unixType returns the name of the type typ.
func unixType(typ int) string {
	if name, ok := unixTypes[typ]; ok {
		return name
	}
	return "UNKNOWN"
}

// unixColumns are the columns of a socket of the domain unix that differ
// between the systems. server says that the socket waits for connections.
type unixColumns struct {
	refs, flags, state, inode string
	server                    bool
}

// procUnixRow returns the columns of a socket of /proc/net/unix, whose state
// SS_* is in LocalPort.
func procUnixRow(s *applet.Socket) unixColumns {
	c := unixColumns{refs: strconv.FormatUint(uint64(s.RefCount), 10), inode: strconv.FormatUint(s.Inode, 10), flags: "[ ", state: "UNKNOWN"}
	for _, f := range []struct {
		flag uint32
		name string
	}{{flagAccept, "ACC "}, {flagWaitData, "W "}, {flagNoSpace, "N "}} {
		if s.Flags&f.flag != 0 {
			c.flags += f.name
		}
	}
	c.flags += "]"
	c.server = s.LocalPort == 1 && s.Flags&flagAccept != 0
	switch {
	case c.server:
		c.state = "LISTENING"
	case int(s.LocalPort) < len(unixStates):
		c.state = unixStates[s.LocalPort]
	}
	return c
}

// unixRow returns the columns of a socket of another system, which has no
// count of users and no inode.
func unixRow(s *applet.Socket, has applet.SocketFields) unixColumns {
	c := unixColumns{refs: "-", inode: "-", flags: "[ ]"}
	switch s.State {
	case applet.SocketListening:
		c.flags, c.state, c.server = "[ ACC ]", "LISTENING", true
	case applet.SocketEstablished:
		c.state = "CONNECTED"
	default:
		if has&applet.SocketListen == 0 && s.Type != applet.SocketDgram {
			// The socket can listen, or not.
			c.flags, c.state = "-", "-"
		}
	}
	return c
}
