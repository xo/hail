//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"reflect"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// This file holds the part NetConfig of macOS and of the BSD systems,
// which have no rtnetlink. It reads the tables of the kernel through
// sysctl, as messages of the routing socket, with golang.org/x/net/route.
// netconfig_route.go turns them into the objects that ip prints. The part
// only reads: a change fails with an error that wraps
// errors.ErrUnsupported.

// systemNetConfig is the part NetConfig of the system.
type systemNetConfig struct{}

// Dump reads the objects of the kind kind from the kernel.
func (systemNetConfig) Dump(kind NetKind, family int) (*NetObjects, error) {
	if kind == NetRules {
		return nil, fmt.Errorf("routing socket: rules: %w", unsupported)
	}
	links, addrs, err := readInterfaces()
	if err != nil {
		return nil, err
	}
	objs := new(NetObjects)
	switch kind {
	case NetLinks:
		for i := range links {
			objs.Links = append(objs.Links, links[i].link())
		}
	case NetAddrs:
		objs.Addrs = rtAddrs(links, addrs, family)
	case NetRoutes:
		routes, err := readRoutes(bsdFamily(family), route.RIBTypeRoute, 0)
		if err != nil {
			return nil, err
		}
		objs.Routes = rtRoutes(links, addrs, routes, family, routeFlags())
	case NetNeighbors:
		// FreeBSD dumps the caches of one family at a time.
		var entries []rtRoute
		for _, fam := range []int{linuxAFInet, linuxAFInet6} {
			if family != 0 && family != fam {
				continue
			}
			es, err := readRoutes(bsdFamily(fam), route.RIBType(unix.NET_RT_FLAGS), unix.RTF_LLINFO)
			if err != nil {
				return nil, err
			}
			entries = append(entries, es...)
		}
		objs.Neighbors = rtNeighbors(links, addrs, entries, family, routeFlags())
	default:
		return nil, fmt.Errorf("routing socket: kind %d: %w", kind, unsupported)
	}
	return objs, nil
}

// Change fails, because the part only reads.
func (systemNetConfig) Change(NetChange) error {
	return fmt.Errorf("routing socket: change: %w", unsupported)
}

// NSID fails, because these systems have no namespaces of the network.
func (systemNetConfig) NSID(any) (int32, error) {
	return 0, fmt.Errorf("routing socket: namespace: %w", unsupported)
}

// bsdFamily returns the family of the system for the family of Linux
// family, or 0 for every family.
func bsdFamily(family int) int {
	switch family {
	case linuxAFInet:
		return unix.AF_INET
	case linuxAFInet6:
		return unix.AF_INET6
	}
	return 0
}

// ribMessage is a message of the routing socket, with its bytes.
type ribMessage struct {
	msg route.Message
	raw []byte
}

// readRIB reads the table typ of the kernel for the family af, with the
// argument arg. It parses each message on its own, so that the bytes of
// each stay at hand, and skips a message that it does not know.
func readRIB(af int, typ route.RIBType, arg int) ([]ribMessage, error) {
	b, err := route.FetchRIB(af, typ, arg)
	if err != nil {
		return nil, fmt.Errorf("routing socket: %w", err)
	}
	var msgs []ribMessage
	for len(b) >= 4 {
		n := int(binary.NativeEndian.Uint16(b))
		if n < 4 || n > len(b) {
			break
		}
		raw := b[:n]
		b = b[n:]
		ms, err := route.ParseRIB(typ, raw)
		if err != nil || len(ms) != 1 {
			continue
		}
		msgs = append(msgs, ribMessage{msg: ms[0], raw: raw})
	}
	return msgs, nil
}

