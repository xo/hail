package ip

import (
	"encoding/binary"
	"strconv"

	"github.com/xo/hail/applet"
)

// nlAttr is an attribute of netlink.
type nlAttr struct {
	typ uint16
	val []byte
}

// nlAttrs splits b into attributes of netlink, in order. The bytes are in
// the order of the host, as the kernel gives them.
func nlAttrs(b []byte) []nlAttr {
	var list []nlAttr
	for len(b) >= 4 {
		n := int(binary.NativeEndian.Uint16(b[0:]))
		if n < 4 || n > len(b) {
			break
		}
		list = append(list, nlAttr{binary.NativeEndian.Uint16(b[2:]) & 0x3fff, b[4:n]})
		b = b[min((n+3)&^3, len(b)):]
	}
	return list
}

// nlMap returns the attributes of b by type. The last one of a type wins.
func nlMap(b []byte) map[uint16][]byte {
	m := make(map[uint16][]byte)
	for _, a := range nlAttrs(b) {
		m[a.typ] = a.val
	}
	return m
}

// nlU8 returns the byte of v, if v holds one.
func nlU8(v []byte) (uint8, bool) {
	if len(v) < 1 {
		return 0, false
	}
	return v[0], true
}

// nlU16 returns the number of 16 bits of v, if v holds one.
func nlU16(v []byte) (uint16, bool) {
	if len(v) < 2 {
		return 0, false
	}
	return binary.NativeEndian.Uint16(v), true
}

// nlU32 returns the number of 32 bits of v, if v holds one.
func nlU32(v []byte) (uint32, bool) {
	if len(v) < 4 {
		return 0, false
	}
	return binary.NativeEndian.Uint32(v), true
}

// printInfoData writes the attributes of the kind of the link l, as ip -d
// writes them after the kind. It writes nothing for a kind that ip does not
// describe, or that hail does not decode yet.
func (c *cmd) printInfoData(o *out, l *applet.Link) {
	var print func(*out, map[uint16][]byte)
	switch l.Kind {
	case "vlan":
		print = printVLAN
	case "tun":
		print = c.printTun
	case "macvlan", "macvtap":
		print = printMacvlan
	case "vrf":
		print = printVRF
	case "gre", "gretap", "erspan":
		print = func(o *out, a map[uint16][]byte) { c.printGRE(o, a, false) }
	case "ip6gre", "ip6gretap", "ip6erspan":
		print = func(o *out, a map[uint16][]byte) { c.printGRE(o, a, true) }
	case "ipip":
		print = func(o *out, a map[uint16][]byte) { c.printIPTun(o, a, false) }
	case "sit":
		print = func(o *out, a map[uint16][]byte) { c.printIPTun(o, a, true) }
	case "ip6tnl":
		print = c.printIP6Tnl
	case "vxlan":
		print = c.printVXLAN
	case "geneve":
		print = c.printGeneve
	case "bridge":
		print = c.printBridge
	case "bond":
		print = c.printBond
	case "ipvlan", "ipvtap":
		print = printIPVlan
	default:
		return
	}
	o.open("info_data", false)
	if l.InfoData != nil {
		print(o, nlMap(l.InfoData))
	}
	o.close()
}

// The attributes IFLA_VLAN_* of a vlan, and its flags VLAN_FLAG_*.
const (
	iflaVLANID         = 1
	iflaVLANFlags      = 2
	iflaVLANEgressQoS  = 3
	iflaVLANIngressQoS = 4
	iflaVLANProtocol   = 5
)

// vlanFlags names the flags VLAN_FLAG_*, in the order that ip writes them.
var vlanFlags = []struct {
	bit  uint32
	name string
}{
	{0x01, "REORDER_HDR"}, {0x02, "GVRP"}, {0x08, "MVRP"},
	{0x04, "LOOSE_BINDING"}, {0x10, "BRIDGE_BINDING"},
}

