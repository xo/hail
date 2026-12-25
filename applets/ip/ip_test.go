package ip

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"net/netip"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of ip and compares the answers with ip of
// iproute2. The cases need rtnetlink, which only Linux has.
func TestGolden(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the cases need rtnetlink")
	}
	applettest.Golden(t, Ip)
}

// fakeNet is a configuration of the network for the tests. Change records
// each change, or fails with err.
type fakeNet struct {
	objs    applet.NetObjects
	v6Links []applet.Link
	changes []applet.NetChange
	err     error
	// nsids holds the identifiers of the namespaces, by the names of
	// their files.
	nsids map[string]int32
}

func (f *fakeNet) Dump(kind applet.NetKind, fam int) (*applet.NetObjects, error) {
	o := &applet.NetObjects{}
	switch kind {
	case applet.NetLinks:
		o.Links = f.objs.Links
		if fam == afInet6 && f.v6Links != nil {
			o.Links = f.v6Links
		}
	case applet.NetAddrs:
		for _, a := range f.objs.Addrs {
			if fam == 0 || a.Family == fam {
				o.Addrs = append(o.Addrs, a)
			}
		}
	case applet.NetRoutes:
		o.Routes = f.objs.Routes
	case applet.NetNeighbors:
		o.Neighbors = f.objs.Neighbors
	case applet.NetRules:
		o.Rules = f.objs.Rules
	}
	return o, nil
}

// NSID returns the identifier of the namespace that the file f names in
// the map nsids, by the name of the file, or -1.
func (f *fakeNet) NSID(file any) (int32, error) {
	st, ok := file.(interface{ Stat() (fs.FileInfo, error) })
	if !ok {
		return 0, syscall.EBADF
	}
	fi, err := st.Stat()
	if err != nil {
		return 0, err
	}
	if id, ok := f.nsids[fi.Name()]; ok {
		return id, nil
	}
	return -1, nil
}

func (f *fakeNet) Change(c applet.NetChange) error {
	if f.err != nil {
		return f.err
	}
	f.changes = append(f.changes, c)
	return nil
}

