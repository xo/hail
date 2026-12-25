package applet

import (
	"bytes"
	"cmp"
	"net/netip"

	"github.com/xo/hail/internal/ptrsort"
)

// This file turns what the routing socket of macOS and of the BSD systems
// reports into the objects of NetConfig, with the numbers of Linux that ip
// prints. netconfig_bsd.go reads the routing socket. This file builds on
// every system, so that a test on Linux runs it.
//
// The names follow iproute2 on Linux. Where these systems have no such
// object, the choice follows iproute2mac, which runs ip on macOS: a link
// with an address of 6 bytes is an Ethernet link, a link of a tunnel has
// the type none, and a route of the table of the ARP cache is a neighbor
// and not a route.

// The flags RTF_* of a route, the flags IFF_* of a link and the types
// IFT_* of a link that macOS and the BSD systems share.
const (
	bsdRTFUp        = 0x1
	bsdRTFGateway   = 0x2
	bsdRTFHost      = 0x4
	bsdRTFReject    = 0x8
	bsdRTFLLInfo    = 0x400
	bsdRTFStatic    = 0x800
	bsdRTFBlackhole = 0x1000

	bsdIFFUp           = 0x1
	bsdIFFLoopback     = 0x8
	bsdIFFPointToPoint = 0x10
	bsdIFFRunning      = 0x40
	bsdIFFMulticast    = 0x8000
	// bsdIFFSame holds the flags that have the same bits on Linux: UP,
	// BROADCAST, DEBUG, LOOPBACK, POINTOPOINT, RUNNING, NOARP, PROMISC
	// and ALLMULTI.
	bsdIFFSame = 0x3df

	bsdIFTPPP      = 0x17
	bsdIFTLoop     = 0x18
	bsdIFTIEEE1394 = 0x90
)

// The numbers of Linux that ip prints.
const (
	linuxAFInet  = 2
	linuxAFInet6 = 10

	linuxIFFRunning   = 0x40
	linuxIFFMulticast = 0x1000
	linuxIFFLowerUp   = 0x10000

	linuxOperUnknown = 0
	linuxOperDown    = 2
	linuxOperUp      = 6

	linuxARPHRDEther    = 1
	linuxARPHRDIEEE1394 = 24
	linuxARPHRDPPP      = 512
	linuxARPHRDLoopback = 772
	linuxARPHRDNone     = 0xfffe

	linuxScopeLink = 253
	linuxScopeHost = 254

	linuxTableMain  = 254
	linuxTableLocal = 255

	linuxRTNUnicast     = 1
	linuxRTNLocal       = 2
	linuxRTNBroadcast   = 3
	linuxRTNMulticast   = 5
	linuxRTNBlackhole   = 6
	linuxRTNUnreachable = 7

	linuxProtKernel = 2
	linuxProtBoot   = 3

	linuxNUDIncomplete = 0x01
	linuxNUDReachable  = 0x02
	linuxNUDPermanent  = 0x80

	linuxIFAFPermanent = 0x80
	linuxForever       = 0xffffffff
)

// rtLinkState is the state of the carrier of a link.
type rtLinkState int

// The states of the carrier of a link.
const (
	rtStateUnknown rtLinkState = iota
	rtStateDown
	rtStateUp
)

// rtLink is a link, as the routing socket reports it.
type rtLink struct {
	index int
	name  string
	// flags are the flags IFF_* of the system, and typ the type IFT_*.
	flags uint32
	typ   uint8
	mtu   uint32
	// hw is the address of the hardware.
	hw    []byte
	state rtLinkState
	stats LinkStats
}

// rtAddr is an address of a link, as the routing socket reports it. brd
// is the address of broadcast, or of the other end of a point to point
// link.
type rtAddr struct {
	index           int
	addr, mask, brd netip.Addr
}

// rtRoute is a route, or an entry of the table of neighbors, as the
// routing socket reports it.
type rtRoute struct {
	// flags are the flags RTF_* of the system.
	flags int
	index int
	// mask is invalid when the route has no netmask.
	dst, mask, gw netip.Addr
	// gwLink is true when the gateway is the address of a link, and hw
	// holds that address.
	gwLink bool
	hw     []byte
}

// rtFlags holds the flags RTF_* that differ between the systems. A flag
// that a system lacks is 0.
type rtFlags struct {
	cloned, ifScope, local, broadcast, multicast int
}

