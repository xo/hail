package applet

import (
	"fmt"
	"net/netip"
)

// NetConfig reads and changes the configuration of the network of the
// system: the links, the addresses, the routes, the neighbors and the rules
// of routing, for ip. On Linux it speaks rtnetlink. On macOS and the BSD
// systems it reads the routing socket and changes nothing. A test gives a
// fake.
type NetConfig interface {
	// Dump returns the objects of the kind kind for the address family
	// family: unix.AF_INET, unix.AF_INET6, or 0 for every family.
	Dump(kind NetKind, family int) (*NetObjects, error)
	// Change makes the change c, which needs root on most systems.
	Change(c NetChange) error
	// NSID returns the identifier that the namespace of the network of
	// the caller gives to the namespace that the open file f names, such
	// as a file of /var/run/netns, as RTM_GETNSID answers. f has a method
	// Fd() uintptr where the namespace is one of the system. NSID returns
	// -1 for a namespace that has no identifier.
	NSID(f any) (int32, error)
}

// NetKind is a kind of object of [NetConfig].
type NetKind int

// The kinds of objects of [NetConfig].
const (
	NetLinks NetKind = iota
	NetAddrs
	NetRoutes
	NetNeighbors
	NetRules
)

// NetObjects holds the objects that [NetConfig.Dump] returns. Only the
// slice of the kind that was asked for is filled.
type NetObjects struct {
	Links     []Link
	Addrs     []Addr
	Routes    []Route
	Neighbors []Neighbor
	Rules     []Rule
}

// Link is a network interface, as RTM_NEWLINK gives it.
type Link struct {
	Index int
	Name  string
	// Flags are the flags IFF_* of the interface.
	Flags uint32
	MTU   uint32
	Qdisc string
	// OperState is the state IF_OPER_*, and LinkMode the mode
	// IF_LINK_MODE_*.
	OperState, LinkMode uint8
	Group               uint32
	HasGroup            bool
	TxQLen              uint32
	HasTxQLen           bool
	// Type is the hardware type ARPHRD_*.
	Type uint16
	// Addr and Broadcast are the addresses of the hardware, and PermAddr
	// the permanent address, when it differs.
	Addr, Broadcast, PermAddr []byte
	// Master is the index of the master, such as a bridge, or 0.
	Master int
	// Parent is the index of the link that the link sits on, such as the
	// peer of a veth, or 0. HasParent is true when the kernel names a
	// parent, which a tunnel names as 0 when it has none.
	Parent    int
	HasParent bool
	// NetNSID is the identifier of the namespace of the parent, when
	// HasNetNSID is true.
	NetNSID    int32
	HasNetNSID bool
	AltNames   []string
	// Kind is the kind of a virtual link, such as "veth" or "bridge".
	Kind string
	// InfoData holds the attributes IFLA_INFO_DATA of a virtual link as
	// the kernel gives them. What they hold depends on Kind.
	InfoData []byte
	// SlaveKind is the kind of the master of a port, such as "bridge" or
	// "bond". SlaveData holds the attributes IFLA_INFO_SLAVE_DATA of the
	// port as the kernel gives them.
	SlaveKind string
	SlaveData []byte
	// Stats holds the counters, or nil.
	Stats *LinkStats
	// Details holds what ip -d prints, when HasDetails is true.
	Details    LinkDetails
	HasDetails bool
}

// LinkDetails holds the attributes of a link that ip -d prints.
type LinkDetails struct {
	Promiscuity, Allmulti, MinMTU, MaxMTU uint32
	NumTxQueues, NumRxQueues              uint32
	GSOMaxSize, GSOMaxSegs                uint32
	TSOMaxSize, TSOMaxSegs                uint32
	GROMaxSize                            uint32
	GSOIPv4MaxSize, GROIPv4MaxSize        uint32
	// NetNSImmutable is true when the link cannot move to another
	// namespace.
	NetNSImmutable bool
	// AddrGenMode is the mode IN6_ADDR_GEN_MODE_* of the addresses of
	// IPv6, when HasGenMode is true.
	AddrGenMode uint8
	HasGenMode  bool
	// ParentBus and ParentDev name the device of the link, such as "pci"
	// and "0000:0e:00.0".
	ParentBus, ParentDev string
}

// LinkStats holds the counters of a link, as struct rtnl_link_stats64
// holds them.
type LinkStats struct {
	RxPackets, TxPackets, RxBytes, TxBytes         uint64
	RxErrors, TxErrors, RxDropped, TxDropped       uint64
	Multicast, Collisions                          uint64
	RxLengthErrors, RxOverErrors, RxCRCErrors      uint64
	RxFrameErrors, RxFIFOErrors, RxMissedErrors    uint64
	TxAbortedErrors, TxCarrierErrors, TxFIFOErrors uint64
	TxHeartbeatErrors, TxWindowErrors              uint64
	RxCompressed, TxCompressed, RxNoHandler        uint64
	// CarrierChanges counts the changes of the carrier, when
	// HasCarrierChanges is true.
	CarrierChanges    uint64
	HasCarrierChanges bool
}

