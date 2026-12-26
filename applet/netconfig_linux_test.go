package applet

import (
	"encoding/binary"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

// TestNetConfigLoopback asks the kernel for the links, the addresses and
// the routes, and finds the loopback link, which every namespace of the
// network has.
func TestNetConfigLoopback(t *testing.T) {
	nc := systemNetConfig{}
	objs, err := nc.Dump(NetLinks, 0)
	if err != nil {
		t.Skipf("no rtnetlink: %v", err)
	}
	var lo *Link
	for i := range objs.Links {
		if objs.Links[i].Flags&unix.IFF_LOOPBACK != 0 {
			lo = &objs.Links[i]
		}
	}
	if lo == nil || lo.Name == "" || lo.Type != unix.ARPHRD_LOOPBACK || lo.MTU == 0 || len(lo.Addr) != 6 {
		t.Fatalf("no loopback link in %+v", objs.Links)
	}
	t.Logf("%+v", *lo)
	for _, kind := range []NetKind{NetAddrs, NetRoutes, NetNeighbors, NetRules} {
		if _, err := nc.Dump(kind, 0); err != nil {
			t.Errorf("Dump(%d): %v", kind, err)
		}
	}
	addrs, err := nc.Dump(NetAddrs, unix.AF_INET)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs.Addrs {
		if a.Family != unix.AF_INET {
			t.Errorf("address of the family %d in a dump of AF_INET", a.Family)
		}
	}
	if err := nc.Change(NetChange{Op: NetSetLink, Link: Link{Index: lo.Index, MTU: lo.MTU}, Set: SetMTU}); err == nil {
		return
	} else if err != unix.EPERM {
		t.Errorf("setting the same MTU: %v", err)
	}
}

// TestFromKernel checks which senders of a netlink message are the kernel.
// iproute2 7.4.0 ignores the messages of the others.
func TestFromKernel(t *testing.T) {
	for _, tt := range []struct {
		from unix.Sockaddr
		want bool
	}{
		{&unix.SockaddrNetlink{Family: unix.AF_NETLINK}, true},
		{&unix.SockaddrNetlink{Family: unix.AF_NETLINK, Pid: 4242}, false},
		{nil, false},
	} {
		if got := fromKernel(tt.from); got != tt.want {
			t.Errorf("fromKernel(%v) = %v, want %v", tt.from, got, tt.want)
		}
	}
}

// TestRouteMetrics checks that a route has the metrics that the kernel gives.
func TestRouteMetrics(t *testing.T) {
	attr := func(typ uint16, v []byte) []byte {
		b := binary.NativeEndian.AppendUint16(nil, uint16(4+len(v)))
		return append(binary.NativeEndian.AppendUint16(b, typ), v...)
	}
	num := func(v uint32) []byte { return binary.NativeEndian.AppendUint32(nil, v) }
	metrics := slices.Concat(attr(unix.RTAX_ADVMSS, num(1400)), attr(unix.RTAX_WINDOW, num(5000)), attr(unix.RTAX_RTT, num(2400)))
	body := append([]byte{unix.AF_INET, 8, 0, 0, 254, 0, 0, 1, 0, 0, 0, 0}, slices.Concat(attr(unix.RTA_DST, []byte{10, 0, 0, 0}), attr(unix.RTA_METRICS, metrics))...)
	r, ok := parseRoute(netlinkMessage{typ: unix.RTM_NEWROUTE, body: body})
	if !ok || !r.HasMetrics || r.AdvMSS != 1400 || r.Window != 5000 || r.RTT != 2400 {
		t.Errorf("%v: %+v", ok, r)
	}
	if r, ok := parseRoute(netlinkMessage{typ: unix.RTM_NEWROUTE, body: body[:20]}); !ok || r.AdvMSS != 0 {
		t.Errorf("a route without metrics: %v: %+v", ok, r)
	}
}
