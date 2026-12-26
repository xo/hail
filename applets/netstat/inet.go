package netstat

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sockets"
)

// addrWidth is the width of the columns of the addresses.
const addrWidth = 23

// inetTable is a table of sockets with addresses of IP.
type inetTable struct {
	kind   applet.SocketKind
	family int
	// proto is the name in the first column.
	proto string
}

// inetTables are the tables in the order of the list.
var inetTables = []inetTable{
	{applet.SocketTCP, 4, "tcp"},
	{applet.SocketTCP, 6, "tcp6"},
	{applet.SocketSCTP, 0, "sctp"},
	{applet.SocketUDP, 4, "udp"},
	{applet.SocketUDP, 6, "udp6"},
	{applet.SocketUDPLite, 4, "udpl"},
	{applet.SocketUDPLite, 6, "udpl6"},
	{applet.SocketRaw, 4, "raw"},
	{applet.SocketRaw, 6, "raw6"},
}

// stateNames are the names of the states of TCP, with the numbers of Linux.
var stateNames = [...]string{
	applet.SocketEstablished: "ESTABLISHED",
	applet.SocketSynSent:     "SYN_SENT",
	applet.SocketSynRecv:     "SYN_RECV",
	applet.SocketFinWait1:    "FIN_WAIT1",
	applet.SocketFinWait2:    "FIN_WAIT2",
	applet.SocketTimeWait:    "TIME_WAIT",
	applet.SocketClosed:      "CLOSE",
	applet.SocketCloseWait:   "CLOSE_WAIT",
	applet.SocketLastAck:     "LAST_ACK",
	applet.SocketListening:   "LISTEN",
	applet.SocketClosing:     "CLOSING",
}

// stateName returns the name of the state of the socket s.
func stateName(s *applet.Socket) string {
	switch s.Kind {
	case applet.SocketRaw:
		return strconv.Itoa(int(s.State))
	case applet.SocketUDP, applet.SocketUDPLite:
		switch s.State {
		case applet.SocketEstablished:
			return "ESTABLISHED"
		case applet.SocketClosed:
			return ""
		}
		return "UNKNOWN"
	}
	if int(s.State) < len(stateNames) && s.State != 0 {
		return stateNames[s.State]
	}
	return "UNKNOWN"
}

// sockets lists the sockets, and the multicast groups between those of IP and
// those of the domain unix.
func (n *netstat) sockets() error {
	o := &n.o
	inet, unix := o.inetSockets(), o.unixSockets()
	if o.old != "" {
		// The reference has no list of these families on a kernel without
		// them, and no kernel of today has them.
		return noSupport("AF " + oldFamilies[o.old])
	}
	if o.programs && (inet || unix) {
		if err := n.findOwners(); err != nil {
			return err
		}
	}
	if inet {
		if err := n.inetSockets(); err != nil {
			return err
		}
	}
	if o.groups {
		if err := n.groupTable(); err != nil {
			return err
		}
	}
	if unix {
		return n.unixSockets()
	}
	return nil
}

// findOwners finds the processes that have the sockets.
func (n *netstat) findOwners() error {
	var err error
	if n.own, err = sockets.NewOwners(n.ctx, n.inv, true, false); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	if n.own != nil && n.own.Hidden {
		n.warn("(Not all processes could be identified, non-owned process info\n will not be shown, you would have to be root to see it all.)")
	}
	return nil
}

// list asks the host for the sockets of q. missing says that the system does
// not have the kind. A nil list without an error is a kind that nobody named.
func (n *netstat) list(ctx context.Context, q applet.SocketQuery, named bool, what string) (list *applet.SocketList, missing bool, err error) {
	q.Proc = true
	list, err = n.inv.SocketTableOf().ListSockets(ctx, q)
	switch {
	case err == nil:
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, fs.ErrNotExist):
		if named {
			return nil, true, noSupport(what)
		}
		return nil, true, nil
	default:
		return nil, false, err
	}
	if err := n.answers(q.Kind, list); err != nil {
		if named {
			return nil, false, err
		}
		n.warn("%s", err)
		return nil, false, nil
	}
	return list, false, nil
}

// answers fails when an option asks for something that the system does not give
// for the sockets of the kind kind.
func (n *netstat) answers(kind applet.SocketKind, list *applet.SocketList) error {
	inet := kind.Inet()
	switch {
	case n.o.programs && list.Has&(applet.SocketInode|applet.SocketOwners) == 0:
		return failure("-p: the system does not give this for sockets of the kind %v", kind)
	case n.o.timers && kind == applet.SocketTCP && list.Has&applet.SocketTimers == 0:
		return failure("-o: the system does not give this for sockets of the kind %v", kind)
	case n.o.extend > 0 && inet && list.Has&(applet.SocketInode|applet.SocketUser) == 0:
		return failure("-e: the system does not give this for sockets of the kind %v", kind)
	case kind == applet.SocketUnix && n.o.listening && !n.o.all && list.Has&applet.SocketListen == 0 && list.Has&applet.SocketInode == 0:
		return failure("the system does not say which sockets of the kind unix listen")
	}
	return nil
}