// printVLAN writes the attributes of a vlan.
func printVLAN(o *out, a map[uint16][]byte) {
	if v := a[iflaVLANProtocol]; len(v) >= 2 {
		p := binary.BigEndian.Uint16(v)
		name := "[" + strconv.Itoa(int(p)) + "]"
		switch p {
		case 0x8100:
			name = "802.1Q"
		case 0x88a8:
			name = "802.1ad"
		}
		o.str("protocol", "protocol %s ", name)
	}
	if v, ok := nlU16(a[iflaVLANID]); ok {
		o.uint("id", "id %d ", uint64(v))
	}
	if v, ok := nlU32(a[iflaVLANFlags]); ok && len(a[iflaVLANFlags]) >= 8 {
		o.open("flags", true)
		o.text("<")
		for _, f := range vlanFlags {
			if v&f.bit == 0 {
				continue
			}
			v &^= f.bit
			if o.json {
				o.add("", f.name)
			} else if v != 0 {
				o.text(f.name + ",")
			} else {
				o.text(f.name)
			}
		}
		if v != 0 {
			if o.json {
				o.add("", strconv.FormatUint(uint64(v), 16))
			}
			o.text(strconv.FormatUint(uint64(v), 16))
		}
		o.close()
		o.text("> ")
	}
	if v, ok := a[iflaVLANIngressQoS]; ok {
		printQoS(o, "ingress_qos", "ingress-qos-map", v)
	}
	if v, ok := a[iflaVLANEgressQoS]; ok {
		printQoS(o, "egress_qos", "egress-qos-map", v)
	}
}

// printQoS writes a map of the priorities of a vlan, which holds pairs
// struct ifla_vlan_qos_mapping.
func printQoS(o *out, key, name string, v []byte) {
	o.text("\n      " + name + " { ")
	o.open(key, true)
	for _, m := range nlAttrs(v) {
		if len(m.val) < 8 {
			continue
		}
		from := binary.NativeEndian.Uint32(m.val)
		to := binary.NativeEndian.Uint32(m.val[4:])
		o.open("", false)
		o.uint("from", "%d:", uint64(from))
		o.uint("to", "%d ", uint64(to))
		o.close()
	}
	o.close()
	o.text("} ")
}

// The attributes IFLA_TUN_* of a tun.
const (
	iflaTunOwner        = 1
	iflaTunGroup        = 2
	iflaTunType         = 3
	iflaTunPI           = 4
	iflaTunVnetHdr      = 5
	iflaTunPersist      = 6
	iflaTunMultiQueue   = 7
	iflaTunNumQueues    = 8
	iflaTunNumDisabledQ = 9
)

// onOff writes a flag of a tun: a bool in the JSON, and its name with "on"
// or "off" in the text.
func onOff(o *out, name string, v []byte) {
	b, ok := nlU8(v)
	if !ok {
		return
	}
	if o.json {
		o.add(name, b != 0)
		return
	}
	s := "off"
	if b != 0 {
		s = "on"
	}
	o.text(name + " " + s + " ")
}

// printTun writes the attributes of a tun or a tap.
func (c *cmd) printTun(o *out, a map[uint16][]byte) {
	if v, ok := nlU8(a[iflaTunType]); ok {
		s := "UNKNOWN:" + strconv.Itoa(int(v))
		switch v {
		case 1:
			s = "tun"
		case 2:
			s = "tap"
		}
		o.str("type", "type %s ", s)
	}
	onOff(o, "pi", a[iflaTunPI])
	onOff(o, "vnet_hdr", a[iflaTunVnetHdr])
	if v, ok := nlU8(a[iflaTunMultiQueue]); ok {
		if v == 0 {
			if o.json {
				o.add("multi_queue", false)
			}
		} else {
			o.flag("multi_queue", "multi_queue ")
			if n, ok := nlU32(a[iflaTunNumQueues]); ok {
				o.uint("numqueues", "numqueues %d ", uint64(n))
			}
			if n, ok := nlU32(a[iflaTunNumDisabledQ]); ok {
				o.uint("numdisabled", "numdisabled %d ", uint64(n))
			}
		}
	}
	onOff(o, "persist", a[iflaTunPersist])
	if v, ok := nlU32(a[iflaTunOwner]); ok {
		name := ""
		if u := c.inv.Host.Users; u != nil {
			if usr, err := u.LookupUser("", int(v), true); err == nil {
				name = usr.Name
			}
		}
		owner(o, "user", name, v)
	}
	if v, ok := nlU32(a[iflaTunGroup]); ok {
		name := ""
		if u := c.inv.Host.Users; u != nil {
			if g, err := u.LookupGroup("", int(v), true); err == nil {
				name = g.Name
			}
		}
		owner(o, "group", name, v)
	}
}