// link returns the link of l.
func (l *rtLink) link() Link {
	k := Link{
		Index: l.index,
		Name:  l.name,
		Flags: l.flags & bsdIFFSame &^ bsdIFFRunning,
		MTU:   l.mtu,
	}
	if l.flags&bsdIFFMulticast != 0 {
		k.Flags |= linuxIFFMulticast
	}
	switch {
	case l.flags&bsdIFFUp == 0:
		k.OperState = linuxOperDown
	case l.state == rtStateUp:
		k.OperState = linuxOperUp
		k.Flags |= linuxIFFRunning | linuxIFFLowerUp
	case l.state == rtStateDown:
		k.OperState = linuxOperDown
	default:
		k.OperState = linuxOperUnknown
		if l.flags&bsdIFFRunning != 0 {
			k.Flags |= linuxIFFRunning | linuxIFFLowerUp
		}
	}
	switch {
	case l.typ == bsdIFTLoop || l.flags&bsdIFFLoopback != 0:
		k.Type = linuxARPHRDLoopback
		k.Addr, k.Broadcast = make([]byte, 6), make([]byte, 6)
	case l.typ == bsdIFTIEEE1394:
		k.Type, k.Addr = linuxARPHRDIEEE1394, l.hw
	case l.typ == bsdIFTPPP:
		k.Type = linuxARPHRDPPP
	case len(l.hw) == 6:
		k.Type, k.Addr = linuxARPHRDEther, l.hw
		k.Broadcast = bytes.Repeat([]byte{0xff}, 6)
	default:
		k.Type = linuxARPHRDNone
	}
	stats := l.stats
	k.Stats = &stats
	return k
}

// familyOf returns the family of Linux of a, or 0.
func familyOf(a netip.Addr) int {
	switch {
	case a.Is4():
		return linuxAFInet
	case a.Is6():
		return linuxAFInet6
	}
	return 0
}

// maskLen returns the length of the prefix of the netmask mask, or the
// length of a when the mask is invalid. It counts the leading ones.
func maskLen(mask, a netip.Addr) int {
	if !mask.IsValid() {
		return a.BitLen()
	}
	n := 0
	for _, b := range mask.AsSlice() {
		if b == 0xff {
			n += 8
			continue
		}
		for b&0x80 != 0 {
			n++
			b <<= 1
		}
		break
	}
	return min(n, a.BitLen())
}

// addrScope returns the scope RT_SCOPE_* of the address a.
func addrScope(a netip.Addr) uint8 {
	switch {
	case a.IsLoopback():
		return linuxScopeHost
	case a.Is6() && a.IsLinkLocalUnicast():
		return linuxScopeLink
	}
	return 0
}

// rtTables holds what the conversion of routes and neighbors needs to
// know of the links and of their addresses.
type rtTables struct {
	links map[int]*rtLink
	// local holds the index of the link of each local address.
	local map[netip.Addr]int
	addrs []rtAddr
}

// newTables indexes links and addrs.
func newTables(links []rtLink, addrs []rtAddr) *rtTables {
	t := &rtTables{
		links: make(map[int]*rtLink, len(links)),
		local: make(map[netip.Addr]int, len(addrs)),
		addrs: addrs,
	}
	for i := range links {
		t.links[links[i].index] = &links[i]
	}
	for _, a := range addrs {
		t.local[a.addr.WithZone("")] = a.index
	}
	return t
}

// loopback reports whether the link of the index index is a loopback.
func (t *rtTables) loopback(index int) bool {
	l, ok := t.links[index]
	return ok && (l.typ == bsdIFTLoop || l.flags&bsdIFFLoopback != 0)
}

// source returns the first address of the link of the index index in the
// prefix p.
func (t *rtTables) source(index int, p netip.Prefix) netip.Addr {
	for _, a := range t.addrs {
		if a.index == index && p.Contains(a.addr.WithZone("")) {
			return a.addr.WithZone("")
		}
	}
	return netip.Addr{}
}

// rtAddrs returns the addresses of the family family, or of every family
// when family is 0. The addresses of IPv4 come first, as Linux dumps them.
func rtAddrs(links []rtLink, addrs []rtAddr, family int) []Addr {
	t := newTables(links, addrs)
	var out []Addr
	for _, a := range addrs {
		fam := familyOf(a.addr)
		if fam == 0 || family != 0 && fam != family {
			continue
		}
		local := a.addr.WithZone("")
		x := Addr{
			Index:     a.index,
			Family:    fam,
			Local:     local,
			Prefix:    maskLen(a.mask, local),
			Scope:     addrScope(local),
			Flags:     linuxIFAFPermanent,
			Valid:     linuxForever,
			Preferred: linuxForever,
		}
		l := t.links[a.index]
		if brd := a.brd.WithZone(""); brd.IsValid() && !brd.IsUnspecified() && brd != local {
			switch {
			case l != nil && l.flags&bsdIFFPointToPoint != 0:
				x.Peer = brd
			case fam == linuxAFInet:
				x.Broadcast = brd
			}
		}
		if fam == linuxAFInet && l != nil {
			x.Label = l.name
		}
		out = append(out, x)
	}
	ptrsort.StableFunc(out, func(a, b *Addr) int {
		return cmp.Compare(a.Family, b.Family)
	})
	return out
}

// rtKey names a route by its prefix, its gateway and its link, to find a
// route of macOS that the flag RTF_IFSCOPE binds to a link and that
// repeats a route without the flag.
type rtKey struct {
	dst   netip.Prefix
	gw    netip.Addr
	index int
}

