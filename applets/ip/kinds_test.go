package ip

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// kindRecord is the file testdata/kinds.json. It holds the links of a
// namespace of the network as the kernel gave them, the identifiers of the
// named namespaces, and what ip -d of iproute2 7.3.0 wrote for each link.
// The links cover every kind that ip -d describes, and the ports of a
// bridge and of a bond. A script made them with ip link add, as root of a
// namespace of a user of its own, and recorded them.
type kindRecord struct {
	Links []applet.Link    `json:"links"`
	NSIDs map[string]int32 `json:"nsids"`
	Cases []struct {
		Args   []string `json:"args"`
		Stdout string   `json:"stdout"`
	} `json:"cases"`
}

// netnsFS returns a file system that holds an empty file in
// /var/run/netns for each name in names.
func netnsFS(t *testing.T, names map[string]int32) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	for _, d := range []string{"var", "var/run", "var/run/netns"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name := range names {
		f, err := mem.OpenFile("var/run/netns/"+name, vfs.O_CREATE|vfs.O_WRONLY, 0o444)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	return mem
}

// TestRecordedKinds runs ip -d on the recorded links, and compares each
// answer with the answer of ip.
func TestRecordedKinds(t *testing.T) {
	if binary.NativeEndian.Uint16([]byte{1, 0}) != 1 {
		t.Skip("the attributes were recorded in the order of a little-endian host")
	}
	b, err := os.ReadFile("testdata/kinds.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec kindRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	f := &fakeNet{nsids: rec.NSIDs}
	f.objs.Links = rec.Links
	for _, c := range rec.Cases {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   append([]string{"ip"}, c.Args...),
			Stdout: &stdout, Stderr: &stderr,
			Env:    applet.Environ([]string{"LC_ALL=C"}),
			Applet: "ip", Dir: "/", FS: netnsFS(t, rec.NSIDs),
			Host: applet.Host{NetConfig: f, Users: rootUsers{}},
		}
		res := Ip.Run(context.Background(), inv)
		if res.Status != 0 || stderr.Len() != 0 || stdout.String() != c.Stdout {
			t.Errorf("ip %s: status %d %q\n got: %q\nwant: %q", strings.Join(c.Args, " "), res.Status, stderr.String(), stdout.String(), c.Stdout)
		}
	}
}

// TestNetNSNames writes the namespace of the peer of a veth: its name when
// a file of /var/run/netns names it, its identifier when no file does, and
// unknown for an identifier below 0.
func TestNetNSNames(t *testing.T) {
	mac := []byte{0x02, 0, 0, 0, 0, 0x01}
	bcast := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	veth := func(index int, name string, id int32) applet.Link {
		return applet.Link{Index: index, Name: name, Flags: 0x1002, MTU: 1500, Qdisc: "noop", HasGroup: true,
			Type: 1, Addr: mac, Broadcast: bcast, Parent: index, HasParent: true, NetNSID: id, HasNetNSID: true, Kind: "veth"}
	}
	f := &fakeNet{nsids: map[string]int32{"red": 0, "blue": 3, "file": -1}}
	f.objs.Links = []applet.Link{veth(1, "v0", 0), veth(2, "v1", 3), veth(3, "v2", 5), veth(4, "v3", -1)}
	f.objs.Addrs = []applet.Addr{{Index: 2, Family: afInet, Local: netip.MustParseAddr("10.0.0.1"), Prefix: 24, Scope: 0, Valid: 0xffffffff, Preferred: 0xffffffff}}
	tests := []struct {
		args []string
		fs   bool
		want string
	}{
		{[]string{"link", "show", "v0"}, true, "    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff link-netns red\n"},
		{[]string{"link", "show", "v1"}, true, "2: v1@if2: <BROADCAST,MULTICAST> mtu 1500 qdisc noop state UNKNOWN mode DEFAULT group default \n" +
			"    link/ether 02:00:00:00:00:01 brd ff:ff:ff:ff:ff:ff link-netns blue\n"},
		{[]string{"link", "show", "v2"}, true, "brd ff:ff:ff:ff:ff:ff link-netnsid 5\n"},
		{[]string{"link", "show", "v3"}, true, "brd ff:ff:ff:ff:ff:ff link-netnsid unknown\n"},
		{[]string{"link", "show", "v0"}, false, "brd ff:ff:ff:ff:ff:ff link-netnsid 0\n"},
		{[]string{"-j", "link", "show", "v1"}, true, `"link_index":2,"ifname":"v1",`},
		{[]string{"-j", "link", "show", "v1"}, true, `"link_netnsid":3}]`},
		{[]string{"-4", "addr", "show", "v1"}, true, "2: v1@if2: <BROADCAST,MULTICAST> mtu 1500 qdisc noop state UNKNOWN group default  link-netns blue\n"},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   append([]string{"ip"}, test.args...),
			Stdout: &stdout, Stderr: &stderr,
			Env:    applet.Environ([]string{"LC_ALL=C"}),
			Applet: "ip", Dir: "/",
			Host: applet.Host{NetConfig: f},
		}
		if test.fs {
			inv.FS = netnsFS(t, f.nsids)
		} else {
			inv.FS = vfs.NewMem()
		}
		res := Ip.Run(context.Background(), inv)
		if res.Status != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), test.want) {
			t.Errorf("ip %s: status %d %q\n%s\nwant it to hold:\n%s", strings.Join(test.args, " "), res.Status, stderr.String(), stdout.String(), test.want)
		}
	}
}