// newFake returns a fake with a loopback link, an Ethernet link and a veth
// whose peer is in another namespace, with their addresses, routes,
// neighbors and rules.
func newFake() *fakeNet {
	mac := []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	bcast := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	f := &fakeNet{}
	f.objs.Links = []applet.Link{
		{Index: 1, Name: "lo", Flags: 0x10049, MTU: 65536, Qdisc: "noqueue", HasGroup: true, TxQLen: 1000, HasTxQLen: true, Type: 772, Addr: make([]byte, 6), Broadcast: make([]byte, 6),
			Stats:   &applet.LinkStats{RxBytes: 123456789, RxPackets: 1000, TxBytes: 123456789, TxPackets: 1000},
			Details: applet.LinkDetails{NumTxQueues: 1, NumRxQueues: 1, GSOMaxSize: 65536, GSOMaxSegs: 65535, NetNSImmutable: true, HasGenMode: true}, HasDetails: true},
		{Index: 2, Name: "eth0", Flags: 0x1003, MTU: 1500, Qdisc: "fq_codel", OperState: 2, HasGroup: true, TxQLen: 1000, HasTxQLen: true, Type: 1, Addr: mac, Broadcast: bcast, AltNames: []string{"enx020000000001"}},
		{Index: 3, Name: "veth0", Flags: 0x11043, MTU: 1500, Qdisc: "noqueue", OperState: 6, HasGroup: true, TxQLen: 1000, HasTxQLen: true, Type: 1, Addr: mac, Broadcast: bcast, Parent: 2, NetNSID: 0, HasNetNSID: true, Kind: "veth",
			Details: applet.LinkDetails{MinMTU: 68, MaxMTU: 65535}, HasDetails: true},
	}
	f.objs.Addrs = []applet.Addr{
		{Index: 1, Family: afInet, Local: netip.MustParseAddr("127.0.0.1"), Prefix: 8, Scope: 254, Label: "lo", Flags: ifaFPermanent, Valid: 0xffffffff, Preferred: 0xffffffff},
		{Index: 1, Family: afInet6, Local: netip.MustParseAddr("::1"), Prefix: 128, Scope: 254, Flags: ifaFPermanent | 0x200, Valid: 0xffffffff, Preferred: 0xffffffff},
		{Index: 3, Family: afInet, Local: netip.MustParseAddr("192.0.2.5"), Prefix: 24, Broadcast: netip.MustParseAddr("192.0.2.255"), Label: "veth0", Valid: 600, Preferred: 300, Metric: 100, HasMetric: true},
	}
	f.objs.Routes = []applet.Route{
		{Family: afInet, Table: tableMain, Protocol: 16, Type: rtnUnicast, Gateway: netip.MustParseAddr("192.0.2.1"), OutIndex: 3, PrefSrc: netip.MustParseAddr("192.0.2.5"), Metric: 100, HasMetric: true},
		{Family: afInet, Dst: netip.MustParseAddr("192.0.2.0"), DstLen: 24, Table: tableMain, Protocol: rtprotKernel, Scope: 253, Type: rtnUnicast, OutIndex: 3, PrefSrc: netip.MustParseAddr("192.0.2.5"), Flags: 0x10},
		{Family: afInet, Dst: netip.MustParseAddr("127.0.0.1"), DstLen: 32, Table: tableLocal, Protocol: rtprotKernel, Scope: 254, Type: rtnLocal, OutIndex: 1, PrefSrc: netip.MustParseAddr("127.0.0.1")},
		{Family: afInet6, Dst: netip.MustParseAddr("fe80::"), DstLen: 64, Table: tableMain, Protocol: rtprotKernel, Type: rtnUnicast, OutIndex: 3, Metric: 256, HasMetric: true, HasPref: true},
	}
	f.objs.Neighbors = []applet.Neighbor{
		{Family: afInet, Index: 3, Dst: netip.MustParseAddr("192.0.2.1"), LLAddr: mac, State: 0x02},
		{Family: afInet6, Index: 3, Dst: netip.MustParseAddr("fe80::1"), LLAddr: mac, State: 0x04, Flags: 0x80},
		{Family: afInet, Index: 1, Dst: netip.MustParseAddr("0.0.0.0"), State: nudNoarp},
	}
	f.objs.Rules = []applet.Rule{
		{Family: afInet, Priority: 0, Table: tableLocal, Action: frActToTbl},
		{Family: afInet, Priority: 100, Flags: fibRuleInvert, Mark: 0x10, HasMark: true, Mask: 0xff, HasMask: true, Table: 52, Action: frActToTbl},
		{Family: afInet, Priority: 200, Src: netip.MustParseAddr("10.0.0.0"), SrcLen: 8, Action: 7},
		{Family: afInet, Priority: 32766, Table: tableMain, Action: frActToTbl},
	}
	return f
}

// runIP runs ip with the arguments args against the fake f.
func runIP(t *testing.T, f *fakeNet, cmd *applet.Command, args ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{cmd.Name}, args...),
		Stdout: &stdout, Stderr: &stderr,
		Env:    applet.Environ([]string{"LC_ALL=C"}),
		Applet: cmd.Name,
		Host:   applet.Host{NetConfig: f},
	}
	res := cmd.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res.Status
}

