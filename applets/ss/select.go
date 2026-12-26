package ss

import (
	"bufio"
	"io"
	"math/bits"
	"strings"

	"github.com/xo/hail/applet"
)

// tableSet is a set of the tables that ss lists.
type tableSet uint32

// The tables, each a kind of socket, or a type of it.
const (
	tcpTable tableSet = 1 << iota
	mptcpTable
	udpTable
	rawTable
	sctpTable
	unixStream
	unixDgram
	unixSeqpacket
	packetRaw
	packetDgram
	netlinkTable
	vsockStream
	vsockDgram
	xdpTable

	inetTables   = tcpTable | mptcpTable | udpTable | rawTable | sctpTable
	unixTables   = unixStream | unixDgram | unixSeqpacket
	packetTables = packetRaw | packetDgram
	vsockTables  = vsockStream | vsockDgram
	allTables    = xdpTable<<1 - 1
)

// tableNames are the names of the option -A.
var tableNames = map[string]tableSet{
	"all": allTables, "inet": inetTables, "tcp": tcpTable, "mptcp": mptcpTable, "udp": udpTable, "raw": rawTable,
	"sctp": sctpTable, "unix": unixTables, "unix_stream": unixStream, "u_str": unixStream, "unix_dgram": unixDgram,
	"u_dgr": unixDgram, "unix_seqpacket": unixSeqpacket, "u_seq": unixSeqpacket, "packet": packetTables,
	"packet_raw": packetRaw, "p_raw": packetRaw, "packet_dgram": packetDgram, "p_dgr": packetDgram,
	"netlink": netlinkTable, "vsock": vsockTables, "vsock_stream": vsockStream, "v_str": vsockStream,
	"vsock_dgram": vsockDgram, "v_dgr": vsockDgram, "xdp": xdpTable,
}

// source is a table of the host that holds the sockets of some tables of ss.
type source struct {
	kind   applet.SocketKind
	tables tableSet
	// closed says that the sockets have no state. They count as closed.
	closed bool
}

// sources are the sources in the order of the output.
var sources = []source{
	{applet.SocketNetlink, netlinkTable, true},
	{applet.SocketPacket, packetTables, true},
	{applet.SocketUnix, unixTables, false},
	{applet.SocketRaw, rawTable, false},
	{applet.SocketUDP, udpTable, false},
	{applet.SocketTCP, tcpTable, false},
	{applet.SocketSCTP, sctpTable, false},
	{applet.SocketVsock, vsockTables, false},
	{applet.SocketXDP, xdpTable, true},
	{applet.SocketMPTCP, mptcpTable, false},
}

// tablesOf returns the tables that hold sockets of the kind k.
func tablesOf(k applet.SocketKind) tableSet {
	for _, src := range sources {
		if src.kind == k {
			return src.tables
		}
	}
	return 0
}

// The sets of states that have a name.
const (
	allStates   = 1<<(applet.SocketBoundInactive+1) - 1
	estabState  = 1 << applet.SocketEstablished
	closedState = 1 << applet.SocketClosed
	listenState = 1 << applet.SocketListening
	// connected is every state except those of a socket that listens or is
	// closed, and 0, which no socket has.
	connected    = allStates &^ (listenState | closedState)
	bucketStates = 1<<applet.SocketSynRecv | 1<<applet.SocketTimeWait
	// inUse holds the states to list without -a, -l and a filter of states.
	inUse = connected &^ bucketStates
)

// stateNames are the names of the states and of their groups.
var stateNames = map[string]uint32{
	"all": allStates, "connected": connected, "synchronized": connected &^ (1 << applet.SocketSynSent),
	"bucket": bucketStates, "big": allStates &^ bucketStates,
	"established": estabState, "syn-sent": 1 << applet.SocketSynSent, "syn-recv": 1 << applet.SocketSynRecv,
	"fin-wait-1": 1 << applet.SocketFinWait1, "fin-wait-2": 1 << applet.SocketFinWait2, "time-wait": 1 << applet.SocketTimeWait,
	"unconnected": closedState, "closed": closedState, "close-wait": 1 << applet.SocketCloseWait, "last-ack": 1 << applet.SocketLastAck,
	"listening": listenState, "closing": 1 << applet.SocketClosing, "bound-inactive": 1 << applet.SocketBoundInactive,
}

