package ip

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// The numbers of the kernel that ip names. They are the same on every
// system that has rtnetlink, so the applet holds them rather than take
// them from golang.org/x/sys/unix, which builds only on Linux.
const (
	afInet   = 2
	afInet6  = 10
	afPacket = 17

	iffUp      = 0x1
	iffRunning = 0x40

	tableDefault = 253
	tableMain    = 254
	tableLocal   = 255

	rtnUnicast = 1
	rtnLocal   = 2

	rtprotBoot   = 3
	rtprotKernel = 2

	nudNoarp     = 0x40
	nudPermanent = 0x80

	ifaFSecondary = 0x01
	ifaFPermanent = 0x80

	frActToTbl = 1
	frActGoto  = 2

	fibRuleInvert = 0x2
)

// ifFlags names the flags IFF_* of a link, in the order that ip writes
// them.
var ifFlags = []struct {
	bit  uint32
	name string
}{
	{0x8, "LOOPBACK"}, {0x2, "BROADCAST"}, {0x10, "POINTOPOINT"},
	{0x1000, "MULTICAST"}, {0x80, "NOARP"}, {0x200, "ALLMULTI"},
	{0x100, "PROMISC"}, {0x400, "MASTER"}, {0x800, "SLAVE"},
	{0x4, "DEBUG"}, {0x8000, "DYNAMIC"}, {0x4000, "AUTOMEDIA"},
	{0x2000, "PORTSEL"}, {0x20, "NOTRAILERS"}, {0x1, "UP"},
	{0x10000, "LOWER_UP"}, {0x20000, "DORMANT"}, {0x40000, "ECHO"},
}

// linkFlags returns the names of the flags of a link, as ip writes them.
// An interface that is up without a carrier starts with NO-CARRIER.
func linkFlags(flags uint32) []string {
	var names []string
	if flags&iffUp != 0 && flags&iffRunning == 0 {
		names = append(names, "NO-CARRIER")
	}
	flags &^= iffRunning
	for _, f := range ifFlags {
		if flags&f.bit != 0 {
			names = append(names, f.name)
			flags &^= f.bit
		}
	}
	if flags != 0 {
		names = append(names, fmt.Sprintf("%x", flags))
	}
	return names
}

// operStates names the states IF_OPER_* of a link.
var operStates = []string{"UNKNOWN", "NOTPRESENT", "DOWN", "LOWERLAYERDOWN", "TESTING", "DORMANT", "UP"}

// operState returns the name of the state s.
func operState(s uint8) string {
	if int(s) < len(operStates) {
		return operStates[s]
	}
	return strconv.Itoa(int(s))
}

// linkMode returns the name of the mode IF_LINK_MODE_* m.
func linkMode(m uint8) string {
	switch m {
	case 0:
		return "DEFAULT"
	case 1:
		return "DORMANT"
	case 2:
		return "TESTING"
	}
	return "none"
}

// group returns the name of the group of links g.
func group(g uint32) string {
	if g == 0 {
		return "default"
	}
	return strconv.FormatUint(uint64(g), 10)
}

// linkTypes names the types ARPHRD_* of the hardware of a link.
var linkTypes = map[uint16]string{
	0: "netrom", 1: "ether", 2: "eether", 3: "ax25", 4: "pronet", 5: "chaos",
	6: "ieee802", 7: "arcnet", 8: "atalk", 15: "dlci", 19: "atm",
	23: "metricom", 24: "ieee1394", 27: "eui64", 32: "infiniband",
	256: "slip", 257: "cslip", 258: "slip6", 259: "cslip6", 260: "rsrvd",
	264: "adapt", 270: "rose", 271: "x25", 272: "hwx25", 280: "can",
	512: "ppp", 513: "cisco", 516: "lapb", 517: "ddcmp", 518: "rawhdlc",
	519: "rawip", 768: "ipip", 769: "tunnel6", 770: "frad", 771: "skip",
	772: "loopback", 773: "localtlk", 774: "fddi", 775: "bif", 776: "sit",
	777: "ip/ddp", 778: "gre", 779: "pimreg", 780: "hippi", 781: "ash",
	782: "econet", 783: "irda", 784: "fcpp", 785: "fcal", 786: "fcpl",
	787: "fcfb0", 800: "tr", 801: "ieee802.11", 802: "ieee802.11/prism",
	803: "ieee802.11/radiotap", 804: "ieee802.15.4",
	805: "ieee802.15.4/monitor", 820: "phonet", 821: "phonet_pipe",
	822: "caif", 823: "gre6", 824: "netlink", 825: "6lowpan",
	826: "vsockmon", 0xfffe: "none", 0xffff: "void",
}