func TestShow(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"link", "show", "lo"}, "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 1000\n" +
			"    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00\n"},
		{[]string{"link"}, "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 1000\n" +
			"    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00\n" +
			"2: eth0: <NO-CARRIER,BROADCAST,MULTICAST,UP> mtu 1500 qdisc fq_codel state DOWN mode DEFAULT group default qlen 1000\n" +
			"    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff\n" +
			"    altname enx020000000001\n" +
			"3: veth0@if2: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc noqueue state UP mode DEFAULT group default qlen 1000\n" +
			"    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff link-netnsid 0\n"},
		{[]string{"-o", "link", "show", "dev", "eth0"}, "2: eth0: <NO-CARRIER,BROADCAST,MULTICAST,UP> mtu 1500 qdisc fq_codel state DOWN mode DEFAULT group default qlen 1000\\" +
			"    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff\\    altname enx020000000001\n"},
		{[]string{"link", "show", "up"}, "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 1000\n" +
			"    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00\n" +
			"2: eth0: <NO-CARRIER,BROADCAST,MULTICAST,UP> mtu 1500 qdisc fq_codel state DOWN mode DEFAULT group default qlen 1000\n" +
			"    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff\n" +
			"    altname enx020000000001\n" +
			"3: veth0@if2: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc noqueue state UP mode DEFAULT group default qlen 1000\n" +
			"    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff link-netnsid 0\n"},
		{[]string{"-br", "link"}, "lo               UNKNOWN        00:00:00:00:00:00 <LOOPBACK,UP,LOWER_UP> \n" +
			"eth0             DOWN           02:00:00:00:00:01 <NO-CARRIER,BROADCAST,MULTICAST,UP> \n" +
			"veth0@if2        UP             02:00:00:00:00:01 <BROADCAST,MULTICAST,UP,LOWER_UP> \n"},
		{[]string{"-br", "addr"}, "lo               UNKNOWN        127.0.0.1/8 ::1/128 \n" +
			"eth0             DOWN           \n" +
			"veth0@if2        UP             192.0.2.5/24 metric 100 \n"},
		{[]string{"-br", "-4", "addr"}, "lo               UNKNOWN        127.0.0.1/8 \n" +
			"veth0@if2        UP             192.0.2.5/24 metric 100 \n"},
		{[]string{"addr", "show", "lo"}, "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN group default qlen 1000\n" +
			"    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00\n" +
			"    inet 127.0.0.1/8 scope host lo\n" +
			"       valid_lft forever preferred_lft forever\n" +
			"    inet6 ::1/128 scope host noprefixroute \n" +
			"       valid_lft forever preferred_lft forever\n"},
		{[]string{"-4", "a", "s", "veth0"}, "3: veth0@if2: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc noqueue state UP group default qlen 1000 link-netnsid 0\n" +
			"    inet 192.0.2.5/24 metric 100 brd 192.0.2.255 scope global dynamic veth0\n" +
			"       valid_lft 600sec preferred_lft 300sec\n"},
		{[]string{"-o", "-6", "addr"}, "1: lo    inet6 ::1/128 scope host noprefixroute \\       valid_lft forever preferred_lft forever\n"},
		{[]string{"-0", "addr", "show", "lo"}, "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN group default qlen 1000\n" +
			"    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00\n"},
		{[]string{"-j", "link", "show", "lo"}, `[{"ifindex":1,"ifname":"lo","flags":["LOOPBACK","UP","LOWER_UP"],"mtu":65536,"qdisc":"noqueue","operstate":"UNKNOWN","linkmode":"DEFAULT","group":"default","txqlen":1000,"link_type":"loopback","address":"00:00:00:00:00:00","broadcast":"00:00:00:00:00:00"}]` + "\n"},
		{[]string{"-j", "-br", "link", "show", "veth0"}, `[{"link_index":2,"ifname":"veth0","operstate":"UP","address":"02:00:00:00:00:01","flags":["BROADCAST","MULTICAST","UP","LOWER_UP"]}]` + "\n"},
		{[]string{"-j", "-p", "addr", "show", "lo"}, "[\n    {\n" +
			"        \"ifindex\": 1,\n        \"ifname\": \"lo\",\n        \"flags\": [\n            \"LOOPBACK\",\n            \"UP\",\n            \"LOWER_UP\"\n        ],\n" +
			"        \"mtu\": 65536,\n        \"qdisc\": \"noqueue\",\n        \"operstate\": \"UNKNOWN\",\n        \"group\": \"default\",\n" +
			"        \"txqlen\": 1000,\n        \"link_type\": \"loopback\",\n        \"address\": \"00:00:00:00:00:00\",\n" +
			"        \"broadcast\": \"00:00:00:00:00:00\",\n        \"addr_info\": [\n            {\n" +
			"                \"family\": \"inet\",\n                \"local\": \"127.0.0.1\",\n                \"prefixlen\": 8,\n" +
			"                \"scope\": \"host\",\n                \"label\": \"lo\",\n                \"valid_life_time\": 4294967295,\n" +
			"                \"preferred_life_time\": 4294967295\n            },\n            {\n" +
			"                \"family\": \"inet6\",\n                \"local\": \"::1\",\n                \"prefixlen\": 128,\n" +
			"                \"scope\": \"host\",\n                \"noprefixroute\": true,\n                \"valid_life_time\": 4294967295,\n" +
			"                \"preferred_life_time\": 4294967295\n            }\n        ]\n    }\n]\n"},
		{[]string{"-s", "link", "show", "lo"}, "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 1000\n" +
			"    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00\n" +
			"    RX:  bytes packets errors dropped  missed   mcast           \n" +
			"     123456789    1000      0       0       0       0 \n" +
			"    TX:  bytes packets errors dropped carrier collsns           \n" +
			"     123456789    1000      0       0       0       0 \n"},
		{[]string{"-s", "-s", "link", "show", "lo"}, "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 1000\n" +
			"    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00\n" +
			"    RX:  bytes packets errors dropped  missed   mcast           \n" +
			"     123456789    1000      0       0       0       0 \n" +
			"    RX errors:  length    crc   frame    fifo overrun\n" +
			"                     0      0       0       0       0 \n" +
			"    TX:  bytes packets errors dropped carrier collsns           \n" +
			"     123456789    1000      0       0       0       0 \n" +
			"    TX errors: aborted   fifo  window heartbt transns\n" +
			"                     0      0       0       0       0 \n"},
		{[]string{"-j", "-s", "link", "show", "lo"}, `[{"ifindex":1,"ifname":"lo","flags":["LOOPBACK","UP","LOWER_UP"],"mtu":65536,"qdisc":"noqueue","operstate":"UNKNOWN","linkmode":"DEFAULT","group":"default","txqlen":1000,"link_type":"loopback","address":"00:00:00:00:00:00","broadcast":"00:00:00:00:00:00",` +
			`"stats64":{"rx":{"bytes":123456789,"packets":1000,"errors":0,"dropped":0,"over_errors":0,"multicast":0},"tx":{"bytes":123456789,"packets":1000,"errors":0,"dropped":0,"carrier_errors":0,"collisions":0}}}]` + "\n"},
		{[]string{"-d", "link", "show", "lo"}, "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 1000\n" +
			"    link/loopback 00:00:00:00:00:00 brd 00:00:00:00:00:00 promiscuity 0 allmulti 0 minmtu 0 maxmtu 0 netns-immutable addrgenmode eui64 numtxqueues 1 numrxqueues 1 gso_max_size 65536 gso_max_segs 65535 tso_max_size 0 tso_max_segs 0 gro_max_size 0 gso_ipv4_max_size 0 gro_ipv4_max_size 0 \n"},
		{[]string{"-d", "link", "show", "veth0"}, "3: veth0@if2: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc noqueue state UP mode DEFAULT group default qlen 1000\n" +
			"    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff link-netnsid 0 promiscuity 0 allmulti 0 minmtu 68 maxmtu 65535 \n" +
			"    veth numtxqueues 0 numrxqueues 0 gso_max_size 0 gso_max_segs 0 tso_max_size 0 tso_max_segs 0 gro_max_size 0 gso_ipv4_max_size 0 gro_ipv4_max_size 0 \n"},
		{[]string{"route"}, "default via 192.0.2.1 dev veth0 proto dhcp src 192.0.2.5 metric 100 \n" +
			"192.0.2.0/24 dev veth0 proto kernel scope link src 192.0.2.5 linkdown \n"},
		{[]string{"route", "show", "table", "local"}, "local 127.0.0.1 dev lo proto kernel scope host src 127.0.0.1 \n"},
		{[]string{"route", "show", "table", "all"}, "default via 192.0.2.1 dev veth0 proto dhcp src 192.0.2.5 metric 100 \n" +
			"192.0.2.0/24 dev veth0 proto kernel scope link src 192.0.2.5 linkdown \n" +
			"local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1 \n" +
			"fe80::/64 dev veth0 proto kernel metric 256 pref medium\n"},
		{[]string{"-6", "route"}, "fe80::/64 dev veth0 proto kernel metric 256 pref medium\n"},
		{[]string{"-j", "route"}, `[{"dst":"default","gateway":"192.0.2.1","dev":"veth0","protocol":"dhcp","prefsrc":"192.0.2.5","metric":100,"flags":[]},` +
			`{"dst":"192.0.2.0/24","dev":"veth0","protocol":"kernel","scope":"link","prefsrc":"192.0.2.5","flags":["linkdown"]}]` + "\n"},
		{[]string{"route", "show", "dev", "lo"}, ""},
		{[]string{"neigh"}, "192.0.2.1 dev veth0 lladdr 02:00:00:00:00:01 REACHABLE \n" +
			"fe80::1 dev veth0 lladdr 02:00:00:00:00:01 router STALE \n"},
		{[]string{"neigh", "show", "nud", "all"}, "192.0.2.1 dev veth0 lladdr 02:00:00:00:00:01 REACHABLE \n" +
			"fe80::1 dev veth0 lladdr 02:00:00:00:00:01 router STALE \n" +
			"0.0.0.0 dev lo NOARP \n"},
		{[]string{"-4", "neigh", "show", "dev", "veth0"}, "192.0.2.1 lladdr 02:00:00:00:00:01 REACHABLE \n"},
		{[]string{"-br", "neigh"}, "192.0.2.1                               veth0            02:00:00:00:00:01\n" +
			"fe80::1                                 veth0            02:00:00:00:00:01\n"},
		{[]string{"-j", "neigh"}, `[{"dst":"192.0.2.1","dev":"veth0","lladdr":"02:00:00:00:00:01","state":["REACHABLE"]},{"dst":"fe80::1","dev":"veth0","lladdr":"02:00:00:00:00:01","router":null,"state":["STALE"]}]` + "\n"},
		{[]string{"rule"}, "0:\tfrom all lookup local\n" +
			"100:\tnot from all fwmark 0x10/0xff lookup 52\n" +
			"200:\tfrom 10.0.0.0/8 unreachable\n" +
			"32766:\tfrom all lookup main\n"},
		{[]string{"-j", "rule"}, `[{"priority":0,"src":"all","table":"local"},{"priority":100,"not":null,"src":"all","fwmark":"0x10","fwmask":"0xff","table":"52"},` +
			`{"priority":200,"src":"10.0.0.0","srclen":8,"action":"unreachable"},{"priority":32766,"src":"all","table":"main"}]` + "\n"},
		{[]string{"-6", "rule"}, ""},
	}
	for _, test := range tests {
		out, errText, status := runIP(t, newFake(), Ip, test.args...)
		if out != test.want || errText != "" || status != 0 {
			t.Errorf("ip %s: status %d %q\n%s\nwant:\n%s", strings.Join(test.args, " "), status, errText, out, test.want)
		}
	}
}

