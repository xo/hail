package applet

import (
	"bytes"
	"net/netip"
	"reflect"
	"testing"
)

// darwinFlags holds the flags RTF_* of macOS that differ between the
// systems.
var darwinFlags = rtFlags{
	cloned:    0x20000,
	ifScope:   0x1000000,
	local:     0x200000,
	broadcast: 0x400000,
	multicast: 0x800000,
}

// The flags RTF_* of the routes of the tests, as netstat -rn of macOS
// writes them.
const (
	rtfUGSc  = bsdRTFUp | bsdRTFGateway | bsdRTFStatic | 0x100
	rtfUCS   = bsdRTFUp | bsdRTFStatic | 0x100
	rtfUH    = bsdRTFUp | bsdRTFHost
	rtfUHLWI = bsdRTFUp | bsdRTFHost | bsdRTFLLInfo | 0x20000 | 0x1000000
)

// macLinks holds the links of a Mac: the loopback, a link of Ethernet
// that is up, one without a carrier, a tunnel of a VPN, and a bridge that
// is down.
func macLinks() []rtLink {
	return []rtLink{
		{index: 1, name: "lo0", flags: 0x8049, typ: bsdIFTLoop, mtu: 16384},
		{index: 4, name: "en0", flags: 0x8863, typ: 0x6, mtu: 1500, hw: []byte{0xa4, 0x83, 0xe7, 0, 0, 1}, state: rtStateUp, stats: LinkStats{RxBytes: 7}},
		{index: 5, name: "en1", flags: 0x8863, typ: 0x6, mtu: 1500, hw: []byte{0xa4, 0x83, 0xe7, 0, 0, 2}, state: rtStateDown},
		{index: 9, name: "utun0", flags: 0x8051, typ: 0x1, mtu: 1380},
		{index: 10, name: "bridge0", flags: 0x8822, typ: 0xd1, mtu: 1500, hw: []byte{0x36, 0, 0, 0, 0, 3}},
	}
}

// macAddrs holds the addresses of the links of macLinks.
func macAddrs() []rtAddr {
	ip := netip.MustParseAddr
	return []rtAddr{
		{index: 1, addr: ip("127.0.0.1"), mask: ip("255.0.0.0")},
		{index: 1, addr: ip("::1"), mask: ip("ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff")},
		{index: 1, addr: ip("fe80::1"), mask: ip("ffff:ffff:ffff:ffff::")},
		{index: 4, addr: ip("fe80::1c2b:3a4d:5e6f:7a8b"), mask: ip("ffff:ffff:ffff:ffff::")},
		{index: 4, addr: ip("192.168.1.5"), mask: ip("255.255.255.0"), brd: ip("192.168.1.255")},
		{index: 9, addr: ip("10.8.0.2"), mask: ip("255.255.255.255"), brd: ip("10.8.0.1")},
		// macOS gives :: as the other end of a tunnel of IPv6
		{index: 9, addr: ip("fe80::fd42:7ec7:79bb:2834"), mask: ip("ffff:ffff:ffff:ffff::"), brd: ip("::")},
	}
}

func TestRouteLinks(t *testing.T) {
	ether := func(last byte) []byte { return []byte{0xa4, 0x83, 0xe7, 0, 0, last} }
	brd := bytes.Repeat([]byte{0xff}, 6)
	want := []Link{
		{Index: 1, Name: "lo0", Flags: 0x11049, MTU: 16384, OperState: linuxOperUnknown, Type: linuxARPHRDLoopback, Addr: make([]byte, 6), Broadcast: make([]byte, 6)},
		{Index: 4, Name: "en0", Flags: 0x11043, MTU: 1500, OperState: linuxOperUp, Type: linuxARPHRDEther, Addr: ether(1), Broadcast: brd},
		{Index: 5, Name: "en1", Flags: 0x1003, MTU: 1500, OperState: linuxOperDown, Type: linuxARPHRDEther, Addr: ether(2), Broadcast: brd},
		{Index: 9, Name: "utun0", Flags: 0x11051, MTU: 1380, OperState: linuxOperUnknown, Type: linuxARPHRDNone},
		{Index: 10, Name: "bridge0", Flags: 0x1002, MTU: 1500, OperState: linuxOperDown, Type: linuxARPHRDEther, Addr: []byte{0x36, 0, 0, 0, 0, 3}, Broadcast: brd},
	}
	links := macLinks()
	for i := range links {
		got := links[i].link()
		if got.Stats == nil || *got.Stats != links[i].stats {
			t.Errorf("%s: counters %+v, want %+v", got.Name, got.Stats, links[i].stats)
		}
		got.Stats = nil
		if !reflect.DeepEqual(got, want[i]) {
			t.Errorf("%s:\n got %+v\nwant %+v", got.Name, got, want[i])
		}
	}
}