// Addr is an address of a link, as RTM_NEWADDR gives it.
type Addr struct {
	Index  int
	Family int
	// Local is the address, and Prefix its length.
	Local  netip.Addr
	Prefix int
	// Peer is the address of the other end of a point to point link,
	// when it differs from Local.
	Peer      netip.Addr
	Broadcast netip.Addr
	Anycast   netip.Addr
	Label     string
	// Scope is the scope RT_SCOPE_*.
	Scope uint8
	// Flags are the flags IFA_F_*.
	Flags uint32
	// Valid and Preferred are the lifetimes in seconds. 0xffffffff is
	// forever.
	Valid, Preferred uint32
	Metric           uint32
	HasMetric        bool
	// Proto is the protocol IFAPROT_* that made the address, when
	// HasProto is true.
	Proto    uint8
	HasProto bool
}

// Route is a route, as RTM_NEWROUTE gives it.
type Route struct {
	Family int
	// Dst is the destination, and DstLen its length. A route without
	// Dst is the default route.
	Dst    netip.Addr
	DstLen int
	Src    netip.Addr
	SrcLen int
	TOS    uint8
	Table  uint32
	// Protocol is RTPROT_*, Scope RT_SCOPE_* and Type RTN_*.
	Protocol, Scope, Type uint8
	// Flags are the flags RTNH_F_* and RTM_F_*.
	Flags    uint32
	Gateway  netip.Addr
	OutIndex int
	PrefSrc  netip.Addr
	Metric   uint32
	// HasMetric is true when the kernel gave the priority.
	HasMetric bool
	// Pref is the preference of a route of IPv6, ICMPV6_ROUTER_PREF_*,
	// when HasPref is true.
	Pref    uint8
	HasPref bool
	// AdvMSS, Window and RTT are the metrics RTA_METRICS of the route: the
	// segment size to tell the peer, the limit of the window, and the round
	// trip time in units of 1/8 ms. Each is 0 when the route does not set
	// it. HasMetrics is true when the system says so for each route.
	AdvMSS, Window, RTT uint32
	HasMetrics          bool
	// Nexthops holds the next hops of a route with many.
	Nexthops []Nexthop
}

// Nexthop is one next hop of a route with many.
type Nexthop struct {
	Gateway  netip.Addr
	OutIndex int
	Weight   int
	Flags    uint8
}

// Neighbor is an entry of the table of neighbors, as RTM_NEWNEIGH gives
// it.
type Neighbor struct {
	Family int
	Index  int
	Dst    netip.Addr
	LLAddr []byte
	// State is the state NUD_*, and Flags the flags NTF_*.
	State uint16
	Flags uint8
	// Probes is the number of probes, and RefCnt the count of users.
	Probes, RefCnt uint32
	// Used, Confirmed and Updated are the ages in hundredths of a
	// second, when HasCache is true.
	Used, Confirmed, Updated uint32
	HasCache, HasProbes      bool
}

// Rule is a rule of routing, as RTM_NEWRULE gives it.
type Rule struct {
	Family   int
	Priority uint32
	// Src and Dst are the prefixes that the rule matches, with their
	// lengths. A zero length matches every address.
	Src            netip.Addr
	SrcLen         int
	Dst            netip.Addr
	DstLen         int
	TOS            uint8
	Table          uint32
	Action         uint8
	Flags          uint32
	Mark, Mask     uint32
	HasMark        bool
	HasMask        bool
	IIf, OIf       string
	Goto           uint32
	Protocol       uint8
	HasProtocol    bool
	SuppressPrefix int32
	HasSuppress    bool
}

// NetChange is a change of the configuration of the network. Op names the
// change, and the field of its kind holds the object.
type NetChange struct {
	Op NetOp
	// Link holds the link of NetSetLink: its index, and the fields that
	// Set names.
	Link Link
	// Set names the fields of Link that NetSetLink changes.
	Set      LinkFields
	Addr     Addr
	Route    Route
	Neighbor Neighbor
	Rule     Rule
}

// NetOp is a kind of [NetChange].
type NetOp int

// The kinds of [NetChange].
const (
	NetSetLink NetOp = iota
	NetAddAddr
	NetDelAddr
	NetAddRoute
	NetDelRoute
	NetAddNeighbor
	NetDelNeighbor
	NetAddRule
	NetDelRule
)

// LinkFields names fields of a [Link] that NetSetLink changes.
type LinkFields uint32

// The fields of a [Link] that NetSetLink changes.
const (
	// SetUp sets or clears the flag IFF_UP from Flags.
	SetUp LinkFields = 1 << iota
	SetMTU
	SetName
	SetTxQLen
	SetAddr
)

// NetConfigOf returns the part NetConfig of the host of inv. A host
// without one gives a part that fails with an error that wraps
// errors.ErrUnsupported.
func (inv *Invocation) NetConfigOf() NetConfig {
	if inv.Host.NetConfig != nil {
		return inv.Host.NetConfig
	}
	return noNetConfig{}
}

// noNetConfig is the part NetConfig of a platform that lacks it.
type noNetConfig struct{}

// Dump fails.
func (noNetConfig) Dump(NetKind, int) (*NetObjects, error) {
	return nil, fmt.Errorf("netlink: %w", unsupported)
}

// Change fails.
func (noNetConfig) Change(NetChange) error {
	return fmt.Errorf("netlink: %w", unsupported)
}

// NSID fails.
func (noNetConfig) NSID(any) (int32, error) {
	return 0, fmt.Errorf("netlink: %w", unsupported)
}