// TestBusyBoxNames runs the names of BusyBox, each with its object.
func TestBusyBoxNames(t *testing.T) {
	f := newFake()
	for _, test := range []struct {
		cmd  *applet.Command
		args []string
		want string
	}{
		{Ipaddr, []string{"-br", "show", "lo"}, "lo               UNKNOWN        127.0.0.1/8 ::1/128 \n"},
		{Iplink, []string{"-br", "show", "lo"}, "lo               UNKNOWN        00:00:00:00:00:00 <LOOPBACK,UP,LOWER_UP> \n"},
		{Iproute, []string{"show", "table", "local"}, "local 127.0.0.1 dev lo proto kernel scope host src 127.0.0.1 \n"},
		{Ipneigh, []string{"show", "dev", "lo", "nud", "noarp"}, "0.0.0.0 NOARP \n"},
		{Iprule, nil, "0:\tfrom all lookup local\n100:\tnot from all fwmark 0x10/0xff lookup 52\n200:\tfrom 10.0.0.0/8 unreachable\n32766:\tfrom all lookup main\n"},
	} {
		out, errText, status := runIP(t, f, test.cmd, test.args...)
		if out != test.want || errText != "" || status != 0 {
			t.Errorf("%s %q: status %d %q\n%s\nwant:\n%s", test.cmd.Name, test.args, status, errText, out, test.want)
		}
	}
}