// linkType returns the name of the type of hardware t.
func linkType(t uint16) string {
	if n, ok := linkTypes[t]; ok {
		return n
	}
	return fmt.Sprintf("[%d]", t)
}

// linkAddr returns the address b of a link of the type t. A tunnel of IPv4
// or of IPv6 has an address of IP, and other links an address of
// hardware.
func linkAddr(t uint16, b []byte) string {
	switch {
	case len(b) == 4 && (t == 768 || t == 776 || t == 778):
		return netip.AddrFrom4([4]byte(b)).String()
	case len(b) == 16 && (t == 769 || t == 823):
		return netip.AddrFrom16([16]byte(b)).String()
	}
	return hwAddr(b)
}

// hwAddr returns the address of hardware b, as 00:11:22:33:44:55.
func hwAddr(b []byte) string {
	var s strings.Builder
	for i, c := range b {
		if i > 0 {
			s.WriteByte(':')
		}
		fmt.Fprintf(&s, "%02x", c)
	}
	return s.String()
}

// scopes names the scopes RT_SCOPE_*.
var scopes = map[uint8]string{0: "global", 200: "site", 253: "link", 254: "host", 255: "nowhere"}

// scope returns the name of the scope s.
func scope(s uint8) string {
	if n, ok := scopes[s]; ok {
		return n
	}
	return strconv.Itoa(int(s))
}

// protos names the protocols RTPROT_* of a route.
var protos = map[uint8]string{
	0: "unspec", 1: "redirect", 2: "kernel", 3: "boot", 4: "static",
	8: "gated", 9: "ra", 10: "mrt", 11: "zebra", 12: "bird",
	13: "dnrouted", 14: "xorp", 15: "ntk", 16: "dhcp", 17: "mrouted",
	18: "keepalived", 42: "babel", 99: "openr", 186: "bgp", 187: "isis",
	188: "ospf", 189: "rip", 192: "eigrp",
}

// proto returns the name of the protocol p.
func proto(p uint8) string {
	if n, ok := protos[p]; ok {
		return n
	}
	return strconv.Itoa(int(p))
}

// table returns the name of the table of routes t.
func table(t uint32) string {
	switch t {
	case tableDefault:
		return "default"
	case tableMain:
		return "main"
	case tableLocal:
		return "local"
	}
	return strconv.FormatUint(uint64(t), 10)
}

// routeTypes names the types RTN_* of a route.
var routeTypes = []string{"none", "unicast", "local", "broadcast", "anycast", "multicast", "blackhole", "unreachable", "prohibit", "throw", "nat", "xresolve"}

// routeType returns the name of the type t.
func routeType(t uint8) string {
	if int(t) < len(routeTypes) {
		return routeTypes[t]
	}
	return strconv.Itoa(int(t))
}

// nudStates names the states NUD_* of a neighbor, in the order of their
// bits.
var nudStates = []struct {
	bit  uint16
	name string
}{
	{0x01, "INCOMPLETE"}, {0x02, "REACHABLE"}, {0x04, "STALE"}, {0x08, "DELAY"},
	{0x10, "PROBE"}, {0x20, "FAILED"}, {0x40, "NOARP"}, {0x80, "PERMANENT"},
}

// nudNames returns the names of the state s of a neighbor.
func nudNames(s uint16) []string {
	if s == 0 {
		return []string{"NONE"}
	}
	var names []string
	for _, n := range nudStates {
		if s&n.bit != 0 {
			names = append(names, n.name)
			s &^= n.bit
		}
	}
	if s != 0 {
		names = append(names, fmt.Sprintf("0x%x", s))
	}
	return names
}

// family returns the name of the address family f.
func family(f int) string {
	switch f {
	case afInet:
		return "inet"
	case afInet6:
		return "inet6"
	}
	return strconv.Itoa(f)
}

// prefix returns the address a with the length n, as ip writes a
// destination: without the length when it covers the whole address.
func prefix(a netip.Addr, n int) string {
	if n == a.BitLen() {
		return a.String()
	}
	return fmt.Sprintf("%s/%d", a, n)
}

// matches reports whether arg is a prefix of word, as ip matches a word:
// "li" matches "link".
func matches(arg, word string) bool {
	return arg != "" && len(arg) <= len(word) && word[:len(arg)] == arg
}