// inetSockets lists the sockets with addresses of IP.
func (n *netstat) inetSockets() error {
	o := &n.o
	fmt.Fprintf(n.out, "Active Internet connections (%s)\n", o.title())
	fmt.Fprintf(n.out, "Proto Recv-Q Send-Q %-*s %-*s %-11s", addrWidth, "Local Address", addrWidth, "Foreign Address", "State")
	if o.extend > 0 {
		fmt.Fprintf(n.out, " %-10s %-10s", "User", "Inode")
	}
	if o.programs {
		fmt.Fprintf(n.out, " %-20s", "PID/Program name")
	}
	if o.timers {
		_, _ = n.out.WriteString(" Timer")
	}
	_ = n.out.WriteByte('\n')
	for _, t := range inetTables {
		named := o.kinds[t.kind]
		if len(o.kinds) > 0 && !named {
			continue
		}
		family := t.family
		if want := o.family(); want != 0 {
			if family != 0 && family != want {
				continue
			}
			family = want
		}
		// A system can be without IPv6.
		list, _, err := n.list(n.ctx, applet.SocketQuery{Kind: t.kind, Family: family}, named && t.family != 6, fmt.Sprintf("AF INET (%v)", t.kind))
		if err != nil {
			return err
		}
		if list == nil {
			continue
		}
		for range list.Malformed {
			n.warn("warning, got bogus %v line.", t.kind)
		}
		for i := range list.Sockets {
			s := &list.Sockets[i]
			if t.kind == applet.SocketSCTP {
				n.sctpRow(s, list.Has)
				continue
			}
			n.inetRow(t.proto, s, list.Has)
		}
	}
	return nil
}

// inetRow prints the row of the socket s, when the options ask for it.
func (n *netstat) inetRow(proto string, s *applet.Socket, has applet.SocketFields) {
	server := s.Peer.Port() == 0
	if s.Kind != applet.SocketTCP {
		server = !s.Peer.Addr().IsValid() || s.Peer.Addr().IsUnspecified()
	}
	if !n.o.wants(server) {
		return
	}
	recv, send := "-", "-"
	if has&applet.SocketQueues != 0 {
		recv = strconv.FormatUint(uint64(s.RecvQ), 10)
		send = strconv.FormatUint(uint64(s.SendQ), 10)
		if s.Kind == applet.SocketTCP && s.State == applet.SocketListening && has&applet.SocketTimers == 0 {
			// Another system than Linux gives the limit of the queue here.
			send = "0"
		}
	}
	local := s.Local
	if s.Kind == applet.SocketRaw && local.Port() == 0 {
		// The protocol of a raw socket stands for its port. Linux gives it
		// so, and another system gives no port.
		local = netip.AddrPortFrom(local.Addr(), uint16(s.Protocol))
	}
	fmt.Fprintf(n.out, "%-5s %6s %6s %-*s %-*s %-11s", proto, recv, send,
		addrWidth, n.address(s, local), addrWidth, n.address(s, s.Peer), stateName(s))
	n.extras(s, has)
	if n.o.timers {
		_, _ = n.out.WriteString(" " + timerText(s))
	}
	_ = n.out.WriteByte('\n')
}

// extras prints the columns of -e and -p of the socket s.
func (n *netstat) extras(s *applet.Socket, has applet.SocketFields) {
	if n.o.extend > 0 {
		user, inode := "-", "-"
		if has&applet.SocketUser != 0 && s.UID >= 0 {
			user = n.user(s.UID)
		}
		if has&applet.SocketInode != 0 {
			inode = strconv.FormatUint(s.Inode, 10)
		}
		fmt.Fprintf(n.out, " %-10s %-10s", user, inode)
	}
	if n.o.programs {
		fmt.Fprintf(n.out, " %-20s", n.program(s))
	}
}