func TestRouteAddrs(t *testing.T) {
	ip := netip.MustParseAddr
	forever := func(a Addr) Addr {
		a.Flags, a.Valid, a.Preferred = linuxIFAFPermanent, linuxForever, linuxForever
		return a
	}
	want := []Addr{
		forever(Addr{Index: 1, Family: linuxAFInet, Local: ip("127.0.0.1"), Prefix: 8, Scope: linuxScopeHost, Label: "lo0"}),
		forever(Addr{Index: 4, Family: linuxAFInet, Local: ip("192.168.1.5"), Prefix: 24, Broadcast: ip("192.168.1.255"), Label: "en0"}),
		forever(Addr{Index: 9, Family: linuxAFInet, Local: ip("10.8.0.2"), Prefix: 32, Peer: ip("10.8.0.1"), Label: "utun0"}),
		forever(Addr{Index: 1, Family: linuxAFInet6, Local: ip("::1"), Prefix: 128, Scope: linuxScopeHost}),
		forever(Addr{Index: 1, Family: linuxAFInet6, Local: ip("fe80::1"), Prefix: 64, Scope: linuxScopeLink}),
		forever(Addr{Index: 4, Family: linuxAFInet6, Local: ip("fe80::1c2b:3a4d:5e6f:7a8b"), Prefix: 64, Scope: linuxScopeLink}),
		forever(Addr{Index: 9, Family: linuxAFInet6, Local: ip("fe80::fd42:7ec7:79bb:2834"), Prefix: 64, Scope: linuxScopeLink}),
	}
	got := rtAddrs(macLinks(), macAddrs(), 0)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("addresses:\n got %+v\nwant %+v", got, want)
	}
	for _, a := range rtAddrs(macLinks(), macAddrs(), linuxAFInet6) {
		if a.Family != linuxAFInet6 {
			t.Errorf("address %v in a dump of IPv6", a.Local)
		}
	}
}