// selection says which sockets to list.
type selection struct {
	// tables are the tables to list, and named those that an option named by
	// themselves, which the system must have.
	tables, named tableSet
	// family is 4 or 6, or 0 for both.
	family int
	// base is the mask of states that the tables bring along, mask the one of
	// -a, -l and -B, and then the one that counts.
	base, mask uint32
	// noState says that the filter leaves no state.
	noState bool
	// late holds the tables that -x, -f and their like add at the end.
	late tableSet
	inet bool
	// v4 and v6 say that -4 or -6 was there.
	v4, v6 bool
	// queried says that -A was there.
	queried bool
	// kind is the kind of the addresses of the filter that name none: the one
	// of the last option that chose a family.
	kind kindOf
}

// chosen reports whether an option chose a table, a family or a state.
func (c *selection) chosen() bool {
	return c.tables|c.late != 0 || c.inet || c.base|c.mask != 0
}

// add adds the tables t and the states st.
func (c *selection) add(t tableSet, st uint32) {
	c.tables |= t
	c.named |= t
	c.base |= st
}

// choose reads an option that says what to list.
func (c *selection) choose(name, value string, out *bufio.Writer) error {
	switch name {
	case "tcp":
		c.add(tcpTable, inUse)
	case "mptcp":
		c.add(mptcpTable, inUse)
	case "sctp":
		c.add(sctpTable, inUse)
	case "udp":
		c.add(udpTable, estabState)
	case "raw":
		c.add(rawTable, estabState)
	case "unix", "vsock":
		c.addFamily(name, inUse)
	case "packet":
		c.addFamily("link", closedState)
	case "xdp":
		c.addFamily(name, closedState)
	case "all":
		c.mask = allStates
	case "listening":
		c.mask = closedState | listenState
	case "bound-inactive":
		c.mask = 1 << applet.SocketBoundInactive
	case "ipv4":
		c.setFamily(4)
	case "ipv6":
		c.setFamily(6)
	case "family":
		switch value {
		case "inet":
			c.setFamily(4)
		case "inet6":
			c.setFamily(6)
		case "unix", "vsock":
			c.addFamily(value, inUse)
		case "link", "netlink", "xdp":
			c.addFamily(value, closedState)
		case "tipc":
			return failure("--tipc: %s", left["tipc"])
		case "help":
			_, _ = io.WriteString(out, usageText)
			return errDone
		default:
			return usageError("%q is invalid family", value)
		}
	case "query":
		return c.query(value)
	}
	return nil
}

// addFamily adds every table of the family name, with the states st.
func (c *selection) addFamily(name string, st uint32) {
	c.kind = kindNames[name]
	if c.v4 && c.v6 {
		c.family = 0
	}
	if name == "link" {
		name = "packet"
	}
	c.late |= tableNames[name]
	c.base |= st
}

// setFamily chooses the family of IP. The last of -4 and -6 wins, but an option
// such as -x after both keeps both.
func (c *selection) setFamily(family int) {
	c.v4, c.v6 = c.v4 || family == 4, c.v6 || family == 6
	c.family, c.inet = family, true
	c.kind = kindNames[map[int]string{4: "inet", 6: "inet6"}[family]]
	c.base |= inUse
}

// query reads the list of -A. The first -A takes the place of the tables and the
// states of the options before it, such as -t.
func (c *selection) query(list string) error {
	if !c.queried {
		c.queried, c.tables, c.named, c.base = true, 0, 0, 0
	}
	for name := range strings.SplitSeq(list, ",") {
		word, no := strings.CutPrefix(name, "!")
		if word == "tipc" {
			return failure("--tipc: %s", left["tipc"])
		}
		t, ok := tableNames[word]
		if !ok {
			return usageError("%q is illegal socket table id", word)
		}
		if no {
			c.tables &^= t
			c.named &^= t
			continue
		}
		c.tables |= t
		if word != "all" && word != "inet" {
			c.named |= t
		}
		c.base |= inUse
	}
	return nil
}

