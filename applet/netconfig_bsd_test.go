//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"errors"
	"testing"
)

// TestRoutingSocketLoopback reads the links, the addresses, the routes and
// the neighbors from the kernel, and finds the loopback link and its
// address 127.0.0.1, which every system has.
func TestRoutingSocketLoopback(t *testing.T) {
	nc := systemNetConfig{}
	objs, err := nc.Dump(NetLinks, 0)
	if err != nil {
		t.Fatal(err)
	}
	var lo *Link
	for i := range objs.Links {
		t.Logf("%+v", objs.Links[i])
		if objs.Links[i].Type == linuxARPHRDLoopback {
			lo = &objs.Links[i]
		}
	}
	if lo == nil || lo.Name == "" || lo.Index == 0 || lo.MTU == 0 || lo.Flags&bsdIFFUp == 0 || lo.Flags&bsdIFFLoopback == 0 {
		t.Fatalf("no loopback link that is up in %+v", objs.Links)
	}
	addrs, err := nc.Dump(NetAddrs, linuxAFInet)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range addrs.Addrs {
		if a.Family != linuxAFInet {
			t.Errorf("address %v in a dump of IPv4", a.Local)
		}
		if a.Index == lo.Index && a.Local.String() == "127.0.0.1" && a.Prefix == 8 && a.Label == lo.Name {
			found = true
		}
	}
	if !found {
		t.Errorf("no 127.0.0.1/8 on %s in %+v", lo.Name, addrs.Addrs)
	}
	for _, kind := range []NetKind{NetRoutes, NetNeighbors} {
		objs, err := nc.Dump(kind, 0)
		if err != nil {
			t.Errorf("Dump(%d): %v", kind, err)
			continue
		}
		t.Logf("%+v %+v", objs.Routes, objs.Neighbors)
	}
	if _, err := nc.Dump(NetRules, 0); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Dump of the rules: %v, want an error of no support", err)
	}
	if err := nc.Change(NetChange{Op: NetSetLink}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Change: %v, want an error of no support", err)
	}
}

// TestDecode decodes a header of a link of known bytes.
func TestDecode(t *testing.T) {
	type header struct {
		Len   uint16
		Typ   uint8
		_     uint8
		Flags int32
		Data  [2]uint64
	}
	var h header
	b := make([]byte, 24)
	b[0], b[2], b[4], b[8], b[16] = 24, 7, 0x40, 1, 2
	if !decode(b, &h) || h.Len != 24 || h.Typ != 7 || h.Flags != 0x40 || h.Data != [2]uint64{1, 2} {
		t.Errorf("decode = %+v", h)
	}
	if decode(b[:23], &h) {
		t.Errorf("decode of a short message succeeded")
	}
}