// TestV6Links tests that ip -6 address lists the links of IPv6, which
// lack the qdisc, the group and the length of the queue.
func TestV6Links(t *testing.T) {
	f := newFake()
	f.v6Links = []applet.Link{{Index: 1, Name: "lo", Flags: 0x10049, MTU: 65536}}
	out, _, _ := runIP(t, f, Ip, "-6", "addr")
	want := "1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 state UNKNOWN \n" +
		"    inet6 ::1/128 scope host noprefixroute \n" +
		"       valid_lft forever preferred_lft forever\n"
	if out != want {
		t.Errorf("ip -6 addr:\n%s\nwant:\n%s", out, want)
	}
}

func TestChange(t *testing.T) {
	tests := []struct {
		args []string
		want applet.NetChange
	}{
		{[]string{"link", "set", "dev", "eth0", "up", "mtu", "9000"}, applet.NetChange{Op: applet.NetSetLink, Link: applet.Link{Index: 2, Flags: iffUp, MTU: 9000}, Set: applet.SetUp | applet.SetMTU}},
		{[]string{"link", "set", "eth0", "down", "name", "lan0", "txqueuelen", "500"}, applet.NetChange{Op: applet.NetSetLink, Link: applet.Link{Index: 2, Name: "lan0", TxQLen: 500}, Set: applet.SetUp | applet.SetName | applet.SetTxQLen}},
		{[]string{"addr", "add", "198.51.100.7/24", "brd", "198.51.100.255", "dev", "eth0", "label", "eth0:1"}, applet.NetChange{Op: applet.NetAddAddr, Addr: applet.Addr{Index: 2, Family: afInet, Local: netip.MustParseAddr("198.51.100.7"), Prefix: 24, Broadcast: netip.MustParseAddr("198.51.100.255"), Label: "eth0:1"}}},
		{[]string{"addr", "del", "2001:db8::1/64", "dev", "eth0"}, applet.NetChange{Op: applet.NetDelAddr, Addr: applet.Addr{Index: 2, Family: afInet6, Local: netip.MustParseAddr("2001:db8::1"), Prefix: 64}}},
		{[]string{"route", "add", "default", "via", "192.0.2.1", "dev", "veth0", "metric", "5"}, applet.NetChange{Op: applet.NetAddRoute, Route: applet.Route{Family: afInet, Table: tableMain, Protocol: rtprotBoot, Type: rtnUnicast, Gateway: netip.MustParseAddr("192.0.2.1"), OutIndex: 3, Metric: 5, HasMetric: true}}},
		{[]string{"route", "add", "203.0.113.0/24", "dev", "eth0", "table", "52"}, applet.NetChange{Op: applet.NetAddRoute, Route: applet.Route{Family: afInet, Dst: netip.MustParseAddr("203.0.113.0"), DstLen: 24, Table: 52, Protocol: rtprotBoot, Scope: 253, Type: rtnUnicast, OutIndex: 2}}},
		{[]string{"route", "del", "203.0.113.0/24"}, applet.NetChange{Op: applet.NetDelRoute, Route: applet.Route{Family: afInet, Dst: netip.MustParseAddr("203.0.113.0"), DstLen: 24, Table: tableMain, Scope: 255, Type: rtnUnicast}}},
		{[]string{"neigh", "add", "192.0.2.9", "lladdr", "02:00:00:00:00:09", "dev", "veth0", "nud", "reachable"}, applet.NetChange{Op: applet.NetAddNeighbor, Neighbor: applet.Neighbor{Family: afInet, Index: 3, Dst: netip.MustParseAddr("192.0.2.9"), LLAddr: []byte{2, 0, 0, 0, 0, 9}, State: 0x02}}},
		{[]string{"rule", "add", "from", "10.0.0.0/8", "fwmark", "0x10/0xff", "lookup", "52", "priority", "50"}, applet.NetChange{Op: applet.NetAddRule, Rule: applet.Rule{Family: afInet, Src: netip.MustParseAddr("10.0.0.0"), SrcLen: 8, Mark: 0x10, HasMark: true, Mask: 0xff, HasMask: true, Table: 52, Action: frActToTbl, Priority: 50}}},
		{[]string{"rule", "del", "priority", "50"}, applet.NetChange{Op: applet.NetDelRule, Rule: applet.Rule{Family: afInet, Priority: 50}}},
	}
	for _, test := range tests {
		f := newFake()
		_, errText, status := runIP(t, f, Ip, test.args...)
		if status != 0 || errText != "" || len(f.changes) != 1 {
			t.Errorf("ip %s: status %d %q, %d changes", strings.Join(test.args, " "), status, errText, len(f.changes))
			continue
		}
		if got, want := describe(f.changes[0]), describe(test.want); got != want {
			t.Errorf("ip %s:\n got %s\nwant %s", strings.Join(test.args, " "), got, want)
		}
	}
	f := newFake()
	f.err = syscall.EPERM
	_, errText, status := runIP(t, f, Ip, "link", "set", "lo", "up")
	if status != 2 || !strings.HasPrefix(errText, "RTNETLINK answers: ") {
		t.Errorf("a change that the kernel refuses: status %d %q", status, errText)
	}
}

// describe returns the change c as text, to compare changes that hold
// slices.
func describe(c applet.NetChange) string {
	return fmt.Sprintf("%+v", c)
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"-help"}, {"link", "help"}, {"addr", "help"}, {"route", "help"}, {"neigh", "help"}, {"rule", "help"}} {
		out, errText, status := runIP(t, newFake(), Ip, args...)
		if status != 255 || out != "" || !strings.HasPrefix(errText, "Usage: ip ") {
			t.Errorf("ip %q: status %d, %q %q", args, status, out, errText)
		}
	}
	out, _, status := runIP(t, newFake(), Ip, "-V")
	if status != 0 || !strings.Contains(out, "iproute2 7.4.0") {
		t.Errorf("ip -V: status %d %q", status, out)
	}
	_, errText, status := runIP(t, newFake(), Ip, "maddress")
	if status != 1 || errText != "Object \"maddress\" is not supported by hail.\n" {
		t.Errorf("ip maddress: status %d %q", status, errText)
	}
}