// states reads the leading words "state X" and "exclude X" of args, and
// returns the other words. Such a word wins over -a, -l and -B.
func (c *selection) states(args []string) ([]string, error) {
	var mask uint32
	given := false
	for len(args) > 0 && (args[0] == "state" || args[0] == "exclude") {
		if len(args) == 1 {
			return nil, &fatal{status: statusUsage, text: "Command line is not complete. Try option \"help\"\n"}
		}
		st, ok := stateNames[strings.ToLower(args[1])]
		if !ok {
			return nil, &fatal{status: statusUsage, text: "ss: wrong state name: " + cleanWord(args[1]) + "\n"}
		}
		switch {
		case args[0] == "state":
			mask |= st
		case !given:
			mask = allStates &^ st
		default:
			mask &^= st
		}
		given = true
		args = args[2:]
	}
	if given {
		c.mask, c.noState = mask, mask == 0
	}
	return args, nil
}

// finish works out the tables and the states after the whole command line.
func (c *selection) finish() error {
	if !c.queried && c.tables|c.late == 0 && !c.inet {
		c.tables = allTables
		c.base = inUse
		c.noState = false
	}
	for _, family := range []tableSet{unixTables, packetTables, netlinkTable, vsockTables, xdpTable} {
		// A family brings all its tables, unless -A chose some of them.
		if c.late&family != 0 && c.tables&family == 0 {
			c.tables |= family
			c.named |= family
		}
	}
	if c.inet && c.tables&inetTables == 0 {
		c.tables |= inetTables
	}
	if c.queried {
		c.base = inUse
	}
	if c.noState {
		// Without a state left, each table brings its own states.
		c.base = 0
		if c.inet {
			c.base = inUse
		}
		for _, t := range []struct {
			tables tableSet
			states uint32
		}{
			{tcpTable | mptcpTable | sctpTable | unixStream | unixSeqpacket | vsockTables, inUse},
			{udpTable | rawTable, estabState},
			{unixDgram | packetTables | netlinkTable | xdpTable, closedState},
		} {
			if c.tables&t.tables != 0 {
				c.base |= t.states
			}
		}
	}
	if c.mask == 0 {
		c.mask = c.base
	}
	if c.tables == 0 {
		return &fatal{status: 0, text: "ss: no socket tables to show with such filter.\n"}
	}
	return nil
}

// stateOnly reports whether the states to list are st and the closed ones, or
// st only, as -l asks for.
func (c *selection) stateOnly(st int) bool {
	return c.mask&(1<<st) != 0 && c.mask&^(1<<st|closedState) == 0
}

// showNetid reports whether the output has the column Netid.
func (c *selection) showNetid() bool { return bits.OnesCount32(uint32(c.tables)) > 1 }

// showState reports whether the output has the column State.
func (c *selection) showState() bool { return bits.OnesCount32(c.mask) > 1 }

// wants reports whether the type of the socket x is one that the selection
// lists. A type without a table of its own counts as the one of datagrams.
func (c *selection) wants(x *applet.Socket) bool {
	stream, seq, other := tableSet(0), tableSet(0), tableSet(0)
	switch x.Kind {
	case applet.SocketUnix:
		stream, seq, other = unixStream, unixSeqpacket, unixDgram
	case applet.SocketPacket:
		if x.Type == applet.SocketRawType {
			return c.tables&packetRaw != 0
		}
		return c.tables&packetDgram != 0
	case applet.SocketVsock:
		// A table for the type SOCK_SEQPACKET is not there.
		stream, seq, other = vsockStream, vsockTables, vsockDgram
	default:
		return true
	}
	switch x.Type {
	case applet.SocketStream:
		return c.tables&stream != 0
	case applet.SocketSeqpacket:
		return c.tables&seq != 0
	}
	return c.tables&other != 0
}