func TestRouteRoutes(t *testing.T) {
	ip := netip.MustParseAddr
	routes := []rtRoute{
		{flags: rtfUGSc, index: 4, dst: ip("0.0.0.0"), mask: ip("0.0.0.0"), gw: ip("192.168.1.1")},
		// the same default route, bound to en0
		{flags: rtfUGSc | darwinFlags.ifScope, index: 4, dst: ip("0.0.0.0"), mask: ip("0.0.0.0"), gw: ip("192.168.1.1")},
		// a default route bound to a tunnel, with no route that it repeats
		{flags: rtfUGSc | darwinFlags.ifScope, index: 9, dst: ip("0.0.0.0"), mask: ip("0.0.0.0"), gw: ip("10.8.0.1")},
		{flags: rtfUCS, index: 1, dst: ip("127.0.0.0"), mask: ip("255.0.0.0"), gw: ip("127.0.0.1")},
		{flags: rtfUH, index: 1, dst: ip("127.0.0.1"), gw: ip("127.0.0.1")},
		{flags: rtfUCS, index: 4, dst: ip("169.254.0.0"), mask: ip("255.255.0.0"), gwLink: true},
		{flags: rtfUCS, index: 4, dst: ip("192.168.1.0"), mask: ip("255.255.255.0"), gwLink: true},
		{flags: rtfUHLWI, index: 4, dst: ip("192.168.1.1"), gwLink: true, hw: []byte{1, 2, 3, 4, 5, 6}},
		{flags: rtfUCS, index: 4, dst: ip("192.168.1.5"), mask: ip("255.255.255.255"), gwLink: true},
		{flags: rtfUCS | darwinFlags.multicast, index: 4, dst: ip("224.0.0.0"), mask: ip("240.0.0.0"), gwLink: true},
		{flags: rtfUCS, index: 4, dst: ip("255.255.255.255"), mask: ip("255.255.255.255"), gwLink: true},
		{flags: bsdRTFUp | bsdRTFGateway | bsdRTFStatic | bsdRTFBlackhole, index: 1, dst: ip("10.99.0.0"), mask: ip("255.255.0.0"), gw: ip("127.0.0.1")},
		{flags: rtfUGSc | darwinFlags.ifScope, index: 9, dst: ip("::"), mask: ip("::"), gw: ip("fe80::")},
		{flags: rtfUH, index: 1, dst: ip("::1"), gw: ip("::1")},
		{flags: rtfUCS | darwinFlags.ifScope, index: 4, dst: ip("fe80::"), mask: ip("ffff:ffff:ffff:ffff::"), gwLink: true},
		// macOS marks the route of a local address of IPv6 as an entry of
		// the cache, on lo0
		{flags: rtfUH | bsdRTFLLInfo | darwinFlags.local | darwinFlags.ifScope, index: 1, dst: ip("fe80::1c2b:3a4d:5e6f:7a8b"), gwLink: true, hw: []byte{0xa4, 0x83, 0xe7, 0, 0, 1}},
		// an entry of the ARP cache, with an old error that macOS leaves
		{flags: rtfUHLWI, index: 4, dst: ip("192.168.1.1"), gwLink: true, hw: []byte{1, 2, 3, 4, 5, 6}},
	}
	route := func(r Route) Route {
		if r.Family == 0 {
			r.Family = linuxAFInet
		}
		if r.Table == 0 {
			r.Table = linuxTableMain
		}
		if r.Type == 0 {
			r.Type = linuxRTNUnicast
		}
		if r.Protocol == 0 {
			r.Protocol = linuxProtBoot
		}
		return r
	}
	want := []Route{
		route(Route{Dst: ip("0.0.0.0"), Gateway: ip("192.168.1.1"), OutIndex: 4}),
		route(Route{Dst: ip("0.0.0.0"), Gateway: ip("10.8.0.1"), OutIndex: 9}),
		route(Route{Dst: ip("127.0.0.0"), DstLen: 8, OutIndex: 1, Table: linuxTableLocal, Type: linuxRTNLocal, Scope: linuxScopeHost, PrefSrc: ip("127.0.0.1")}),
		route(Route{Dst: ip("127.0.0.1"), DstLen: 32, OutIndex: 1, Table: linuxTableLocal, Type: linuxRTNLocal, Scope: linuxScopeHost, PrefSrc: ip("127.0.0.1"), Protocol: linuxProtKernel}),
		route(Route{Dst: ip("169.254.0.0"), DstLen: 16, OutIndex: 4, Scope: linuxScopeLink}),
		route(Route{Dst: ip("192.168.1.0"), DstLen: 24, OutIndex: 4, Scope: linuxScopeLink, PrefSrc: ip("192.168.1.5")}),
		route(Route{Dst: ip("192.168.1.5"), DstLen: 32, OutIndex: 4, Table: linuxTableLocal, Type: linuxRTNLocal, Scope: linuxScopeHost, PrefSrc: ip("192.168.1.5")}),
		route(Route{Dst: ip("224.0.0.0"), DstLen: 4, OutIndex: 4, Table: linuxTableLocal, Type: linuxRTNMulticast}),
		route(Route{Dst: ip("255.255.255.255"), DstLen: 32, OutIndex: 4, Table: linuxTableLocal, Type: linuxRTNBroadcast, Scope: linuxScopeLink}),
		route(Route{Dst: ip("10.99.0.0"), DstLen: 16, Type: linuxRTNBlackhole}),
		route(Route{Family: linuxAFInet6, Dst: ip("::"), Gateway: ip("fe80::"), OutIndex: 9}),
		route(Route{Family: linuxAFInet6, Dst: ip("::1"), DstLen: 128, OutIndex: 1, Table: linuxTableLocal, Type: linuxRTNLocal, Protocol: linuxProtKernel}),
		route(Route{Family: linuxAFInet6, Dst: ip("fe80::"), DstLen: 64, OutIndex: 4}),
		route(Route{Family: linuxAFInet6, Dst: ip("fe80::1c2b:3a4d:5e6f:7a8b"), DstLen: 128, OutIndex: 4, Table: linuxTableLocal, Type: linuxRTNLocal, Protocol: linuxProtKernel}),
	}
	got := rtRoutes(macLinks(), macAddrs(), routes, 0, darwinFlags)
	if len(got) != len(want) {
		t.Errorf("%d routes, want %d:\n%+v", len(got), len(want), got)
	}
	for i := range min(len(got), len(want)) {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("route %d:\n got %+v\nwant %+v", i, got[i], want[i])
		}
	}
	for _, r := range rtRoutes(macLinks(), macAddrs(), routes, linuxAFInet6, darwinFlags) {
		if r.Family != linuxAFInet6 {
			t.Errorf("route to %v in a dump of IPv6", r.Dst)
		}
	}
}