// owner writes the user or the group key of a tun: its name when the
// database has it, and its number when not.
func owner(o *out, key, name string, id uint32) {
	if name != "" {
		o.str(key, key+" %s ", name)
		return
	}
	o.uint(key, key+" %d ", uint64(id))
}

// The attributes IFLA_MACVLAN_* of a macvlan or a macvtap.
const (
	iflaMacvlanMode        = 1
	iflaMacvlanFlags       = 2
	iflaMacvlanMacaddr     = 4
	iflaMacvlanMacaddrData = 5
	iflaMacvlanMacaddrCnt  = 6
	iflaMacvlanBcQueueLen  = 7
	iflaMacvlanBcQueueUsed = 8
	iflaMacvlanBcCutoff    = 9
	macvlanModeSource      = 16
)

// printMacvlan writes the attributes of a macvlan or a macvtap.
func printMacvlan(o *out, a map[uint16][]byte) {
	mode, ok := nlU32(a[iflaMacvlanMode])
	if !ok {
		return
	}
	s := "unknown"
	switch mode {
	case 1:
		s = "private"
	case 2:
		s = "vepa"
	case 4:
		s = "bridge"
	case 8:
		s = "passthru"
	case macvlanModeSource:
		s = "source"
	}
	o.str("mode", "mode %s ", s)
	if f, ok := nlU16(a[iflaMacvlanFlags]); ok {
		if f&1 != 0 {
			o.flag("nopromisc", "nopromisc ")
		}
		if f&2 != 0 {
			o.flag("nodst", "nodst ")
		}
	}
	if v, ok := nlU32(a[iflaMacvlanBcQueueLen]); ok {
		o.uint("bcqueuelen", "bcqueuelen %d ", uint64(v))
	}
	if v, ok := nlU32(a[iflaMacvlanBcQueueUsed]); ok {
		o.uint("usedbcqueuelen", "usedbcqueuelen %d ", uint64(v))
	}
	if v, ok := nlU32(a[iflaMacvlanBcCutoff]); ok {
		o.int("bclim", "bclim %d ", int64(int32(v)))
	}
	if mode != macvlanModeSource {
		return
	}
	n, ok := nlU32(a[iflaMacvlanMacaddrCnt])
	if !ok {
		return
	}
	o.uint("macaddr_count", "remotes (%d) ", uint64(n))
	data, ok := a[iflaMacvlanMacaddrData]
	if !ok {
		return
	}
	o.open("macaddr_data", true)
	for _, m := range nlAttrs(data) {
		if m.typ != iflaMacvlanMacaddr || len(m.val) < 6 {
			continue
		}
		if o.json {
			o.add("", hwAddr(m.val[:6]))
		}
		o.textf("%s ", hwAddr(m.val[:6]))
	}
	o.close()
}

// iflaVRFTable is the attribute of the table of a vrf.
const iflaVRFTable = 1

// printVRF writes the attributes of a vrf.
func printVRF(o *out, a map[uint16][]byte) {
	if v, ok := nlU32(a[iflaVRFTable]); ok {
		o.uint("table", "table %d ", uint64(v))
	}
}
