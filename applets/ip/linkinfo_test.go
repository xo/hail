package ip

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
)

// attr returns an attribute of netlink of the type typ with the value v.
func attr(typ uint16, v ...byte) []byte {
	b := make([]byte, 4, 4+len(v)+3)
	binary.NativeEndian.PutUint16(b, uint16(4+len(v)))
	binary.NativeEndian.PutUint16(b[2:], typ)
	b = append(b, v...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// u16 and u32 return v in the order of the host.
func u16(v uint16) []byte { return binary.NativeEndian.AppendUint16(nil, v) }
func u32(v uint32) []byte { return binary.NativeEndian.AppendUint32(nil, v) }

// join joins attributes.
func join(attrs ...[]byte) []byte {
	return bytes.Join(attrs, nil)
}

// rootUsers is a database of users and groups that holds root alone.
type rootUsers struct{}

func (rootUsers) IDs() (applet.IDs, error) { return applet.IDs{}, nil }

func (rootUsers) LookupUser(_ string, uid int, _ bool) (applet.User, error) {
	if uid == 0 {
		return applet.User{Name: "root"}, nil
	}
	return applet.User{}, fmt.Errorf("uid %d: %w", uid, applet.ErrNotFound)
}

func (rootUsers) LookupGroup(_ string, gid int, _ bool) (applet.Group, error) {
	if gid == 0 {
		return applet.Group{Name: "root"}, nil
	}
	return applet.Group{}, fmt.Errorf("gid %d: %w", gid, applet.ErrNotFound)
}

// kindFake returns a fake that holds a link of each kind that ip -d
// describes, with the attributes that the kernel gave for them on a host
// with iproute2 7.3.0.
func kindFake() *fakeNet {
	mac := []byte{0x02, 0, 0, 0, 0, 0x01}
	bcast := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	d := applet.LinkDetails{MaxMTU: 65535, HasGenMode: true}
	link := func(index int, name, kind string, data []byte) applet.Link {
		return applet.Link{Index: index, Name: name, Flags: 0x1002, MTU: 1500, Qdisc: "noop", HasGroup: true,
			Type: 1, Addr: mac, Broadcast: bcast, Parent: 1, HasParent: true, Kind: kind, InfoData: data,
			Details: d, HasDetails: true}
	}
	f := &fakeNet{}
	f.objs.Links = []applet.Link{
		{Index: 1, Name: "d0", Flags: 0x82, MTU: 1500, Qdisc: "noop", HasGroup: true, Type: 1, Addr: mac, Broadcast: bcast,
			Kind: "dummy", Details: d, HasDetails: true},
		link(2, "d0.6", "vlan", join(
			attr(iflaVLANProtocol, 0x88, 0xa8), attr(iflaVLANID, u16(6)...),
			attr(iflaVLANFlags, join(u32(0x06), u32(0xffffffff))...),
			attr(iflaVLANEgressQoS, attr(1, join(u32(5), u32(6))...)...),
			attr(iflaVLANIngressQoS, join(attr(1, join(u32(1), u32(2))...), attr(1, join(u32(3), u32(4))...))...))),
		link(3, "d0.7", "vlan", join(attr(iflaVLANProtocol, 0x81, 0x00), attr(iflaVLANID, u16(7)...))),
		link(4, "t1", "tun", join(
			attr(iflaTunOwner, u32(0)...), attr(iflaTunGroup, u32(4343)...), attr(iflaTunType, 2),
			attr(iflaTunPI, 0), attr(iflaTunVnetHdr, 0), attr(iflaTunPersist, 1), attr(iflaTunMultiQueue, 1),
			attr(iflaTunNumQueues, u32(0)...), attr(iflaTunNumDisabledQ, u32(0)...))),
		link(5, "t0", "tun", join(attr(iflaTunType, 1), attr(iflaTunPI, 0), attr(iflaTunVnetHdr, 0),
			attr(iflaTunPersist, 1), attr(iflaTunMultiQueue, 0))),
		link(6, "mv5", "macvlan", join(
			attr(iflaMacvlanMode, u32(16)...), attr(iflaMacvlanFlags, u16(2)...),
			attr(iflaMacvlanBcQueueLen, u32(1000)...), attr(iflaMacvlanBcQueueUsed, u32(1000)...),
			attr(iflaMacvlanBcCutoff, u32(5)...), attr(iflaMacvlanMacaddrCnt, u32(2)...),
			attr(iflaMacvlanMacaddrData, join(attr(iflaMacvlanMacaddr, 2, 0, 0, 0, 0, 0x0a), attr(iflaMacvlanMacaddr, 2, 0, 0, 0, 0, 0x09))...))),
		link(7, "vr1", "vrf", attr(iflaVRFTable, u32(7)...)),
		{Index: 8, Name: "gre0", Flags: 0x80, MTU: 1476, Qdisc: "noop", HasGroup: true, Type: 778,
			Addr: make([]byte, 4), Broadcast: make([]byte, 4), HasParent: true, Kind: "gre"},
	}
	return f
}

func TestKinds(t *testing.T) {
	const tail = "addrgenmode eui64 numtxqueues 0 numrxqueues 0 gso_max_size 0 gso_max_segs 0 tso_max_size 0 tso_max_segs 0 " +
		"gro_max_size 0 gso_ipv4_max_size 0 gro_ipv4_max_size 0 \n"
	const head = "    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff promiscuity 0 allmulti 0 minmtu 0 maxmtu 65535 \n"
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"-d", "link", "show", "d0.6"}, "2: d0.6@d0: <BROADCAST,MULTICAST,M-DOWN> mtu 1500 qdisc noop state UNKNOWN mode DEFAULT group default \n" + head +
			"    vlan protocol 802.1ad id 6 <GVRP,LOOSE_BINDING> \n" +
			"      ingress-qos-map { 1:2 3:4 } \n" +
			"      egress-qos-map { 5:6 } " + tail},
		{[]string{"-d", "-j", "link", "show", "d0.6"}, `"linkinfo":{"info_kind":"vlan","info_data":{"protocol":"802.1ad","id":6,"flags":["GVRP","LOOSE_BINDING"],` +
			`"ingress_qos":[{"from":1,"to":2},{"from":3,"to":4}],"egress_qos":[{"from":5,"to":6}]}}`},
		{[]string{"-d", "link", "show", "d0.7"}, "    vlan protocol 802.1Q id 7 addrgenmode"},
		{[]string{"-d", "-j", "link", "show", "d0.7"}, `"linkinfo":{"info_kind":"vlan","info_data":{"protocol":"802.1Q","id":7}}`},
		{[]string{"-d", "link", "show", "t1"}, "    tun type tap pi off vnet_hdr off multi_queue numqueues 0 numdisabled 0 persist on user root group 4343 addrgenmode"},
		{[]string{"-d", "-j", "link", "show", "t1"}, `"info_data":{"type":"tap","pi":false,"vnet_hdr":false,"multi_queue":true,"numqueues":0,"numdisabled":0,"persist":true,"user":"root","group":4343}`},
		{[]string{"-d", "link", "show", "t0"}, "    tun type tun pi off vnet_hdr off persist on addrgenmode"},
		{[]string{"-d", "-j", "link", "show", "t0"}, `"info_data":{"type":"tun","pi":false,"vnet_hdr":false,"multi_queue":false,"persist":true}`},
		{[]string{"-d", "link", "show", "mv5"}, "    macvlan mode source nodst bcqueuelen 1000 usedbcqueuelen 1000 bclim 5 remotes (2) 02:00:00:00:00:0a 02:00:00:00:00:09 addrgenmode"},
		{[]string{"-d", "-j", "link", "show", "mv5"}, `"info_data":{"mode":"source","nodst":true,"bcqueuelen":1000,"usedbcqueuelen":1000,"bclim":5,"macaddr_count":2,"macaddr_data":["02:00:00:00:00:0a","02:00:00:00:00:09"]}`},
		{[]string{"-d", "link", "show", "vr1"}, "    vrf table 7 addrgenmode"},
		{[]string{"-d", "-j", "link", "show", "vr1"}, `"linkinfo":{"info_kind":"vrf","info_data":{"table":7}}`},
		{[]string{"-d", "link", "show", "d0"}, "    dummy addrgenmode"},
		{[]string{"-d", "-j", "link", "show", "d0"}, `"linkinfo":{"info_kind":"dummy"},`},
		{[]string{"-d", "addr", "show", "d0"}, "    dummy numtxqueues"},
		{[]string{"link", "show", "gre0"}, "8: gre0@NONE: <NOARP> mtu 1476 qdisc noop state UNKNOWN mode DEFAULT group default \n" +
			"    link/gre 0.0.0.0 brd 0.0.0.0\n"},
		{[]string{"-j", "link", "show", "gre0"}, `[{"ifindex":8,"link":null,"ifname":"gre0",`},
		{[]string{"-br", "link", "show", "d0.7"}, "d0.7@d0          UNKNOWN        02:00:00:00:00:01 <BROADCAST,MULTICAST,M-DOWN> \n"},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   append([]string{"ip"}, test.args...),
			Stdout: &stdout, Stderr: &stderr,
			Env:    applet.Environ([]string{"LC_ALL=C"}),
			Applet: "ip",
			Host:   applet.Host{NetConfig: kindFake(), Users: rootUsers{}},
		}
		res := Ip.Run(context.Background(), inv)
		out := stdout.String()
		if res.Status != 0 || stderr.Len() != 0 || !strings.Contains(out, test.want) {
			t.Errorf("ip %s: status %d %q\n%s\nwant it to hold:\n%s", strings.Join(test.args, " "), res.Status, stderr.String(), out, test.want)
		}
	}
}