func TestRouteNeighbors(t *testing.T) {
	ip := netip.MustParseAddr
	hw := []byte{0xa4, 0x83, 0xe7, 0, 0, 9}
	entries := []rtRoute{
		{flags: rtfUHLWI, index: 4, dst: ip("192.168.1.1"), gwLink: true, hw: hw},
		{flags: rtfUHLWI, index: 4, dst: ip("192.168.1.7"), gwLink: true},
		{flags: rtfUHLWI, index: 4, dst: ip("192.168.1.255"), gwLink: true, hw: bytes.Repeat([]byte{0xff}, 6)},
		{flags: rtfUHLWI, index: 4, dst: ip("224.0.0.251"), gwLink: true, hw: []byte{1, 0, 0x5e, 0, 0, 0xfb}},
		{flags: rtfUHLWI, index: 1, dst: ip("192.168.1.5"), gwLink: true, hw: hw},
		{flags: rtfUHLWI | bsdRTFStatic, index: 4, dst: ip("192.168.1.9"), gwLink: true, hw: hw},
		{flags: rtfUHLWI, index: 4, dst: ip("fe80::1"), gwLink: true, hw: hw},
	}
	want := []Neighbor{
		{Family: linuxAFInet, Index: 4, Dst: ip("192.168.1.1"), LLAddr: hw, State: linuxNUDReachable},
		{Family: linuxAFInet, Index: 4, Dst: ip("192.168.1.7"), State: linuxNUDIncomplete},
		{Family: linuxAFInet, Index: 4, Dst: ip("192.168.1.9"), LLAddr: hw, State: linuxNUDPermanent},
		{Family: linuxAFInet6, Index: 4, Dst: ip("fe80::1"), LLAddr: hw, State: linuxNUDReachable},
	}
	// fe80::1 is an address of lo0, so the last entry stays only when the
	// addresses of lo0 are not known.
	got := rtNeighbors(macLinks(), macAddrs()[4:], entries, 0, darwinFlags)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("neighbors:\n got %+v\nwant %+v", got, want)
	}
	got = rtNeighbors(macLinks(), macAddrs()[4:], entries, linuxAFInet6, darwinFlags)
	if !reflect.DeepEqual(got, want[3:]) {
		t.Errorf("neighbors of IPv6:\n got %+v\nwant %+v", got, want[3:])
	}
}

func TestMaskLen(t *testing.T) {
	ip := netip.MustParseAddr
	tests := []struct {
		mask, addr string
		want       int
	}{
		{"255.255.255.0", "10.0.0.0", 24},
		{"255.255.240.0", "10.0.0.0", 20},
		{"0.0.0.0", "0.0.0.0", 0},
		{"ffff:ffff:ffff:ffff::", "fe80::", 64},
		{"255.0.255.0", "10.0.0.0", 8},
	}
	for _, tt := range tests {
		if got := maskLen(ip(tt.mask), ip(tt.addr)); got != tt.want {
			t.Errorf("maskLen(%s, %s) = %d, want %d", tt.mask, tt.addr, got, tt.want)
		}
	}
	if got := maskLen(netip.Addr{}, ip("10.0.0.1")); got != 32 {
		t.Errorf("maskLen without a mask = %d, want 32", got)
	}
}