// readInterfaces reads the links and their addresses.
func readInterfaces() ([]rtLink, []rtAddr, error) {
	msgs, err := readRIB(0, ifListType, 0)
	if err != nil {
		return nil, nil, err
	}
	var links []rtLink
	var addrs []rtAddr
	for _, m := range msgs {
		switch v := m.msg.(type) {
		case *route.InterfaceMessage:
			l, ok := interfaceInfo(m.raw)
			if !ok {
				continue
			}
			l.index, l.name = v.Index, v.Name
			if la, ok := addrAt(v.Addrs, unix.RTAX_IFP).(*route.LinkAddr); ok {
				l.hw = la.Addr
			}
			readMedia(&l)
			links = append(links, l)
		case *route.InterfaceAddrMessage:
			a := rtAddr{
				index: v.Index,
				addr:  ipOf(addrAt(v.Addrs, unix.RTAX_IFA)),
				mask:  ipOf(addrAt(v.Addrs, unix.RTAX_NETMASK)),
				brd:   ipOf(addrAt(v.Addrs, unix.RTAX_BRD)),
			}
			if a.addr.IsValid() {
				addrs = append(addrs, a)
			}
		}
	}
	return links, addrs, nil
}

// readRoutes reads the routes of the table typ for the family af, with
// the argument arg.
func readRoutes(af int, typ route.RIBType, arg int) ([]rtRoute, error) {
	msgs, err := readRIB(af, typ, arg)
	if err != nil {
		return nil, err
	}
	var routes []rtRoute
	for _, m := range msgs {
		// macOS leaves an old number of an error in the entries of the
		// ARP cache, so Err says nothing about a message of a dump.
		v, ok := m.msg.(*route.RouteMessage)
		if !ok {
			continue
		}
		r := rtRoute{
			flags: v.Flags,
			index: v.Index,
			dst:   ipOf(addrAt(v.Addrs, unix.RTAX_DST)),
			mask:  ipOf(addrAt(v.Addrs, unix.RTAX_NETMASK)),
		}
		switch gw := addrAt(v.Addrs, unix.RTAX_GATEWAY).(type) {
		case *route.LinkAddr:
			r.gwLink, r.hw = true, gw.Addr
			if r.index == 0 {
				r.index = gw.Index
			}
		default:
			r.gw = ipOf(gw)
		}
		routes = append(routes, r)
	}
	return routes, nil
}

// bsdLinkState returns the state of the carrier for the state
// LINK_STATE_* s of FreeBSD, NetBSD and DragonFly BSD.
func bsdLinkState(s int) rtLinkState {
	switch s {
	case 1:
		return rtStateDown
	case 2:
		return rtStateUp
	}
	return rtStateUnknown
}

// addrAt returns the address at the index i of as, or nil.
func addrAt(as []route.Addr, i int) route.Addr {
	if i < len(as) {
		return as[i]
	}
	return nil
}

// ipOf returns the address of IP of a, without its zone, or the invalid
// address.
func ipOf(a route.Addr) netip.Addr {
	switch v := a.(type) {
	case *route.Inet4Addr:
		return netip.AddrFrom4(v.IP)
	case *route.Inet6Addr:
		return netip.AddrFrom16(v.IP)
	}
	return netip.Addr{}
}

// decode fills the struct that v points to from b, in the byte order of
// the machine. The structs of golang.org/x/sys/unix have the layout of C,
// so each field sits at its offset in Go. decode returns false when b is
// shorter than the struct.
func decode(b []byte, v any) bool {
	e := reflect.ValueOf(v).Elem()
	if len(b) < int(e.Type().Size()) {
		return false
	}
	decodeValue(b, e)
	return true
}

// decodeValue fills v from the start of b.
func decodeValue(b []byte, v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			if f := v.Field(i); f.CanSet() {
				decodeValue(b[t.Field(i).Offset:], f)
			}
		}
	case reflect.Array:
		size := int(v.Type().Elem().Size())
		for i := range v.Len() {
			decodeValue(b[i*size:], v.Index(i))
		}
	case reflect.Uint8:
		v.SetUint(uint64(b[0]))
	case reflect.Uint16:
		v.SetUint(uint64(binary.NativeEndian.Uint16(b)))
	case reflect.Uint32:
		v.SetUint(uint64(binary.NativeEndian.Uint32(b)))
	case reflect.Uint64:
		v.SetUint(binary.NativeEndian.Uint64(b))
	case reflect.Int8:
		v.SetInt(int64(int8(b[0])))
	case reflect.Int16:
		v.SetInt(int64(int16(binary.NativeEndian.Uint16(b))))
	case reflect.Int32:
		v.SetInt(int64(int32(binary.NativeEndian.Uint32(b))))
	case reflect.Int64:
		v.SetInt(int64(binary.NativeEndian.Uint64(b)))
	}
}