// prefixOf returns the prefix of the destination of r.
func prefixOf(r *rtRoute) netip.Prefix {
	dst := r.dst.WithZone("")
	n := maskLen(r.mask, dst)
	if r.flags&bsdRTFHost != 0 {
		n = dst.BitLen()
	}
	p, _ := dst.Prefix(n)
	return p
}

// rtRoutes returns the routes of the family family, or of every family
// when family is 0. A route of the ARP cache, a route that the kernel
// cloned, and a repeated route of macOS bound to a link are left out. A
// route of a local address, of broadcast or of multicast goes to the
// table local, as on Linux. macOS marks the route of a local address of
// IPv6 as an entry of the cache, and that route stays, on the link of the
// address.
func rtRoutes(links []rtLink, addrs []rtAddr, routes []rtRoute, family int, f rtFlags) []Route {
	t := newTables(links, addrs)
	keys := make(map[rtKey]bool)
	for i := range routes {
		r := &routes[i]
		if f.ifScope == 0 || r.flags&f.ifScope == 0 {
			keys[rtKey{prefixOf(r), r.gw.WithZone(""), r.index}] = true
		}
	}
	var out []Route
	for i := range routes {
		r := &routes[i]
		fam := familyOf(r.dst)
		p := prefixOf(r)
		host := p.Bits() == p.Addr().BitLen()
		owner, isLocal := t.local[p.Addr()]
		isLocal = isLocal && host
		switch {
		case fam == 0 || family != 0 && fam != family:
			continue
		case r.flags&bsdRTFUp == 0 || r.flags&(bsdRTFLLInfo|f.cloned) != 0 && !isLocal:
			continue
		case f.ifScope != 0 && r.flags&f.ifScope != 0 && keys[rtKey{prefixOf(r), r.gw.WithZone(""), r.index}]:
			continue
		}
		x := Route{
			Family:   fam,
			Dst:      p.Addr(),
			DstLen:   p.Bits(),
			Table:    linuxTableMain,
			Type:     linuxRTNUnicast,
			Protocol: linuxProtKernel,
			OutIndex: r.index,
		}
		if r.flags&bsdRTFStatic != 0 {
			x.Protocol = linuxProtBoot
		}
		switch {
		case r.flags&bsdRTFBlackhole != 0:
			x.Type, x.OutIndex = linuxRTNBlackhole, 0
		case r.flags&bsdRTFReject != 0:
			x.Type, x.OutIndex = linuxRTNUnreachable, 0
		case f.multicast != 0 && r.flags&f.multicast != 0 || p.Addr().IsMulticast():
			x.Type, x.Table = linuxRTNMulticast, linuxTableLocal
		case f.broadcast != 0 && r.flags&f.broadcast != 0 ||
			fam == linuxAFInet && host && p.Addr() == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
			x.Type, x.Table = linuxRTNBroadcast, linuxTableLocal
			if fam == linuxAFInet {
				x.Scope = linuxScopeLink
			}
		case isLocal || f.local != 0 && r.flags&f.local != 0 || t.loopback(r.index):
			x.Type, x.Table = linuxRTNLocal, linuxTableLocal
			if isLocal {
				x.OutIndex = owner
			}
			if fam == linuxAFInet {
				x.Scope = linuxScopeHost
				x.PrefSrc = t.source(r.index, p)
				if !x.PrefSrc.IsValid() && isLocal {
					x.PrefSrc = p.Addr()
				}
			}
		case r.flags&bsdRTFGateway != 0 && r.gw.IsValid() && !r.gwLink:
			x.Gateway = r.gw.WithZone("")
		case fam == linuxAFInet:
			x.Scope = linuxScopeLink
			x.PrefSrc = t.source(r.index, p)
		}
		out = append(out, x)
	}
	return out
}

// rtNeighbors returns the neighbors of the family family, or of every
// family when family is 0, from the entries of the ARP cache and of the
// cache of the neighbors of IPv6. An entry of a local address, of
// broadcast or of multicast is left out, as Linux keeps none.
func rtNeighbors(links []rtLink, addrs []rtAddr, entries []rtRoute, family int, f rtFlags) []Neighbor {
	t := newTables(links, addrs)
	var out []Neighbor
	for i := range entries {
		e := &entries[i]
		dst := e.dst.WithZone("")
		fam := familyOf(dst)
		_, isLocal := t.local[dst]
		switch {
		case fam == 0 || family != 0 && fam != family:
			continue
		case isLocal || dst.IsMulticast():
			continue
		case f.broadcast != 0 && e.flags&f.broadcast != 0:
			continue
		case len(e.hw) > 0 && bytes.Count(e.hw, []byte{0xff}) == len(e.hw):
			continue
		}
		n := Neighbor{Family: fam, Index: e.index, Dst: dst}
		switch {
		case len(e.hw) == 0:
			n.State = linuxNUDIncomplete
		case e.flags&bsdRTFStatic != 0:
			n.State, n.LLAddr = linuxNUDPermanent, e.hw
		default:
			n.State, n.LLAddr = linuxNUDReachable, e.hw
		}
		out = append(out, n)
	}
	return out
}