// sctpRow prints the rows of an end point or an association of SCTP. The first
// row has the first address of each end, and the rows after it the others.
func (n *netstat) sctpRow(s *applet.Socket, has applet.SocketFields) {
	server := len(s.Peers) == 0
	if !n.o.wants(server) {
		return
	}
	text := func(addrs []netip.Addr, i int, port uint16) string {
		if i >= len(addrs) {
			return ""
		}
		if i > 0 && !server {
			return n.host(addrs[i])
		}
		return n.host(addrs[i]) + ":" + n.port(s, port)
	}
	rows := max(len(s.Locals), len(s.Peers), 1)
	for i := range rows {
		front, state := "sctp               ", ""
		if i > 0 {
			front = strings.Repeat(" ", len(front))
		} else {
			state = stateName(s)
			if !server {
				front = fmt.Sprintf("sctp  %6d %6d", s.RecvQ, s.SendQ)
			}
		}
		fmt.Fprintf(n.out, "%s %-*s %-*s %-11s", front, addrWidth, text(s.Locals, i, s.Local.Port()), addrWidth, text(s.Peers, i, s.Peer.Port()), state)
		if i == rows-1 {
			n.extras(s, has)
			if n.o.timers {
				_ = n.out.WriteByte(' ')
			}
		}
		_ = n.out.WriteByte('\n')
	}
}

// address returns the text of the end a of the socket s. Without -W, the host
// is cut so that the text fits its column.
func (n *netstat) address(s *applet.Socket, a netip.AddrPort) string {
	port, host := n.port(s, a.Port()), n.host(a.Addr())
	if room := addrWidth - 1 - len(port); !n.o.wide && len(host) > room {
		host = host[:max(0, room)]
	}
	return host + ":" + port
}

// host returns the name or the number of the address a.
func (n *netstat) host(a netip.Addr) string {
	a = a.Unmap()
	switch {
	case !a.IsValid():
		return "*"
	case a.IsUnspecified():
		if a.Is6() && !n.o.numericHosts {
			return "[::]"
		}
		return a.String()
	case !n.o.numericHosts:
		if name, ok := n.names.Host(n.ctx, a); ok {
			return sockets.Clean(name, false)
		}
	}
	return sockets.AddrText(a)
}

// port returns the name or the number of the port port of the socket s.
func (n *netstat) port(s *applet.Socket, port uint16) string {
	if port == 0 {
		return "*"
	}
	if !n.o.numericPorts {
		name, ok := "", false
		switch s.Kind {
		case applet.SocketRaw:
			name, ok = n.names.Protocol(int(port))
		case applet.SocketUDPLite:
			name, ok = n.names.LastService(int(port), "udp")
		default:
			name, ok = n.names.LastService(int(port), s.Kind.String())
		}
		if ok {
			return name
		}
	}
	return strconv.Itoa(int(port))
}

// user returns the name or the number of the user uid.
func (n *netstat) user(uid int) string {
	if n.o.numericIDs || n.inv.Host.Users == nil {
		return strconv.Itoa(uid)
	}
	if name, ok := n.users[uid]; ok {
		return name
	}
	name := strconv.Itoa(uid)
	if u, err := n.inv.Host.Users.LookupUser("", uid, true); err == nil {
		name = sockets.Clean(u.Name, n.utf8)
	}
	n.users[uid] = name
	return name
}

// programWidth is the longest text of the column of -p.
const programWidth = 19

// program returns the process that has the socket s, and the name of its
// program: the argument 0, without the folder of an absolute path.
func (n *netstat) program(s *applet.Socket) string {
	owners := n.own.Of(s)
	if len(owners) == 0 {
		return "-"
	}
	w := owners[0]
	name := w.Command
	if n.inv.Host.Procs != nil {
		if b, err := n.inv.Host.Procs.ReadFile(w.PID, "cmdline"); err == nil {
			arg, _, _ := strings.Cut(string(b), "\x00")
			switch {
			case strings.HasPrefix(arg, "/"):
				arg = arg[strings.LastIndexByte(arg, '/')+1:]
			case strings.Contains(arg, `:\`):
				// A path of Windows.
				arg = arg[strings.LastIndexAny(arg, `\/`)+1:]
			}
			name = arg
		}
	}
	text := []rune(strconv.Itoa(w.PID) + "/" + sockets.Clean(name, n.utf8))
	return string(text[:min(len(text), programWidth)])
}

// The timers of a socket of TCP.
var timerNames = [...]string{"off", "on", "keepalive", "timewait", "probe"}

// timerText returns the text of the column of -o.
func timerText(s *applet.Socket) string {
	name := ""
	switch {
	case s.Kind != applet.SocketTCP && s.Timer != 0:
		name = "on" + strconv.Itoa(int(s.Timer))
	case int(s.Timer) < len(timerNames):
		name = timerNames[s.Timer]
	default:
		name = "unkn-" + strconv.Itoa(int(s.Timer))
	}
	expires := float64(s.Expires) / 1000
	if s.Timer == 0 {
		expires = 0
	}
	retrans := s.Retrans
	if s.Kind == applet.SocketUDP || s.Kind == applet.SocketUDPLite {
		retrans = 0
	}
	return fmt.Sprintf("%s (%.2f/%d/%d)", name, expires, retrans, s.Probes)
}
